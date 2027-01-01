package host

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/coder/agentapi/lib/host"
	"github.com/coder/agentapi/lib/logctx"
)

// nothingToDo is what serve says, and install warns of, when the usage
// report is off.
const nothingToDo = "the usage report is off (usage-report: false in the host section, or --no-usage-report), so agentapi host has nothing to do"

// HostCmd is agentapi host.
func HostCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "host",
		Short: "Report the usage of this machine's agents to its hub",
		Long: "Reads the session logs of Claude Code, Codex and Pi on this machine, sessions run outside AgentAPI " +
			"included, and reports what they used to the hub the machine joined: figures and directory names only. " +
			"agentapi host install runs it as a systemd user service.",
		// An unknown command fails: the git of an issue job left from before
		// 7.0 would read a printed help as its credentials.
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(serveCmd(), installCmd(), uninstallCmd(), statusCmd())
	return cmd
}

func serveCmd() *cobra.Command {
	var configPath, logLevel string
	noUsage, _ := strconv.ParseBool(os.Getenv("AGENTAPI_HOST_NO_USAGE_REPORT"))
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Report the machine's usage every five minutes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			level, err := logctx.ParseLevel(logLevel)
			if err != nil {
				return err
			}
			logger := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{Level: level}))
			config, err := host.LoadConfig(configPath)
			if err != nil {
				return err
			}
			if noUsage || !config.ReportsUsage() {
				// Not an error: systemd would start it again and again.
				logger.Info("Stopping: " + nothingToDo)
				return nil
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			logger.Info("Reporting this machine's usage", "hub", config.HubURL)
			host.New(config, logger).Run(ctx)
			return nil
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "Config file (default ~/.agentapi/config.yaml)")
	cmd.Flags().StringVar(&logLevel, "log-level", "info", "Least important level to log: debug, info, warn, error")
	cmd.Flags().BoolVar(&noUsage, "no-usage-report", noUsage, "Don't report the usage of this machine's agents to the hub (AGENTAPI_HOST_NO_USAGE_REPORT; usage-report: false in the host section)")
	return cmd
}

func statusCmd() *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the hub the machine reports to and whether the service runs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			config, err := host.LoadConfig(configPath)
			if err != nil {
				return err
			}
			hub, report := config.HubURL, "on"
			if !config.HasHub() {
				hub = "none (run agentapi hub join)"
			}
			if !config.ReportsUsage() {
				report = "off"
			}
			// is-active says the state, and fails for all but active.
			state, err := run(cmd.Context(), "systemctl", "--user", "is-active", serviceName)
			if state = strings.TrimSpace(state); state == "" || (err != nil && strings.Contains(state, "\n")) {
				state = "unknown"
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Hub: %s\nUsage report: %s\nService: %s\n", hub, report, state)
			return err
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "Config file (default ~/.agentapi/config.yaml)")
	return cmd
}

// run runs a command, returning its output and an error naming it. Tests
// replace it, so they don't reach the machine's systemd.
var run = func(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}
