package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	"github.com/coder/agentapi/lib/httpapi"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/logctx"
	"github.com/coder/agentapi/lib/pricing"
	"github.com/coder/agentapi/lib/providerlog"
	"github.com/coder/agentapi/lib/statedb"
)

// runServer runs the server for the agent command in flags' arguments until it stops. It returns errRestart
// once SIGUSR2 stopped it to run self again.
func runServer(ctx context.Context, logger *slog.Logger, flags *pflag.FlagSet, self *selfExec) (err error) {
	args := flags.Args()
	opts, err := loadServerOptions(viper.GetViper(), args)
	if err != nil {
		return err
	}
	opts.webhookSecretPinned = overConfigFile(flags, FlagWebhookSecret)
	if !opts.printOpenAPI {
		logger.Info("Driving the agent", "agentType", opts.agentType)
	}
	if opts.initialPrompt == "" {
		if opts.initialPrompt, err = readPipedPrompt(logger); err != nil {
			return err
		}
	}
	opts.initialPrompt = initialPromptOnce(opts.initialPrompt, opts.stateDB != "" && !opts.printOpenAPI, logger, self)
	resumeSession := carriedSession(opts, logger, self)
	// Printing the schema runs nothing to stop: it leaves the PID file, the
	// one of the server whose environment it may run in (make gen in an
	// agent's shell), alone.
	if opts.pidFile != "" && !opts.printOpenAPI {
		if err := writePIDFile(opts.pidFile, logger); err != nil {
			return fmt.Errorf("failed to write PID file: %w", err)
		}
		defer func() {
			// After a restart in place, the process goes on with the same
			// ID.
			if !errors.Is(err, errRestart) {
				cleanupPIDFile(opts.pidFile, logger)
			}
		}()
	}

	prices := pricing.Builtin()
	if opts.prices != "" {
		if prices, err = prices.WithFile(opts.prices); err != nil {
			return fmt.Errorf("--prices: %w", err)
		}
	}
	cwd, _ := os.Getwd()
	agent, err := startAgent(opts, cwd, logger)
	if err != nil {
		return err
	}
	var stateDB *statedb.DB
	if opts.stateDB != "" && !opts.printOpenAPI {
		if stateDB, err = statedb.Open(opts.stateDB, logger); err != nil {
			return err
		}
		defer func() {
			if err := stateDB.Close(); err != nil {
				logger.Error("Failed to close the state database", "error", err)
			}
		}()
		if self != nil {
			self.stateDB = stateDB
		}
	}
	apiToken, err := resolveAPIToken(opts, logger, self)
	if err != nil {
		return err
	}
	config := serverConfig(opts, agent, stateDB, apiToken, cwd, prices, self)
	config.ResumeSession = resumeSession
	srv, err := httpapi.NewServer(ctx, config)
	if err != nil {
		return fmt.Errorf("failed to create server: %w", err)
	}
	if stateDB == nil && self != nil {
		// Without a state database, the session the conversation is in
		// goes along to the program a restart in place runs.
		self.sessionRef = func() string { return carrySession(opts.agentType, srv.SessionRef()) }
	}
	if opts.printOpenAPI {
		fmt.Println(srv.GetOpenAPI())
		return nil
	}
	if warning := exposureWarning(opts.bind, apiToken, opts.terminal); warning != "" {
		logger.Warn(warning)
	}
	return serve(ctx, logger, srv, self)
}

// serverConfig is the configuration of the server for opts and agent;
// self, if set, restarts it in place.
func serverConfig(opts serverOptions, agent *runningAgent, stateDB *statedb.DB, apiToken, cwd string, prices *pricing.Table, self *selfExec) httpapi.ServerConfig {
	config := httpapi.ServerConfig{
		AgentType:           opts.agentType,
		Port:                opts.port,
		ChatBasePath:        opts.chatBasePath,
		AllowedHosts:        opts.allowedHosts,
		AllowedOrigins:      opts.allowedOrigins,
		InitialPrompt:       opts.initialPrompt,
		InitialPromptSent:   self.markInitialPromptSent,
		CWD:                 cwd,
		APIToken:            apiToken,
		Bind:                opts.bind,
		Webhook:             opts.webhook,
		ConfigPath:          userConfigPath(viper.GetViper()),
		WebhookSecretPinned: opts.webhookSecretPinned,
		Name:                opts.name,
		StateDB:             stateDB,
		RegistryDir:         opts.registryDir,
		// SIGUSR2 (handleSignals).
		RestartsInPlace: runtime.GOOS != "windows",
		ReportGitRepos:  opts.reportGitRepos,
		Update:          httpapi.UpdateConfig{Allowed: opts.allowUpdate},
	}
	if self != nil {
		config.Update.Program = self.path
		if config.RestartsInPlace {
			config.Update.Restart = func(ctx context.Context) error { return self.restart(ctx, "update") }
			// The download has to start with these settings before it
			// replaces the program, which a later start would run.
			config.Update.Releases.Check = self.checkDownload
		}
	}
	if !opts.printOpenAPI {
		config.Native = httpapi.NativeConfig{
			Factory:     agent.factory,
			UpdateAgent: agent.updateNative,
			AgentCLI:    agent.cli,
			GitDraft:    agent.gitDraft,
			Terminal:    opts.terminal,
			Policy:      opts.policy,
			Prices:      prices,
			Accounts:    agent.accounts,
			Drift:       agent.drift,
			HubLogin:    agent.hubLogin,
		}
		if agent.providers != nil {
			config.Native.Providers = agent.providers
			config.Native.ProviderProxy = agent.proxy
			if configPath := userConfigPath(viper.GetViper()); configPath != "" {
				// Beside the config file, as the hub's providers are.
				config.Native.ProviderLedger = providerlog.Open(filepath.Join(filepath.Dir(configPath), providerlog.FileName), providerlog.Options{})
			}
		}
		if opts.agentType == instanceapi.AgentTypePi {
			config.Native.PiSessionDir = piSessionDir(opts.agentArgs)
		}
	}
	if stateDB != nil {
		// Messages refer to uploads by path, so they are kept with the
		// state.
		config.UploadDir = opts.stateDB + ".uploads"
	}
	return config
}

