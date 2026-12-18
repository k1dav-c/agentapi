package hub

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/pprof"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/httpmw"
	"github.com/coder/agentapi/lib/hub"
	"github.com/coder/agentapi/lib/hub/providers"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/logctx"
)

// defaultHubPort is where agentapi hub serve listens by default.
const defaultHubPort = 3290

// stopTimeout is how long the hub waits for its watchers when it stops.
const stopTimeout = 10 * time.Second

func serveCmd() *cobra.Command {
	var (
		port          int
		bind          string
		token         string
		noToken       bool
		secret        string
		refuseShared  bool
		instanceToken string
		statePath     string
		allowedHosts  []string
		logLevel      string
		dispatchToken string
		githubApp     string
		loopback      bool
		loopbackInst  bool
		pushHosts     []string
		backup        backupFlags
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run a hub: watch many AgentAPIs and open any of them in the chat",
		Long: "Run a hub. AgentAPIs join it with agentapi hub join <this hub>/hooks: their signed instance.* events " +
			"add them, and the hub follows each one's summary. Sign in at the hub's address with --token to see them " +
			"all and open any of them in the chat; the hub sends the instances' API token (--instance-token) for you. " +
			"With --no-token everyone who reaches the hub is in: only for a hub behind a sign-in of its own, such as a " +
			"Coder workspace app or a private VPN.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			token = firstSet(token, os.Getenv("AGENTAPI_HUB_TOKEN"))
			secret = firstSet(secret, os.Getenv("AGENTAPI_HUB_SECRET"))
			instanceToken = firstSet(instanceToken, os.Getenv("AGENTAPI_HUB_INSTANCE_TOKEN"), os.Getenv("AGENTAPI_API_TOKEN"))
			dispatchToken = firstSet(dispatchToken, os.Getenv("AGENTAPI_HUB_DISPATCH_TOKEN"))
			if !cmd.Flags().Changed("allow-loopback-instances") {
				if env := os.Getenv("AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES"); env != "" {
					var err error
					if loopbackInst, err = strconv.ParseBool(env); err != nil {
						return fmt.Errorf("AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES=%q: %w", env, err)
					}
				}
			}
			if statePath == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return fmt.Errorf("find the home directory: %w (set --state)", err)
				}
				statePath = filepath.Join(home, ".agentapi", "hub", "instances.json")
			}
			if len(allowedHosts) > 0 {
				var err error
				if allowedHosts, err = httpmw.ParseAllowedHosts(allowedHosts); err != nil {
					return fmt.Errorf("--allowed-hosts: %w", err)
				}
			}
			level, err := logctx.ParseLevel(firstSet(logLevel, os.Getenv("AGENTAPI_HUB_LOG_LEVEL")))
			if err != nil {
				return fmt.Errorf("invalid --log-level: %w", err)
			}
			logger := slog.New(slog.NewTextHandler(cmd.OutOrStdout(), &slog.HandlerOptions{Level: level}))
			// Listening first, the join URLs name the port it got (--port 0).
			listener, err := net.Listen("tcp", net.JoinHostPort(bind, strconv.Itoa(port)))
			if err != nil {
				return err
			}
			port = listener.Addr().(*net.TCPAddr).Port
			// The hub's database, which refuses the files of a hub before
			// it.
			backupConfig, err := backup.config()
			if err != nil {
				_ = listener.Close()
				return err
			}
			storage, err := hub.OpenStorage(statePath, hub.StorageOptions{Logger: logger, Dispatch: true, GitHubAppPath: githubApp, Backup: backupConfig})
			if err != nil {
				_ = listener.Close()
				return err
			}
			// Closed last, after the hub and the dispatch wrote their last
			// changes.
			defer func() {
				if err := storage.Close(); err != nil {
					logger.Error("Failed to write the hub's database", "error", err)
				}
			}()
			if !refuseShared {
				if env := os.Getenv("AGENTAPI_HUB_REFUSE_SHARED_SECRET"); env != "" {
					if refuseShared, err = strconv.ParseBool(env); err != nil {
						_ = listener.Close()
						return fmt.Errorf("AGENTAPI_HUB_REFUSE_SHARED_SECRET=%q: %w", env, err)
					}
				}
			}
			// The machines' keys, which the hub and the dispatch check.
			machines, err := storage.MachineKeys(secret, refuseShared, logger)
			if err != nil {
				_ = listener.Close()
				return err
			}
			switch {
			case secret != "" && !refuseShared:
				logger.Warn("The hub accepts its shared secret (--secret) from machines without a key of their own; join each machine again with a join code (Hub settings → Machines), then start the hub with --refuse-shared-secret")
			case secret != "":
				logger.Info("The hub refuses its shared secret (--refuse-shared-secret): only machines with a key of their own report to it")
			}
			d, err := dispatch.New(dispatch.Config{
				Store:    storage.DispatchStore(),
				Machines: machines, DispatchToken: dispatchToken, Logger: logger, AllowLoopback: loopback,
			})
			if err != nil {
				_ = listener.Close()
				return err
			}
			// Its last changes, on any way out.
			defer d.Close()
			h, err := hub.New(hub.Config{
				Token: token, NoToken: noToken, Secret: secret, RefuseSharedSecret: refuseShared, Machines: machines, InstanceToken: instanceToken, Bind: bind, Port: port,
				Storage: storage, AllowedHosts: allowedHosts, Logger: logger, Dispatch: d,
				OpenRouterURL: providers.OpenRouterModelsURL, PushServiceHosts: pushHosts, AllowLoopbackInstances: loopbackInst,
			})
			if err != nil {
				_ = listener.Close()
				return err
			}
			if noToken {
				logger.Warn("The hub has no token: everyone who reaches it sees the instances and opens them, with their API token")
				if len(allowedHosts) == 0 && !loopbackHost(bind) {
					logger.Warn("The hub answers to any name: a site's page can reach it through a name of the site's that points at the hub's address (DNS rebinding); set --allowed-hosts to the names you open the hub by")
				}
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			srv := &http.Server{
				Addr:              net.JoinHostPort(bind, strconv.Itoa(port)),
				Handler:           h.Handler(),
				ReadHeaderTimeout: 10 * time.Second,
				IdleTimeout:       2 * time.Minute,
			}
			done := make(chan struct{})
			go func() {
				h.Run(ctx)
				close(done)
			}()
			serveErr := make(chan error, 1)
			go func() { serveErr <- srv.Serve(listener) }()
			logger.Info("Hub listening", "address", srv.Addr, "webhook", "/hooks", "database", storage.Path())
			logJoin(logger, h.JoinURLs(), port)
			// The instances' last changes, on any way out.
			defer func() {
				if err := h.Close(); err != nil {
					logger.Error("Failed to keep the hub's instances", "error", err)
				}
			}()
			select {
			case err := <-serveErr:
				stop()
				<-done
				return err
			case <-ctx.Done():
			}
			// Close, not Shutdown: the browsers' event streams don't end by
			// themselves.
			_ = srv.Close()
			select {
			case <-done:
			case <-time.After(stopTimeout):
				// The instances' watchers should end at once; one that
				// doesn't must not keep the hub from stopping (a restart,
				// an update). Its stack says where it waits.
				logger.Error("The hub's watchers didn't stop; stopping anyway", "after", stopTimeout)
				_ = pprof.Lookup("goroutine").WriteTo(os.Stderr, 1)
			}
			if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&port, "port", defaultHubPort, "Port to listen on")
	cmd.Flags().StringVar(&bind, "bind", "", "Address to listen on, such as this machine's VPN address (default all interfaces)")
	cmd.Flags().StringVar(&token, "token", "", "Token browsers sign in with (default $AGENTAPI_HUB_TOKEN); required, unless --no-token")
	cmd.Flags().BoolVar(&noToken, "no-token", false, "Let in everyone who reaches the hub, without signing in: only behind a sign-in of its own (a Coder workspace app, a private VPN)")
	cmd.Flags().StringVar(&secret, "secret", "", "Shared secret machines without a key of their own sign their events with, as given to agentapi hub join --secret (default $AGENTAPI_HUB_SECRET); deprecated: machines join with a join code instead")
	cmd.Flags().BoolVar(&refuseShared, "refuse-shared-secret", false, "Refuse the shared secret (--secret) from every machine: only machines with a key of their own report to the hub (default $AGENTAPI_HUB_REFUSE_SHARED_SECRET)")
	cmd.Flags().StringVar(&instanceToken, "instance-token", "", "API token sent to the AgentAPIs (default $AGENTAPI_HUB_INSTANCE_TOKEN, else $AGENTAPI_API_TOKEN)")
	cmd.Flags().StringVar(&statePath, "state", "", "The hub's state: its database is next to this path, named after it (hub.db for instances.json, <name>.db for <name>.json) (default ~/.agentapi/hub/instances.json)")
	cmd.Flags().StringVar(&dispatchToken, "dispatch-token", "", "Token a client (a GitHub workflow's runner) calls POST /api/dispatch with, and nothing else (default $AGENTAPI_HUB_DISPATCH_TOKEN)")
	cmd.Flags().BoolVar(&loopback, "allow-loopback-launchers", false, "Call a launcher at a loopback address, such as one on this machine that joined the hub by localhost (by default the hub calls launchers on other addresses only)")
	cmd.Flags().BoolVar(&loopbackInst, "allow-loopback-instances", false, "Reach instances at a loopback address, such as one on this machine at http://127.0.0.1:3284 (default $AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES; by default the hub reaches instances on other addresses only, and shows one on loopback unreachable)")
	cmd.Flags().StringVar(&githubApp, "github-app-file", "", "The GitHub App file of a hub before 5.17, which the hub refuses to start a new database next to (default github-app.json next to --state); the database keeps the app /github/connect registers")
	_ = cmd.Flags().MarkDeprecated("github-app-file", "the hub keeps its GitHub App in its database; the flag only names a file of a hub before 5.17, which it refuses to start a new database next to")
	cmd.Flags().StringVar(&logLevel, "log-level", "", "Least important level to log: "+logctx.LevelNames+" (default $AGENTAPI_HUB_LOG_LEVEL, else info)")
	cmd.Flags().StringSliceVar(&pushHosts, "push-service-hosts", nil, "Hosts the hub sends Web Push to besides the browsers' push services (Google's, Apple's, Mozilla's, Microsoft's): a name, or .domain for its subdomains (comma-separated)")
	cmd.Flags().StringSliceVar(&allowedHosts, "allowed-hosts", nil, "Names browsers open the hub by, besides IP addresses and localhost, which always work (hostnames only, comma-separated; '*' for any); without it the hub answers to any name")
	backup.addFlags(cmd)
	return cmd
}

