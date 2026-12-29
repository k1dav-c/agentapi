package server

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/viper"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/drift"
	"github.com/coder/agentapi/lib/filelock"
	"github.com/coder/agentapi/lib/gitdraft"
	"github.com/coder/agentapi/lib/httpapi"
	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/demo"
	"github.com/coder/agentapi/lib/native/procutil"
	"github.com/coder/agentapi/lib/procenv"
	"github.com/coder/agentapi/lib/provider"
	"github.com/coder/agentapi/lib/providerproxy"
)

// runningAgent is the native agent as runServer prepares it: the server
// starts the agent from factory, and starts it again when it exits.
type runningAgent struct {
	factory native.Factory
	// updateNative updates the agent's CLI before a restart.
	updateNative func(context.Context)
	// cli tells the version of the agent's CLI and updates it through the
	// API.
	cli httpapi.AgentCLIConfig
	// gitDraft drafts commit messages and pull request descriptions with
	// the agent's CLI run headless; nil when the agent can't.
	gitDraft gitdraft.Agent
	// providers are the model providers the agent can run on (Claude
	// Code, Codex), which it calls through proxy; nil for the others.
	providers *provider.Source
	proxy     *providerproxy.Proxy
	// accounts are the accounts the agent can switch between (Claude
	// Code, Codex); nil for the others.
	accounts httpapi.Accounts
	// hubLogin has the hub's login token for an agent without a login of
	// its own (Claude Code, Codex); nil for the others.
	hubLogin *hublogin.Source
	// drift collects what the agent's CLI sends and its logs hold that
	// AgentAPI doesn't understand.
	drift *drift.Collector
}

// startAgent prepares the agent's adapter factory for cwd. Nothing is
// prepared for --print-openapi.
func startAgent(opts serverOptions, cwd string, logger *slog.Logger) (*runningAgent, error) {
	if opts.printOpenAPI {
		return &runningAgent{}, nil
	}
	agent := &runningAgent{
		updateNative: agentUpdater(opts.agentType, opts.agent, logger),
		cli: httpapi.AgentCLIConfig{
			Version: agentVersion(opts.agent, logger),
			Update:  agentUpdate(opts.agentType, opts.agent, logger),
		},
		hubLogin: hublogin.NewSource(opts.agentType, nil),
		drift:    drift.New(nil),
	}
	agent.gitDraft = gitDraftAgent(opts.agentType, opts.agent, agent.hubLogin.Env)
	if agentSpecs[opts.agentType].providers {
		agent.providers = provider.NewSource(userConfigPath(viper.GetViper()), nil)
		agent.proxy = providerproxy.New(agent.providers, providerproxy.Options{Logger: logger})
	}
	if a := agentSpecs[opts.agentType].accounts; a != "" {
		store := accounts.Store{Root: accounts.Root(userConfigPath(viper.GetViper())), Agent: a}
		agent.accounts = accountSource{store: store, logger: logger}
	}
	config := nativeAdapterConfig{
		HubLogin: agent.hubLogin,
		Program:  opts.agent,
		Args:     opts.agentArgs,
		CWD:      cwd,
		Logger:   logger,
		Drift:    agent.drift,
	}
	if agent.proxy != nil {
		config.ProviderProxy = agent.proxy
	}
	factory, err := nativeFactory(opts.agentType, config)
	if err != nil {
		return nil, err
	}
	agent.factory = factory
	return agent, nil
}

// gitDraftAgent returns what drafts commit messages and pull request
// descriptions for the agent: its CLI, the program the adapter runs (a
// wrapper must pass the arguments on), run headless (`claude -p`, `codex
// exec`); a canned draft for native-demo; nil for the agents without a
// headless mode Tendyard drives (Pi, Antigravity CLI). It runs on the
// hub's login token when the agent does.
func gitDraftAgent(agentType instanceapi.AgentType, program string, login func() []string) gitdraft.Agent {
	if program == demo.Program {
		return gitdraft.Demo()
	}
	switch agentType {
	case instanceapi.AgentTypeClaude:
		return gitdraft.Claude(program, login)
	case instanceapi.AgentTypeCodex:
		return gitdraft.Codex(program, login)
	case instanceapi.AgentTypePi, instanceapi.AgentTypeAgy, instanceapi.AgentTypeCustom:
	}
	return nil
}

// agentUpdateTimeout bounds how long a restart waits for the agent CLI to
// update itself before starting the installed version anyway.
const agentUpdateTimeout = 3 * time.Minute

// agentUpdater returns a function that updates the agent CLI before a
// restart, or nil when AgentAPI doesn't update this agent. Claude Code,
// Codex and Pi only update when asked or in the background of a session
// (Codex and Pi just announce a new version at startup), so a restart runs
// `claude update`, `codex update` or `pi update --self` (agentSpec.update)
// to start the latest release. A failed update is logged, and the restart
// starts the installed version.
func agentUpdater(agentType instanceapi.AgentType, program string, logger *slog.Logger) func(context.Context) {
	update := agentUpdate(agentType, program, logger)
	if update == nil {
		return nil
	}
	return func(ctx context.Context) {
		if err := update(ctx); err != nil {
			logger.Warn("Failed to update the agent CLI before restarting; starting the installed version",
				"program", program, "error", err)
		}
	}
}

