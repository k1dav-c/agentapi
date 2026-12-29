package server

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/drift"
	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agy"
	"github.com/coder/agentapi/lib/native/claude"
	"github.com/coder/agentapi/lib/native/codex"
	"github.com/coder/agentapi/lib/native/demo"
	nativepi "github.com/coder/agentapi/lib/native/pi"
)

// agentSpec is how the server runs an agent type. Its name and display
// name are its instanceapi.Agent's.
type agentSpec struct {
	// aliases are the names --type takes for it besides its own.
	aliases []string
	// factory returns the factory of the agent's adapter; nil for the
	// custom type, which runs native-demo only.
	factory func(nativeAdapterConfig) (native.Factory, error)
	// providers is whether the agent can run on a model provider (its
	// adapter is a native.ProviderRunner), which it calls through the
	// provider proxy.
	providers bool
	// accounts is the agent's name in lib/accounts if it runs on the
	// accounts of agentapi account; empty for one without.
	accounts accounts.Agent
	// update is the command that updates the agent's CLI, run with
	// updateEnv before a restart when the program is the CLI itself (its
	// file name is one of cli) rather than a wrapper; nil when the agent
	// updates itself.
	cli               []string
	update, updateEnv []string
}

// agentSpecs are the agent types the server runs.
var agentSpecs = map[instanceapi.AgentType]agentSpec{
	instanceapi.AgentTypeClaude: {
		factory: func(cfg nativeAdapterConfig) (native.Factory, error) {
			return claude.NewFactory(claude.Config{
				Program:       cfg.Program,
				Args:          cfg.Args,
				CWD:           cfg.CWD,
				Logger:        cfg.Logger,
				Drift:         cfg.Drift,
				ProviderProxy: cfg.ProviderProxy,
				HubLogin:      cfg.HubLogin,
			})
		},
		providers: true,
		accounts:  accounts.Claude,
		// Claude Code updates itself in the background, but only while it
		// runs long enough; `claude update` checks and installs at once.
		cli:    []string{"claude", "claude.exe"},
		update: []string{"update"},
	},
	instanceapi.AgentTypeCodex: {
		factory: func(cfg nativeAdapterConfig) (native.Factory, error) {
			return codex.NewFactory(codex.Config{
				Program:       cfg.Program,
				Args:          cfg.Args,
				CWD:           cfg.CWD,
				Logger:        cfg.Logger,
				Drift:         cfg.Drift,
				ProviderProxy: cfg.ProviderProxy,
				HubLogin:      cfg.HubLogin,
			})
		},
		providers: true,
		accounts:  accounts.Codex,
		// Codex only updates when asked; it just announces a new version
		// at startup.
		cli:       []string{"codex", "codex.exe"},
		update:    []string{"update"},
		updateEnv: []string{"CODEX_NON_INTERACTIVE=1"},
	},
	instanceapi.AgentTypePi: {
		factory: func(cfg nativeAdapterConfig) (native.Factory, error) {
			return nativepi.NewFactory(nativepi.Config{
				Program: cfg.Program,
				Args:    cfg.Args,
				CWD:     cfg.CWD,
				Logger:  cfg.Logger,
				Drift:   cfg.Drift,
			})
		},
		// Like Codex.
		cli:    []string{"pi"},
		update: []string{"update", "--self"},
	},
	instanceapi.AgentTypeAgy: {
		factory: func(cfg nativeAdapterConfig) (native.Factory, error) {
			return agy.NewFactory(agy.Config{
				Program: cfg.Program,
				Args:    cfg.Args,
				CWD:     cfg.CWD,
				Logger:  cfg.Logger,
				Drift:   cfg.Drift,
			})
		},
		// agy updates only when asked; `agy update` prints plain lines
		// when its output isn't a terminal (agy's changelog), so it runs
		// without one.
		cli:    []string{"agy"},
		update: []string{"update"},
	},
	instanceapi.AgentTypeCustom: {aliases: []string{"custom"}},
}

