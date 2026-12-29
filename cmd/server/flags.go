package server

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/coder/agentapi/lib/logctx"
	"github.com/coder/agentapi/lib/native"
)

type flagSpec struct {
	name         string
	shorthand    string
	defaultValue any
	usage        string
	flagType     string
}

const (
	FlagType                   = "type"
	FlagPort                   = "port"
	FlagPrintOpenAPI           = "print-openapi"
	FlagChatBasePath           = "chat-base-path"
	FlagTermWidth              = "term-width"
	FlagTermHeight             = "term-height"
	FlagAllowedHosts           = "allowed-hosts"
	FlagAllowedOrigins         = "allowed-origins"
	FlagExit                   = "exit"
	FlagInitialPrompt          = "initial-prompt"
	FlagPidFile                = "pid-file"
	FlagExperimentalACP        = "experimental-acp"
	FlagStateDB                = "state-db"
	FlagTerminal               = "terminal"
	FlagAutoContinue           = "auto-continue"
	FlagRetryDelays            = "retry-delays"
	FlagAccountAutoSwitch      = "account-auto-switch"
	FlagPrices                 = "prices"
	FlagWebhookURL             = "webhook-url"
	FlagWebhookTimeout         = "webhook-timeout"
	FlagWebhookMaxAttempts     = "webhook-max-attempts"
	FlagWebhookPayloadTemplate = "webhook-payload-template"
	FlagWebhookEvents          = "webhook-events"
	FlagWebhookSecret          = "webhook-secret"
	FlagWebhookHeartbeat       = "webhook-heartbeat"
	FlagInstanceID             = "instance-id"
	FlagName                   = "name"
	FlagRegistry               = "registry"
	FlagConfig                 = "config"
	FlagRegistryDir            = "registry-dir"
	FlagPublicURL              = "public-url"
	FlagAPIToken               = "api-token"
	FlagBind                   = "bind"
	FlagLogLevel               = "log-level"
	FlagAllowUpdate            = "allow-update"
	FlagReportGitRepos         = "report-git-repos"
)

func CreateServerCmd() *cobra.Command {
	serverCmd := &cobra.Command{
		Use:   "server [agent]",
		Short: "Run the server",
		Long:  "Run the server with the specified agent (one of: " + agentNames + ")",
		Args:  cobra.MinimumNArgs(1),
		RunE:  runServerCmd,
	}

	for _, spec := range serverFlagSpecs() {
		switch spec.flagType {
		case "string":
			serverCmd.Flags().StringP(spec.name, spec.shorthand, spec.defaultValue.(string), spec.usage)
		case "int":
			serverCmd.Flags().IntP(spec.name, spec.shorthand, spec.defaultValue.(int), spec.usage)
		case "bool":
			serverCmd.Flags().BoolP(spec.name, spec.shorthand, spec.defaultValue.(bool), spec.usage)
		case "uint16":
			serverCmd.Flags().Uint16P(spec.name, spec.shorthand, spec.defaultValue.(uint16), spec.usage)
		case "stringSlice":
			serverCmd.Flags().StringSliceP(spec.name, spec.shorthand, spec.defaultValue.([]string), spec.usage)
		case "duration":
			serverCmd.Flags().DurationP(spec.name, spec.shorthand, spec.defaultValue.(time.Duration), spec.usage)
		default:
			panic(fmt.Sprintf("unknown flag type: %s", spec.flagType))
		}
		if err := viper.BindPFlag(spec.name, serverCmd.Flags().Lookup(spec.name)); err != nil {
			panic(fmt.Sprintf("failed to bind flag %s: %v", spec.name, err))
		}
	}

	// --api-token without a value auto-generates a token; --api-token=VALUE
	// uses the given value; omitting the flag entirely disables authentication.
	serverCmd.Flags().Lookup(FlagAPIToken).NoOptDefVal = "generate"

	// --experimental-acp says that ACP was removed rather than that the
	// flag is unknown.
	markHidden(serverCmd, FlagExperimentalACP)

	serverCmd.Flags().Bool(FlagValidate, false, "Check the settings as a start would, without starting anything, print ok or why it wouldn't start, and exit")
	markHidden(serverCmd, FlagValidate)

	serverCmd.Flags().Bool(FlagExit, false, "Exit immediately after parsing arguments")
	markHidden(serverCmd, FlagExit)
	if err := viper.BindPFlag(FlagExit, serverCmd.Flags().Lookup(FlagExit)); err != nil {
		panic(fmt.Sprintf("failed to bind flag %s: %v", FlagExit, err))
	}

	viper.SetEnvPrefix("AGENTAPI")
	viper.AutomaticEnv()
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))

	return serverCmd
}

