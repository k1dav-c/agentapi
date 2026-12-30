package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/mattn/go-isatty"
	"github.com/spf13/viper"

	"github.com/coder/agentapi/lib/httpmw"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/registry"
	"github.com/coder/agentapi/lib/userconfig"
	"github.com/coder/agentapi/lib/webhook"
)

// serverOptions are the settings of `agentapi server`, from its flags and
// AGENTAPI_* variables.
type serverOptions struct {
	// agent is the agent's program, and agentArgs the arguments after it.
	agent     string
	agentArgs []string
	agentType instanceapi.AgentType
	// printOpenAPI prints the API's schema instead of running an agent.
	printOpenAPI bool

	port           int
	bind           string
	chatBasePath   string
	allowedHosts   []string
	allowedOrigins []string
	// apiToken is the token the API asks for: empty for none, "generate"
	// for a random one.
	apiToken string
	pidFile  string

	initialPrompt string
	// stateDB keeps the conversation in SQLite (--state-db).
	stateDB  string
	terminal bool
	// policy is the conversation's: --auto-continue,
	// --account-auto-switch and --retry-delays.
	policy native.Policy
	// prices is a JSON file of model prices that adds to the built-in ones.
	prices  string
	webhook webhook.Config
	// webhookSecretPinned: the webhook's secret comes from its flag or
	// variable, not the config file (overConfigFile).
	webhookSecretPinned bool
	// name is what clients that watch many AgentAPIs call this one.
	name string
	// registryDir is where the server keeps its entry while it serves;
	// empty without --registry.
	registryDir string
	// allowUpdate lets API clients update AgentAPI (POST /update) and the
	// agent's CLI (POST /agent/update).
	allowUpdate bool
	// reportGitRepos tells the hub which git repositories are here.
	reportGitRepos bool
}

// flagSource is where the options are read from: the viper the flags are
// bound to.
type flagSource interface {
	GetString(key string) string
	GetBool(key string) bool
	GetInt(key string) int
	GetUint16(key string) uint16
	GetStringSlice(key string) []string
	GetDuration(key string) time.Duration
	IsSet(key string) bool
}

var _ flagSource = (*viper.Viper)(nil)

// loadServerOptions reads the options of the agent command args (the
// program and its arguments) from flags, and checks them.
func loadServerOptions(flags flagSource, args []string) (serverOptions, error) {
	port := flags.GetInt(FlagPort)
	opts := serverOptions{
		agent:          args[0],
		agentArgs:      args[1:],
		printOpenAPI:   flags.GetBool(FlagPrintOpenAPI),
		port:           port,
		chatBasePath:   flags.GetString(FlagChatBasePath),
		allowedHosts:   flags.GetStringSlice(FlagAllowedHosts),
		allowedOrigins: flags.GetStringSlice(FlagAllowedOrigins),
		apiToken:       flags.GetString(FlagAPIToken),
		pidFile:        expandHome(instanceapi.ExpandPlaceholders(flags.GetString(FlagPidFile), port)),
		initialPrompt:  flags.GetString(FlagInitialPrompt),
		// One setting in the config file serves every server of the user,
		// each with its own file (also pidFile). Unset, it is
		// defaultStateDB, once the agent type is known.
		stateDB:        stateDBSetting(flags, port),
		terminal:       flags.GetBool(FlagTerminal),
		policy:         native.Policy{AutoContinue: flags.GetBool(FlagAutoContinue), AccountAutoSwitch: flags.GetBool(FlagAccountAutoSwitch)},
		prices:         expandHome(flags.GetString(FlagPrices)),
		name:           flags.GetString(FlagName),
		registryDir:    expandHome(flags.GetString(FlagRegistryDir)),
		allowUpdate:    flags.GetBool(FlagAllowUpdate),
		reportGitRepos: flags.GetBool(FlagReportGitRepos),
		webhook: webhook.Config{
			URL:             flags.GetString(FlagWebhookURL),
			Timeout:         flags.GetDuration(FlagWebhookTimeout),
			MaxAttempts:     flags.GetInt(FlagWebhookMaxAttempts),
			PayloadTemplate: flags.GetString(FlagWebhookPayloadTemplate),
			Events:          flags.GetStringSlice(FlagWebhookEvents),
			Secret:          flags.GetString(FlagWebhookSecret),
			Heartbeat:       heartbeatOption(flags.GetDuration(FlagWebhookHeartbeat)),
			InstanceID:      flags.GetString(FlagInstanceID),
			// {ip} stays: it may change while the server runs, and every
			// event and summary fill it in.
			PublicURL: instanceapi.ExpandPublicURL(flags.GetString(FlagPublicURL), port),
		},
	}
	if port < 0 || port > 65535 {
		return serverOptions{}, fmt.Errorf("invalid --%s %d: a port is 0 to 65535", FlagPort, port)
	}
	var err error
	// The schema is the same for every agent; make gen names none.
	if !opts.printOpenAPI {
		if opts.agentType, err = parseAgentType(opts.agent, flags.GetString(FlagType)); err != nil {
			return serverOptions{}, err
		}
	}
	if !flags.IsSet(FlagStateDB) && !opts.printOpenAPI {
		cwd, _ := os.Getwd()
		opts.stateDB = defaultStateDB(flags, port, opts.agentType, cwd)
	}
	switch {
	case !flags.GetBool(FlagRegistry):
		opts.registryDir = ""
	case opts.registryDir == "":
		if opts.registryDir, err = registry.DefaultDir(); err != nil {
			return serverOptions{}, fmt.Errorf("%w; set --registry-dir or --registry=false", err)
		}
	}
	if flags.GetBool(FlagExperimentalACP) {
		return serverOptions{}, errACPRemoved
	}
	// Unset, the conversation's default (the flag's) applies.
	if flags.IsSet(FlagRetryDelays) {
		if opts.policy.RetryDelays, err = parseRetryDelays(flags.GetStringSlice(FlagRetryDelays)); err != nil {
			return serverOptions{}, fmt.Errorf("invalid --%s: %w", FlagRetryDelays, err)
		}
	}
	if opts.bind, err = httpmw.ParseBindAddress(flags.GetString(FlagBind)); err != nil {
		return serverOptions{}, fmt.Errorf("invalid --%s: %w", FlagBind, err)
	}
	return opts, nil
}