// agentUpdate returns a function that runs the agent CLI's update command
// (agentSpec.update) and returns why it failed, with the end of its
// output; nil when the agent has none, or the program isn't the CLI
// itself. The update through the API (POST /agent/update) and a restart
// run it.
func agentUpdate(agentType instanceapi.AgentType, program string, logger *slog.Logger) func(context.Context) error {
	spec := agentSpecs[agentType]
	if spec.update == nil || !spec.isCLI(program) {
		return nil
	}
	args, env := spec.update, spec.updateEnv
	return func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, agentUpdateTimeout)
		defer cancel()
		start := time.Now()
		// The AgentAPIs that run this CLI update it one at a time: two
		// npm installs of one package at once can leave it broken.
		unlock, err := lockAgentUpdate(ctx, program)
		if err != nil {
			return fmt.Errorf("take the agent CLI's update lock: %w", err)
		}
		defer unlock()
		// In its own process group, which is killed when ctx ends; npm's
		// children can hold the output open after it, which isn't waited
		// for long.
		output, err := procutil.CombinedOutput(ctx, procutil.Command{
			Program: program,
			Args:    args,
			Env:     procenv.ForAgent(nil, env...),
		}, agentUpdateOutputBytes)
		if err != nil {
			if tail := tailLines(string(output), agentUpdateErrorLines); tail != "" {
				return fmt.Errorf("%s %s: %w:\n%s", filepath.Base(program), strings.Join(args, " "), err, tail)
			}
			return fmt.Errorf("%s %s: %w", filepath.Base(program), strings.Join(args, " "), err)
		}
		logger.Info("Updated the agent CLI", "program", program,
			"duration", time.Since(start).Round(time.Millisecond), "output", tailLines(string(output), 3))
		return nil
	}
}

// agentUpdateErrorLines is how many lines of the end of a failed update's
// output its error carries.
const agentUpdateErrorLines = 10

// agentVersion returns a function that tells the version of the agent's
// CLI from its --version, "" when it can't tell; nil for native-demo,
// which has none.
func agentVersion(program string, logger *slog.Logger) func(context.Context) string {
	if program == demo.Program {
		return nil
	}
	return func(ctx context.Context) string {
		output, err := procutil.Output(ctx, procutil.Command{
			Program: program,
			Args:    []string{"--version"},
			Env:     procenv.ForAgent(nil),
		}, agentVersionOutputBytes)
		if err != nil {
			logger.Debug("Can't tell the version of the agent CLI", "program", program, "error", err)
			return ""
		}
		return parseAgentVersion(string(output))
	}
}

// agentVersionOutputBytes is how much of --version's output is read.
const agentVersionOutputBytes = 4 << 10

// versionPattern is a version: digits, a dot and more, with a prerelease
// or build after them.
var versionPattern = regexp.MustCompile(`\bv?(\d+\.\d+(?:\.\d+)?(?:[-+][0-9A-Za-z.+-]*[0-9A-Za-z])?)`)

// parseAgentVersion returns the first version in what an agent CLI's
// --version prints ("2.1.302 (Claude Code)", "codex-cli 0.172.0"), ""
// without one.
func parseAgentVersion(output string) string {
	if m := versionPattern.FindStringSubmatch(output); m != nil {
		return m[1]
	}
	return ""
}

// agentUpdateOutputBytes is how much of the end of an agent CLI update's
// output is kept for the log.
const agentUpdateOutputBytes = 16 << 10

// lockAgentUpdate takes the lock that the AgentAPIs updating program take
// in turn, in the user's cache directory (~/.cache/agentapi on Linux),
// waiting until ctx ends.
func lockAgentUpdate(ctx context.Context, program string) (func(), error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(cache, "agentapi")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return filelock.Lock(ctx, filepath.Join(dir, filepath.Base(program)+"-update.lock"))
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// accountSource gives the server the agent's accounts (httpapi.Accounts):
// the conversation's, and the one POST /accounts creates, logging what
// couldn't be linked into an account's directory.
type accountSource struct {
	store  accounts.Store
	logger *slog.Logger
}

func (s accountSource) List() ([]accounts.Account, error) { return s.store.List() }

func (s accountSource) Create(name string) (accounts.Created, error) {
	created, err := s.store.Create(name)
	_, _, failed := accounts.Shared(created.Links)
	s.logFailed(name, failed)
	if err == nil {
		s.logger.Info("Created an account", "account", name, "dir", created.Account.Dir)
	}
	return created, err
}

// logFailed logs the entries that couldn't be linked into the account
// name's directory.
func (s accountSource) logFailed(name string, failed []accounts.Link) {
	for _, l := range failed {
		s.logger.Warn("Failed to share an entry with the account", "account", name, "entry", l.Name, "error", l.Err)
	}
}

func (s accountSource) Env(name string) ([]string, error) {
	env, links, err := s.store.Env(name)
	_, _, failed := accounts.Shared(links)
	s.logFailed(name, failed)
	return env, err
}