// serve runs the server until a signal or a failed listener stops it, then
// stops the server and the agent. An agent that exits is started again,
// and the server goes on serving. It returns errRestart once SIGUSR2
// stopped it to run self again; self may be nil.
func serve(ctx context.Context, logger *slog.Logger, srv *httpapi.Server, self *selfExec) error {
	gracefulCtx, gracefulCancel := context.WithCancel(ctx)
	defer gracefulCancel()
	// Signals and restarts in place end gracefulCtx.
	self.arm(gracefulCtx, gracefulCancel, logger)
	handleSignals(gracefulCtx, gracefulCancel, logger, srv, self)
	logger.Info("Starting server", "address", srv.ListenAddr())

	serverErrCh := make(chan error, 1)
	go func() {
		defer close(serverErrCh)
		if err := srv.Start(); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, http.ErrServerClosed) {
			serverErrCh <- err
		}
	}()

	var err error
	select {
	case err = <-serverErrCh:
	case <-gracefulCtx.Done():
	}
	// Stops the HTTP server and the agent, which started before a
	// listener that failed.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if stopErr := srv.Stop(shutdownCtx); stopErr != nil {
		logger.Error("Failed to stop HTTP server", "error", stopErr)
	}
	if err != nil {
		return fmt.Errorf("failed to start server: %w", err)
	}
	if self.restarting() {
		return errRestart
	}
	return nil
}

// chatSignInURL returns the chat UI URL that signs the browser in with
// token. A server listening on all interfaces is opened through localhost.
func chatSignInURL(bind string, port int, token string) string {
	host := bind
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "localhost"
	}
	return fmt.Sprintf("http://%s/chat/embed#token=%s", net.JoinHostPort(host, strconv.Itoa(port)), url.QueryEscape(token))
}

// exposureWarning returns the warning for a server that anyone who can
// connect to it may use: it asks for no API token and listens on an address
// other machines can reach. It returns "" otherwise. terminal says whether
// the server offers its shell terminal.
func exposureWarning(bind, apiToken string, terminal bool) string {
	if apiToken != "" || isLoopbackHost(bind) {
		return ""
	}
	what := "the agent"
	if terminal {
		what = "the agent and the shell terminal"
	}
	return "No API token is set and the server listens on an address other machines can reach, " +
		"so anyone who can connect to it can use " + what +
		"; set --api-token, or --bind 127.0.0.1 to accept only local connections"
}

// isLoopbackHost reports whether listening on host (an IP address, a
// hostname, or "" for every interface) accepts only local connections.
func isLoopbackHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return strings.EqualFold(strings.TrimSuffix(host, "."), "localhost")
}

// runServerCmd runs agentapi server: it checks the settings (--validate),
// or runs the server and, once SIGUSR2 stopped it, the program again.
func runServerCmd(cmd *cobra.Command, _ []string) error {
	// The arguments are fine: an error from here on isn't a usage
	// error.
	cmd.SilenceUsage = true
	// First, so that a SIGUSR2 while the server starts doesn't end
	// it (listenForRestart).
	self := newSelfExec()
	// The --exit flag is used for testing validation of flags in the test suite
	if viper.GetBool(FlagExit) {
		return nil
	}
	// Not bound to viper: a variable or the config file doesn't
	// turn the server into a check.
	validate, _ := cmd.Flags().GetBool(FlagValidate)
	level := new(slog.LevelVar)
	logger := slog.New(slog.NewTextHandler(cmd.OutOrStdout(), &slog.HandlerOptions{Level: level}))
	if viper.GetBool(FlagPrintOpenAPI) || validate {
		// We don't want log output here: --validate prints one
		// line.
		logger = slog.New(logctx.DiscardHandler)
	}
	ctx := logctx.WithLogger(context.Background(), logger)
	// The schema doesn't depend on the user's settings, and a
	// webhook in them (agentapi hub join) would have this short
	// run report to the hub (make gen runs it).
	if !viper.GetBool(FlagPrintOpenAPI) {
		readUserConfig(viper.GetViper(), cmd.Flags(), logger)
	}
	// Once the config file, which can set it too, was read; what
	// reading it logged went out at info.
	logLevel, err := logctx.ParseLevel(viper.GetString(FlagLogLevel))
	if err != nil {
		return fmt.Errorf("invalid --%s: %w", FlagLogLevel, err)
	}
	level.Set(logLevel)
	if validate {
		return validateServer(cmd.OutOrStdout(), cmd.Flags().Args())
	}
	logger.Debug("Restarting in place runs this program", "program", self.path)
	err = runServer(ctx, logger, cmd.Flags(), self)
	if errors.Is(err, errRestart) {
		logger.Info("Running the program again", "program", self.path)
		if err := self.exec(); err != nil {
			return fmt.Errorf("failed to restart in place: %w", err)
		}
	}
	return err
}
