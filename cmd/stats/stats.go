package stats

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/coder/agentapi/lib/httpmw"
	"github.com/coder/agentapi/lib/logctx"
	"github.com/coder/agentapi/lib/orgstats/collector"
)

const (
	defaultPort = 3291
	stopTimeout = 10 * time.Second
)

// Cmd is agentapi stats.
func Cmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stats",
		Short: "Collect how the people of an organization use Tendyard, from those who turned it on",
	}
	cmd.AddCommand(serveCmd())
	return cmd
}

func serveCmd() *cobra.Command {
	var (
		config   collector.Config
		port     int
		bind     string
		logLevel string
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the organization's statistics collector",
		Long: "Run an organization's statistics collector. Sign in at its address with --token, add each person, and give " +
			"them their link. A person who pastes it in their hub (Hub settings > Organization) sees what the hub would " +
			"report, and turns it on: from then on the hub reports a day's numbers once the day is over. The collector " +
			"gets cost, tokens, work time, task counts and feature counts, by person; never a question or an answer, a " +
			"project, a file, a machine's name or a key. Nothing leads from it back to a hub.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			config.Token = cmp.Or(config.Token, os.Getenv("AGENTAPI_STATS_TOKEN"))
			config.Organization = cmp.Or(config.Organization, os.Getenv("AGENTAPI_STATS_ORGANIZATION"))
			if config.Path == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return fmt.Errorf("find the home directory: %w (set --database)", err)
				}
				config.Path = filepath.Join(home, ".agentapi", "stats", "stats.db")
			}
			if len(config.AllowedHosts) > 0 {
				var err error
				if config.AllowedHosts, err = httpmw.ParseAllowedHosts(config.AllowedHosts); err != nil {
					return fmt.Errorf("--allowed-hosts: %w", err)
				}
			}
			level, err := logctx.ParseLevel(cmp.Or(logLevel, os.Getenv("AGENTAPI_STATS_LOG_LEVEL")))
			if err != nil {
				return fmt.Errorf("invalid --log-level: %w", err)
			}
			config.Logger = slog.New(slog.NewTextHandler(cmd.OutOrStdout(), &slog.HandlerOptions{Level: level}))
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return serve(ctx, config, net.JoinHostPort(bind, strconv.Itoa(port)))
		},
	}
	cmd.Flags().StringVar(&config.Organization, "organization", "", "The organization's name, which people see before they turn reporting on (default $AGENTAPI_STATS_ORGANIZATION); required")
	cmd.Flags().StringVar(&config.Token, "token", "", "Token a browser signs in with to see the figures and manage the people (default $AGENTAPI_STATS_TOKEN); required")
	cmd.Flags().IntVar(&port, "port", defaultPort, "Port to listen on")
	cmd.Flags().StringVar(&bind, "bind", "", "Address to listen on (default all interfaces)")
	cmd.Flags().StringVar(&config.Path, "database", "", "The collector's database (default ~/.agentapi/stats/stats.db)")
	cmd.Flags().IntVar(&config.KeepDays, "keep-days", collector.DefaultKeepDays, "How many days of figures to keep, at least 90")
	cmd.Flags().StringSliceVar(&config.AllowedHosts, "allowed-hosts", nil, "Names browsers open the collector by, besides IP addresses and localhost, which always work (hostnames only, comma-separated; '*' for any); without it the collector answers to any name")
	cmd.Flags().StringVar(&logLevel, "log-level", "", "Least important level to log: "+logctx.LevelNames+" (default $AGENTAPI_STATS_LOG_LEVEL, else info)")
	return cmd
}

// serve runs the collector at address until ctx ends.
func serve(ctx context.Context, config collector.Config, address string) (err error) {
	c, err := collector.New(config)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.Close()) }()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pruned := make(chan struct{})
	go func() {
		defer close(pruned)
		c.Run(ctx)
	}()
	srv := &http.Server{Handler: c.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()
	config.Logger.Info("Statistics collector listening", "address", listener.Addr().String(), "database", config.Path)
	select {
	case err = <-served:
	case <-ctx.Done():
		stopping, done := context.WithTimeout(context.Background(), stopTimeout)
		defer done()
		err = srv.Shutdown(stopping)
	}
	cancel()
	<-pruned
	return err
}
