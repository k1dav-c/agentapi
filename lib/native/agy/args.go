package agy

import (
	"fmt"
	"slices"
	"strings"
)

// flagKind is how filterArgs handles one of agy's options.
type flagKind int

const (
	// valueFlag takes the next argument as its value.
	valueFlag flagKind = iota + 1
	// switchFlag takes no value, or one after "=".
	switchFlag
	// reservedFlag makes agy do something other than serve ACP, or picks
	// what the adapter picks over ACP. It is refused.
	reservedFlag
)

type agyFlag struct {
	kind flagKind
	// reason says why a reserved flag is refused.
	reason string
}

const (
	reasonExits    = "it makes agy exit"
	reasonInternal = "it is agy's own, for its worker processes"
	reasonSettings = "pick it in the settings, which AgentAPI applies over ACP"
	reasonSession  = "the adapter opens the session over ACP"
	reasonMode     = "the adapter runs agy acp"
)

// agyFlags are the options of `agy acp` (agy 1.5). agy reads them with
// Go's flag package, so -flag and --flag are the same option.
var agyFlags = map[string]agyFlag{
	"--login":  {reservedFlag, reasonExits},
	"--help":   {reservedFlag, reasonExits},
	"-h":       {reservedFlag, reasonExits},
	"--worker": {reservedFlag, reasonInternal},

	// Options of agy's terminal UI, which `agy acp` doesn't take.
	"--model":         {reservedFlag, reasonSettings},
	"--effort":        {reservedFlag, reasonSettings},
	"--mode":          {reservedFlag, reasonSettings},
	"--continue":      {reservedFlag, reasonSession},
	"-c":              {reservedFlag, reasonSession},
	"--conversation":  {reservedFlag, reasonSession},
	"--resume":        {reservedFlag, reasonSession},
	"-r":              {reservedFlag, reasonSession},
	"--print":         {reservedFlag, reasonMode},
	"-p":              {reservedFlag, reasonMode},
	"--prompt":        {reservedFlag, reasonMode},
	"-i":              {reservedFlag, reasonMode},
	"--output-format": {reservedFlag, reasonMode},
	"--input-format":  {reservedFlag, reasonMode},

	"--add-dir":                  {kind: valueFlag},
	"--agent":                    {kind: valueFlag},
	"--app-data-dir":             {kind: valueFlag},
	"--app_data_dir":             {kind: valueFlag},
	"--cli_dir_name":             {kind: valueFlag},
	"--cli_log_file":             {kind: valueFlag},
	"--log-file":                 {kind: valueFlag},
	"--cloud_code_endpoint":      {kind: valueFlag},
	"--gemini-dir":               {kind: valueFlag},
	"--gemini_dir":               {kind: valueFlag},
	"--ide-mcp-port":             {kind: valueFlag},
	"--ide_mcp_port":             {kind: valueFlag},
	"--override_user_agent_name": {kind: valueFlag},

	"--dangerously-skip-permissions":   {kind: switchFlag},
	"--disable-telemetry":              {kind: switchFlag},
	"--disable_telemetry":              {kind: switchFlag},
	"--include-default-customizations": {kind: switchFlag},
	"--is_google3_workspace":           {kind: switchFlag},
	"--is_google_internal":             {kind: switchFlag},
	"--process-per-session":            {kind: switchFlag},
	"--sandbox":                        {kind: switchFlag},
	"--stdio":                          {kind: switchFlag},
	"--use_stubby_auth":                {kind: switchFlag},
}

// subcommands are agy's commands other than acp, which don't run the
// agent.
var subcommands = []string{"agent", "agents", "changelog", "conversations", "help", "install", "mcp", "mic-serve", "models", "plugin", "plugins", "remote-control", "update"}

// flagName is the option's name, with two dashes: agy takes -flag for
// --flag.
func flagName(arg string) string {
	name, _, _ := strings.Cut(arg, "=")
	if len(name) > 2 && !strings.HasPrefix(name, "--") {
		return "-" + name
	}
	return name
}

// filterArgs checks the user's arguments: the options of `agy acp`, with
// "acp" itself allowed first. It refuses the options that make agy exit
// or that pick what the adapter picks, other commands and a prompt. An
// option it doesn't know is passed on with the arguments up to the next
// option.
func filterArgs(args []string) ([]string, error) {
	if len(args) > 0 && args[0] == "acp" {
		args = args[1:]
	}
	if len(args) > 0 && slices.Contains(subcommands, args[0]) {
		return nil, fmt.Errorf("agy %s is a command of its own, not an agent AgentAPI can run", args[0])
	}
	var kept []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") || arg == "-" || arg == "--" {
			return nil, fmt.Errorf("the native transport sends messages over ACP; remove the prompt %q from the agy arguments", arg)
		}
		name := flagName(arg)
		_, _, hasValue := strings.Cut(arg, "=")
		flag, known := agyFlags[name]
		end := i + 1
		switch {
		case hasValue:
		case flag.kind == valueFlag:
			if end >= len(args) {
				return nil, fmt.Errorf("agy option %s needs a value", name)
			}
			end++
		case !known:
			for end < len(args) && !strings.HasPrefix(args[end], "-") {
				end++
			}
		}
		if flag.kind == reservedFlag {
			return nil, fmt.Errorf("agy option %s is not supported by the native transport: %s", name, flag.reason)
		}
		kept = append(kept, args[i:end]...)
		i = end - 1
	}
	return kept, nil
}

// skipsPermissions reports whether args make agy approve every tool
// itself: the adapter has no approval to answer then, whatever the mode.
func skipsPermissions(args []string) bool {
	return slices.ContainsFunc(args, func(arg string) bool {
		_, value, _ := strings.Cut(arg, "=")
		return flagName(arg) == "--dangerously-skip-permissions" && value != "false"
	})
}

// acpArgs is the command line after the program: the acp command and the
// user's options.
func acpArgs(args []string) []string {
	return append([]string{"acp"}, args...)
}
