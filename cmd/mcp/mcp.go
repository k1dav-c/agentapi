package mcp

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/coder/agentapi/internal/version"
	"github.com/coder/agentapi/lib/hubmcp"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/userconfig"
)

// Cmd is agentapi mcp.
func Cmd() *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Let an agent look up earlier tasks on the hub (an MCP server)",
		Long: "An MCP server on stdin and stdout, for an agent on a machine that joined a hub: search_tasks and get_task " +
			"read what the agents of every machine worked on, list_agents who they are. Nothing it does changes anything. " +
			"Turn it on in Hub settings → Tasks, then add it to the agent:\n\n" +
			"  claude mcp add --scope user tendyard -- agentapi mcp\n" +
			"  codex mcp add tendyard -- agentapi mcp",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := userconfig.DefaultPath()
			if err != nil {
				return err
			}
			client, err := joined(path)
			if err != nil {
				return err
			}
			return hubmcp.Serve(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout(), client, version.Version)
		},
	}
}

// joined is the client of the hub the config file at path names.
func joined(path string) (*hubmcp.Client, error) {
	config, err := userconfig.Load(path)
	if err != nil {
		return nil, err
	}
	text := func(key string) string {
		value, _ := config[key].(string)
		return value
	}
	url, key, machine := text("webhook-url"), text("webhook-secret"), text("hub-machine")
	switch {
	case url == "" || key == "":
		return nil, errors.New("this machine hasn't joined a hub: run the join command from the hub's + (agentapi hub join)")
	case !instanceapi.IsMachineKey(key):
		return nil, fmt.Errorf("this machine joined %s with its shared secret: join it again with a join code, so it has a key of its own", url)
	}
	if machine == "" {
		if machine, err = os.Hostname(); err != nil {
			return nil, err
		}
	}
	return &hubmcp.Client{HubURL: url, Machine: machine, Key: key, HTTP: &http.Client{Timeout: 30 * time.Second}}, nil
}