// stateDBSetting is the state database --state-db names: none when it is
// empty, off or none, which turn the state database off.
func stateDBSetting(flags flagSource, port int) string {
	value := flags.GetString(FlagStateDB)
	if value == "off" || value == "none" {
		return ""
	}
	return expandHome(instanceapi.ExpandPlaceholders(value, port))
}

// defaultStateDB is the state database of a server without --state-db,
// so that a restart, whatever its cause, keeps the conversation and the
// agent resumes its session: state/<port>-<agent>-<directory>.db beside
// the config file (~/.agentapi/state/3284-claude-1a2b3c4d.db), where
// <directory> is the start of the SHA-256 of the working directory. A
// database another agent or directory wrote is refused at startup
// (checkRestoredIdentity), so each gets its own file; the same agent
// started again in the same directory on the same port continues its
// conversation. None on port 0, which every server on a random port
// would share, or without a home directory for the config file.
func defaultStateDB(flags flagSource, port int, agentType instanceapi.AgentType, cwd string) string {
	if port == 0 || agentType == "" {
		return ""
	}
	config := flags.GetString(FlagConfig)
	if config == "" {
		config, _ = userconfig.DefaultPath()
	}
	if config == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(cwd))
	name := fmt.Sprintf("%d-%s-%s.db", port, agentType, hex.EncodeToString(sum[:4]))
	return expandHome(filepath.Join(filepath.Dir(config), "state", name))
}

// expandHome replaces a leading ~ of path, a path setting, with the home
// directory. A shell does that for a flag, but not for the config file, a
// variable or --flag=~/….
func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[1:])
}

// errACPRemoved answers --experimental-acp.
var errACPRemoved = errors.New("the experimental ACP transport was removed: AgentAPI runs Claude Code, Codex, Pi and Antigravity CLI natively")

// readPipedPrompt returns what was piped to AgentAPI's stdin, the initial
// prompt when --initial-prompt isn't given.
func readPipedPrompt(logger *slog.Logger) (string, error) {
	if isatty.IsTerminal(os.Stdin.Fd()) {
		return "", nil
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", fmt.Errorf("failed to read stdin: %w", err)
	}
	if len(data) > 0 {
		logger.Info("Read initial prompt from stdin", "bytes", len(data))
	}
	return string(data), nil
}

// maxRetries is the most retries --retry-delays may list.
const maxRetries = 100

// parseRetryDelays reads --retry-delays: durations such as 30s or 2m, given
// as a list, comma- or space-separated, a delay*n repeating one n times.
// None, off or 0 turn retries off, which is an empty list rather than nil
// (the default).
func parseRetryDelays(values []string) ([]time.Duration, error) {
	delays := []time.Duration{}
	for _, value := range values {
		for _, field := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
			if field == "off" || field == "0" {
				return []time.Duration{}, nil
			}
			// 5m*12: the delay twelve times.
			delay, times, repeated := strings.Cut(field, "*")
			count := 1
			if repeated {
				n, err := strconv.Atoi(times)
				if err != nil || n < 1 {
					return nil, fmt.Errorf("%s: repeat a delay 1 or more times", field)
				}
				count = n
			}
			d, err := time.ParseDuration(delay)
			if err != nil {
				return nil, err
			}
			if d <= 0 {
				return nil, fmt.Errorf("%s: a delay is longer than 0", field)
			}
			if len(delays)+count > maxRetries {
				return nil, fmt.Errorf("more than %d retries", maxRetries)
			}
			delays = append(delays, slices.Repeat([]time.Duration{d}, count)...)
		}
	}
	return delays, nil
}

// heartbeatOption is the webhook heartbeat interval of
// --webhook-heartbeat, where 0 turns it off.
func heartbeatOption(interval time.Duration) time.Duration {
	if interval <= 0 {
		return -1
	}
	return interval
}