// isCLI reports whether program is the agent's CLI itself. An agent type
// can also run a wrapper or a test double, which must not get the CLI's
// subcommands.
func (s agentSpec) isCLI(program string) bool {
	return slices.Contains(s.cli, filepath.Base(program))
}

// nativeAdapterConfig is what a native adapter needs to start its agent.
type nativeAdapterConfig struct {
	// Program and Args are the agent command line given after --.
	Program string
	Args    []string
	CWD     string
	Logger  *slog.Logger
	// ProviderProxy is where an agent with providers calls a model
	// provider.
	ProviderProxy native.ProviderProxy
	// Drift collects what the agent sends that its adapter doesn't
	// understand.
	Drift *drift.Collector
	// HubLogin has the hub's login token for the agent; nil for one
	// without such tokens.
	HubLogin *hublogin.Source
}

// nativeFactory returns the factory of the agent's adapter. native-demo, a
// simulated agent for developing clients (lib/native/demo), runs as any
// type: posing as Claude Code, Codex or Pi, AgentAPI reads that agent's
// session logs for it (its earlier sessions and subagents); agy's aren't
// read.
func nativeFactory(agentType instanceapi.AgentType, cfg nativeAdapterConfig) (native.Factory, error) {
	if cfg.Program == demo.Program {
		return demo.Factory(demo.Options{Drift: cfg.Drift, Agent: string(agentType), Logger: cfg.Logger}), nil
	}
	if spec := agentSpecs[agentType]; spec.factory != nil {
		return spec.factory(cfg)
	}
	return nil, unsupportedAgent("a custom agent")
}

// lastPTYRelease is the last release that drives other agents (through
// their terminal UI).
const lastPTYRelease = "v2.5.1"

// agentNames are the agent types --type takes, as help names them.
var agentNames = func() string {
	var names []string
	for _, agent := range instanceapi.Agents() {
		names = append(names, agent.Name)
	}
	return strings.Join(names, ", ")
}()

// nativeAgents names the real agents AgentAPI runs: "Claude Code, Codex,
// Pi and Antigravity CLI".
var nativeAgents = func() string {
	var names []string
	for _, agent := range instanceapi.Agents() {
		if !agent.Demo() {
			names = append(names, agent.DisplayName)
		}
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " and " + names[last]
}()

// unsupportedAgent is the error for an agent AgentAPI can't run.
func unsupportedAgent(name string) error {
	return fmt.Errorf("AgentAPI runs %s natively, not %s (--type %s); for other agents, use AgentAPI %s, the last release with the PTY transport", nativeAgents, name, agentNames, lastPTYRelease)
}

// agentTypeNamed returns the agent type --type calls name, which is also
// the type of a program of that name.
func agentTypeNamed(name string) (instanceapi.AgentType, bool) {
	if agent, ok := instanceapi.AgentNamed(name); ok {
		return agent.Type, true
	}
	for agentType, spec := range agentSpecs {
		if slices.Contains(spec.aliases, name) {
			return agentType, true
		}
	}
	return "", false
}

// parseAgentType returns the agent type --type (typeFlag) names, or
// without it the type of program, the agent's command. The custom type
// runs native-demo only.
func parseAgentType(program, typeFlag string) (instanceapi.AgentType, error) {
	name := typeFlag
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(program), ".exe")
	}
	agentType, ok := agentTypeNamed(name)
	switch {
	case !ok && typeFlag == "":
		return "", fmt.Errorf("unknown agent %s: set --type (%s); AgentAPI runs %s natively, and for other agents AgentAPI %s is the last release with the PTY transport", program, agentNames, nativeAgents, lastPTYRelease)
	case !ok:
		return "", unsupportedAgent(name)
	case agentType == instanceapi.AgentTypeCustom && program != demo.Program:
		return "", unsupportedAgent("a custom agent")
	}
	return agentType, nil
}