// markHidden hides the flag name of cmd from its help.
func markHidden(cmd *cobra.Command, name string) {
	if err := cmd.Flags().MarkHidden(name); err != nil {
		panic(fmt.Sprintf("failed to mark flag %s as hidden: %v", name, err))
	}
}

// serverFlagSpecs are the flags of agentapi server that viper binds.
func serverFlagSpecs() []flagSpec {
	return []flagSpec{
		{FlagType, "t", "", "The agent type (one of: " + agentNames + "); by default the agent command's name", "string"},
		{FlagPort, "p", 3284, "Port to run the server on", "int"},
		{FlagPrintOpenAPI, "P", false, "Print the OpenAPI schema to stdout and exit", "bool"},
		{FlagChatBasePath, "c", "/chat", "Base path for assets and routes used in the static files of the chat interface", "string"},
		{FlagTermWidth, "W", uint16(80), "Deprecated and without effect: the PTY transport's terminal width", "uint16"},
		{FlagTermHeight, "H", uint16(1000), "Deprecated and without effect: the PTY transport's terminal height", "uint16"},
		// localhost is the default host for the server. Port is ignored during matching.
		{FlagAllowedHosts, "a", []string{"localhost", "127.0.0.1", "[::1]"}, "HTTP allowed hosts besides IP addresses, which always pass (hostnames only, no ports or networks). Use '*' for all, comma-separated list via flag, space-separated list via AGENTAPI_ALLOWED_HOSTS env var", "stringSlice"},
		// localhost:3284 is the default origin when you open the chat interface in your browser. localhost:3000 and 3001 are used during development.
		{FlagAllowedOrigins, "o", []string{"http://localhost:3284", "http://localhost:3000", "http://localhost:3001"}, "HTTP allowed origins. Use '*' for all, comma-separated list via flag, space-separated list via AGENTAPI_ALLOWED_ORIGINS env var", "stringSlice"},
		{FlagInitialPrompt, "I", "", "Initial prompt, sent as the first message once the agent is ready. Read from stdin if piped (e.g., echo 'prompt' | agentapi server -- claude)", "string"},
		{FlagPidFile, "", "", "Path to file where the server process ID will be written for shutdown scripts; {port} and {hostname} are filled in", "string"},
		{FlagExperimentalACP, "", false, "Removed: the ACP transport is no longer available", "bool"},
		{FlagStateDB, "", "", "Path to a SQLite file that keeps the conversation (messages, tool calls, requests, queue) when AgentAPI restarts, and the agent resumes its session. {port} and {hostname} are filled in. By default state/<port>-<agent>-<directory>.db beside the config file (~/.agentapi/state/), one per agent and working directory; off turns it off", "string"},
		{FlagTerminal, "", true, "Offer a shell in the agent's working directory to the chat (its Terminal button) and at GET /terminal", "bool"},
		{FlagAutoContinue, "", false, "When a usage limit stops the agent's turn, continue it once the limit resets, if the agent says when", "bool"},
		{FlagAccountAutoSwitch, "", true, "When a usage limit stops the turn of Claude Code or Codex, start it again on the next account (agentapi account add) that is signed in and not limited, on the same session, and continue the turn there; without one, --auto-continue applies", "bool"},
		{FlagRetryDelays, "", native.FormatDelays(native.DefaultRetryDelays()), "When the agent's turn fails on an upstream error that may pass (an HTTP 5xx or 429, an overloaded API), wait this long and ask the agent to go on: one delay per retry in a row (5m*12 is 5m twelve times), after which the failure is an error. Comma-separated via flag, space-separated via AGENTAPI_RETRY_DELAYS; off (or 0) turns retries off", "stringSlice"},
		{FlagPrices, "", "", "JSON file of model prices per million tokens, which add to or replace the built-in ones for the sessions' API-equivalent cost (GET /sessions, GET /cost)", "string"},
		{FlagWebhookURL, "", "", "URL the webhook events are POSTed to (by default only run.status_changed; see --webhook-events)", "string"},
		{FlagWebhookTimeout, "", 10 * time.Second, "Timeout for each webhook delivery attempt", "duration"},
		{FlagWebhookMaxAttempts, "", 3, "Maximum webhook delivery attempts", "int"},
		{FlagWebhookPayloadTemplate, "", "", "Go text/template for custom webhook POST body. Available fields: .ID, .Type, .CreatedAt, .Instance, .Data (the event's data), and for run.status_changed .ServerID, .Status, .PreviousStatus, .AgentType, .Transport", "string"},
		{FlagWebhookEvents, "", []string{}, "Webhook events to send: event types (task.completed), groups (task.*) or * for all. Default: run.status_changed. Comma-separated via flag, space-separated via AGENTAPI_WEBHOOK_EVENTS", "stringSlice"},
		{FlagWebhookSecret, "", "", "Secret that signs every webhook delivery: X-AgentAPI-Signature-256 is sha256= and the hex HMAC-SHA256 of <X-AgentAPI-Timestamp>.<body>", "string"},
		{FlagWebhookHeartbeat, "", 60 * time.Second, "How often the instance.heartbeat webhook event is sent; 0 turns it off", "duration"},
		{FlagInstanceID, "", "", "Identifies this AgentAPI to clients that watch many (GET /summary) and in every webhook event (default <hostname>:<port>)", "string"},
		{FlagName, "", "", "What clients that watch many AgentAPIs call this one, in GET /summary and webhook events (default the working directory's name)", "string"},
		{FlagRegistry, "", true, "While serving, keep an entry in the registry directory, where agentapi list and clients that watch many AgentAPIs find the ones running on this machine", "bool"},
		{FlagRegistryDir, "", "", "Registry directory (default ~/.agentapi/instances)", "string"},
		{FlagConfig, "", "", "Settings file: agentapi server flags by name (YAML), below flags and AGENTAPI_* variables; agentapi hub join writes it (default ~/.agentapi/config.yaml)", "string"},
		{FlagPublicURL, "", "", "URL this AgentAPI is reached at, in GET /summary and every webhook event so clients and receivers can link to its chat or call its API; {port} and {hostname} are filled in, and {ip} with this machine's IPv4 address on the route to the webhook URL, looked up again while it runs (after DHCP gives the machine another address)", "string"},
		{FlagAPIToken, "", "", "API token for Bearer authentication. If set without a value, a random token is generated. Empty (default) disables authentication.", "string"},
		{FlagBind, "", "", "Address to listen on: an IP address or hostname without a port (e.g. 127.0.0.1 or ::1). Empty (default) listens on all interfaces", "string"},
		{FlagLogLevel, "", "info", "Least important level to log: " + logctx.LevelNames, "string"},
		{FlagAllowUpdate, "", false, "Let API clients, such as a hub, update AgentAPI to the latest release (POST /update), which then restarts in place, and update the agent's CLI (POST /agent/update), which restarts the agent; for AgentAPI, the program's directory must be writable by the user AgentAPI runs as", "bool"},
		{FlagReportGitRepos, "", true, "Tell the hub this AgentAPI joined which git repositories are around the working directory and up to three levels below it (the origin's owner and name, the path, the branch and when it was last used; no file contents, no credentials), so tasks and agents find who has one", "bool"},
	}
}