// backupFlags are the flags of the database's snapshots.
type backupFlags struct {
	interval time.Duration
	dir      string
	days     int
	weeks    int
}

func (b *backupFlags) addFlags(cmd *cobra.Command) {
	cmd.Flags().DurationVar(&b.interval, "backup-interval", hubdb.DefaultBackupInterval, "How often the hub snapshots its database, besides when it starts and before a schema migration; 0 takes no snapshots")
	cmd.Flags().StringVar(&b.dir, "backup-dir", "", "Where the snapshots go (default backups next to the database, e.g. ~/.agentapi/hub/backups)")
	cmd.Flags().IntVar(&b.days, "backup-keep-days", hubdb.DefaultBackupDays, "Snapshots kept: the newest of each of this many days")
	cmd.Flags().IntVar(&b.weeks, "backup-keep-weeks", hubdb.DefaultBackupWeeks, "Snapshots kept besides: the newest of each of this many weeks (0 keeps none for the weeks)")
}

// config is the snapshots' configuration; nil takes none.
func (b *backupFlags) config() (*hubdb.BackupConfig, error) {
	switch {
	case b.interval < 0:
		return nil, errors.New("--backup-interval must not be negative")
	case b.interval == 0:
		return nil, nil
	case b.days < 1:
		return nil, errors.New("--backup-keep-days must be at least 1, which keeps the newest snapshot")
	case b.weeks < 0:
		return nil, errors.New("--backup-keep-weeks must not be negative")
	}
	weeks := b.weeks
	if weeks == 0 {
		weeks = -1
	}
	return &hubdb.BackupConfig{Dir: b.dir, Interval: b.interval, Days: b.days, Weeks: weeks}, nil
}

// logJoin logs the command that joins a machine to the hub, for each URL
// machines may reach it by. It leaves the join code out: the hub's page
// makes one.
func logJoin(logger *slog.Logger, urls []hub.JoinURL, port int) {
	if len(urls) == 0 {
		urls = []hub.JoinURL{{URL: fmt.Sprintf("http://<this machine>:%d/hooks", port)}}
	}
	for _, u := range urls {
		var args []any
		if u.Interface != "" {
			args = append(args, "interface", u.Interface)
		}
		args = append(args, "command", "agentapi hub join "+u.URL+" --public-url 'http://{ip}:{port}'")
		logger.Info("To join a machine, run this on it with AGENTAPI_HUB_JOIN_CODE set to a join code from the hub's page", args...)
	}
	logger.Info("The Add dialog (+) of the hub's page has the command, and a prompt for an agent on the machine")
}

func firstSet(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
