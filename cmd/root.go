package cmd

import (
	"fmt"
	"os"

	"github.com/coder/agentapi/cmd/account"
	"github.com/coder/agentapi/cmd/host"
	"github.com/coder/agentapi/cmd/hub"
	"github.com/coder/agentapi/cmd/list"
	"github.com/coder/agentapi/cmd/mcp"
	"github.com/coder/agentapi/cmd/restart"
	"github.com/coder/agentapi/cmd/server"
	"github.com/coder/agentapi/cmd/stats"
	"github.com/coder/agentapi/cmd/update"
	"github.com/coder/agentapi/internal/version"
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:     "agentapi",
	Short:   "AgentAPI CLI",
	Long:    `AgentAPI - HTTP API for Claude Code, Codex, Pi and Antigravity CLI`,
	Version: version.Version,
	// Execute prints the error, once.
	SilenceErrors: true,
}

func Execute() {
	err := rootCmd.Execute()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func init() {
	rootCmd.AddCommand(server.CreateServerCmd())
	rootCmd.AddCommand(update.UpdateCmd)
	rootCmd.AddCommand(list.ListCmd)
	rootCmd.AddCommand(restart.RestartCmd)
	rootCmd.AddCommand(hub.HubCmd())
	rootCmd.AddCommand(host.HostCmd())
	rootCmd.AddCommand(account.Cmd())
	rootCmd.AddCommand(mcp.Cmd())
	rootCmd.AddCommand(stats.Cmd())
}
