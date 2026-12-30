package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/quartz"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/cors"

	"github.com/coder/agentapi/internal/version"
	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/drift"
	"github.com/coder/agentapi/lib/gitdraft"
	"github.com/coder/agentapi/lib/httpmw"
	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/insights"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/logctx"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/pricing"
	"github.com/coder/agentapi/lib/provider"
	"github.com/coder/agentapi/lib/providerlog"
	"github.com/coder/agentapi/lib/providerproxy"
	"github.com/coder/agentapi/lib/sessions"
	"github.com/coder/agentapi/lib/shellterm"
	"github.com/coder/agentapi/lib/statedb"
	"github.com/coder/agentapi/lib/transcript"
	"github.com/coder/agentapi/lib/webhook"
)

// Server represents the HTTP server
type Server struct {
	router chi.Router
	api    huma.API
	srv    *http.Server
	// mu guards the conversation: it serializes what changes the agent or
	// acts on its state (messages and their queue, answers, handoff
	// replies, the beginning of a replacement of the agent, the update
	// modules' steps that need the agent idle, through updateHost and
	// relaunchHost). Reads that only need a snapshot don't take it, and
	// the feature modules keep their own state under their own locks.
	//
	// The lock order, the one place it is written down: locks are taken in
	// this order, never the other way round.
	//
	//  1. The conversation's settings lock (native.Conversation's
	//     settingsLock): PUT /settings applies a change in it, and prepares
	//     a switch of providers, taking mu for that step. It is never held
	//     while an agent starts, and a request that waits for it gives up
	//     with its context.
	//  2. mu, which is let go of while a replacement's agent starts
	//     (runReplacementLocked): the supervisor gates turns meanwhile.
	//  3. The conversation's mu (native.Conversation.mu), which guards the
	//     supervisor's state too; it is never held while an adapter is
	//     called, and the holds registered with the supervisor read only
	//     atomic values under it.
	//  4. The feature modules' locks: hubKeyAPI.mu, webhookAPI.updateMu (PUT
	//     /webhook; both without mu), then one of updater.mu, agentCLI.mu, queueStore.mu
	//     and instanceRegistry.mu, never two of them at once.
	//  5. The emitter's lock (convstate.EventEmitter), then the webhook
	//     dispatcher's and the state DB's.
	//
	// Any other lock (the queue's, the handoff's, the upload store's, the
	// ledger writer's) is taken last, with nothing called while it is held.
	mu       sync.Mutex
	stopOnce sync.Once
	logger   *slog.Logger
	native   *native.Conversation
	// sup is the native conversation's supervisor: the one owner of the
	// agent's replacements, and of the gate turns go through.
	sup       *native.Supervisor
	sessions  *sessions.Store // the agent's sessions; nil unless it keeps logs
	providers *modelProviders // the model providers; its parts are nil without them
	stateDB   *statedb.DB     // nil unless the conversation is kept
	// queueStore keeps the queue in stateDB.
	queueStore  queueStore
	agentType   instanceapi.AgentType
	emitter     *convstate.EventEmitter
	uploads     *uploadStore
	pruner      *uploadPruner // removes the uploads the conversation no longer refers to
	clock       quartz.Clock
	shutdownCtx context.Context
	shutdown    context.CancelFunc
	queue       messageQueue  // guarded by mu
	queueLoop   quartz.Waiter // the queue's loop, nil until it starts
	webhook     *webhook.Dispatcher
	webhookAPI  *webhookAPI
	hubKey      *hubKeyAPI
	registry    *instanceRegistry // nil without a registry directory
	updater     *updater
	agentCLI    *agentCLI
	handoff     handoffState
	terminal    *shellterm.Terminal // nil without a terminal
	drift       *driftReporter      // its collector is nil without one
	// insights counts what the chat and the instance record, for the hub.
	insights *insightsAPI
	// taskCards sends the hub the conversation's tasks, for it to keep.
	taskCards *taskCards
}

type ServerConfig struct {
	AgentType      instanceapi.AgentType
	Port           int
	ChatBasePath   string
	AllowedHosts   []string
	AllowedOrigins []string
	InitialPrompt  string
	// InitialPromptSent, if set, is called once the agent got the initial
	// prompt.
	InitialPromptSent func()
	Clock             quartz.Clock
	CWD               string // Working directory (used by Codex resolver)
	// ReportGitRepos tells the hub the git repositories around CWD.
	ReportGitRepos bool
	// Webhook sends an event whenever the agent status changes.
	Webhook webhook.Config
	// ConfigPath is the user's config file, which names the hub the
	// webhook goes to (lib/userconfig): the machine's own key is written
	// there. Empty is none.
	ConfigPath string
	// WebhookSecretPinned says Webhook.Secret came from a flag or a
	// variable rather than the config file, so a key written to the file
	// wouldn't last a restart.
	WebhookSecretPinned bool
	// Name is what clients call this AgentAPI (GET /summary, webhook
	// events); empty is the working directory's name.
	Name string
	// Native configures the agent; without a Factory none runs
	// (--print-openapi).
	Native NativeConfig
	// StateDB, if set, stores the conversation and restores it on start.
	StateDB *statedb.DB
	// HotTasks is how many of the latest tasks' rich messages and timeline
	// events the server holds with a StateDB, which keeps the others
	// (convstate.DefaultHotTasks for 0). RecentTasks is how many tasks a
	// full replay and a list read without a cursor hold
	// (convstate.DefaultRecentTasks for 0).
	HotTasks    int
	RecentTasks int
	// ResumeSession, if set and there is no StateDB, is the agent's session
	// the server resumes on start: the one it had open before a restart in
	// place. The conversation is read from the session's log, as POST
	// /sessions/{id}/resume reads it; a session whose log can't be read
	// isn't resumed, and the agent starts a new one.
	ResumeSession string
	// UploadDir is where uploads and tool result images are kept. Empty
	// means a temporary directory that is removed on stop. Either way the
	// files AgentAPI stored there (<checksum>/<name>) that the conversation
	// no longer refers to are removed once they are old (uploadGrace).
	UploadDir string
	// APIToken, if non-empty, enables token authentication on all API
	// endpoints: a Bearer header, or the session cookie POST /auth/session
	// sets for browsers. Static file routes (/chat/*, /) and /auth/session
	// are exempt so browsers can load the chat UI and sign in.
	APIToken string
	// Bind is the address the server listens on: an IP address or hostname
	// without a port. Empty listens on all interfaces.
	Bind string
	// RegistryDir, if set, is where the server writes an entry while it
	// serves, for clients that find the AgentAPIs of a machine there.
	RegistryDir string
	// RestartsInPlace says in the registry entry that the process restarts
	// in place on SIGUSR2 (see cmd/server).
	RestartsInPlace bool
	// Update is how the server updates itself through its API (POST
	// /update); the zero value doesn't.
	Update UpdateConfig
}

// NativeConfig is how the server runs the agent.
type NativeConfig struct {
	// Factory creates the agent's adapter; nil runs no agent.
	Factory native.Factory
	// Terminal offers a shell in the agent's working directory (GET
	// /terminal).
	Terminal bool
	// UpdateAgent, if set, updates the agent's CLI before a restart starts
	// a new one (Claude Code, Codex, Pi).
	UpdateAgent func(context.Context)
	// AgentCLI tells the version of the agent's CLI and updates it through
	// the API (agent_cli, POST /agent/update); the zero value does
	// neither.
	AgentCLI AgentCLIConfig
	// GitDraft runs the agent's CLI headless to draft a commit message or
	// a pull request description (POST /git/draft); nil when the agent
	// can't (Pi, Antigravity CLI).
	GitDraft gitdraft.Agent
	// Prices price the model calls of the agent's sessions; nil is the
	// built-in prices.
	Prices *pricing.Table
	// PiSessionDir is the --session-dir Pi runs with, where its session
	// logs are; empty without one.
	PiSessionDir string
	// Providers are the model providers the agent can switch to (Claude
	// Code, Codex); nil offers none.
	Providers *provider.Source
	// ProviderProxy is where the agent calls the providers, which the
	// server closes when it stops; its health is in GET /settings and the
	// summary. Nil without providers.
	ProviderProxy *providerproxy.Proxy
	// ProviderLedger records which provider each of the agent's sessions
	// runs on, from when, which attributes Claude Code's calls to their
	// provider (sessions.Config.Providers); nil records none, and every
	// Claude Code call is the agent's own.
	ProviderLedger *providerlog.Ledger
	// Accounts are the subscription accounts the agent can switch
	// between and the user can add to (Claude Code, Codex: lib/accounts);
	// nil offers none.
	Accounts Accounts
	// Drift collects what the agent's CLI sends and its session logs hold
	// that AgentAPI doesn't understand (the summary's drift, GET /drift);
	// the adapter reports to it too. Nil collects nothing.
	Drift *drift.Collector
	// HubLogin has the hub's login token for an agent without a login of
	// its own (Claude Code, Codex: lib/hublogin), which the server keeps
	// the hub's; nil for the others.
	HubLogin *hublogin.Source
	// Policy is the conversation's: whether it continues a turn a usage
	// limit stopped, and how long it waits before it tries a failed turn
	// again or starts an agent that exited again.
	native.Policy
}

// CheckConfig returns an error NewServer would return for config before it
// sets anything up: for its allowed hosts and origins, bind address and
// webhook. NewServer also opens what the state database holds.
func CheckConfig(config ServerConfig) error {
	if _, _, _, err := parseListenConfig(config); err != nil {
		return err
	}
	if err := webhook.Check(config.Webhook); err != nil {
		return fmt.Errorf("configure webhook: %w", err)
	}
	return nil
}

// parseListenConfig parses the allowed hosts and origins and the bind
// address of config.
func parseListenConfig(config ServerConfig) (hosts, origins []string, bind string, err error) {
	if hosts, err = httpmw.ParseAllowedHosts(config.AllowedHosts); err != nil {
		return nil, nil, "", fmt.Errorf("failed to parse allowed hosts: %w", err)
	}
	if origins, err = httpmw.ParseAllowedOrigins(config.AllowedOrigins); err != nil {
		return nil, nil, "", fmt.Errorf("failed to parse allowed origins: %w", err)
	}
	if bind, err = httpmw.ParseBindAddress(config.Bind); err != nil {
		return nil, nil, "", fmt.Errorf("invalid bind address: %w", err)
	}
	return hosts, origins, bind, nil
}

// NewServer creates a new server instance
func NewServer(ctx context.Context, config ServerConfig) (*Server, error) {
	logger := logctx.From(ctx)

	if config.Clock == nil {
		config.Clock = quartz.NewReal()
	}

	allowedHosts, allowedOrigins, bind, err := parseListenConfig(config)
	if err != nil {
		return nil, err
	}

	logger.Info(fmt.Sprintf("Allowed hosts: %s", strings.Join(allowedHosts, ", ")))
	logger.Info(fmt.Sprintf("Allowed origins: %s", strings.Join(allowedOrigins, ", ")))

	router, auth := newRouter(config, logger, allowedHosts, allowedOrigins)

	humaConfig := huma.DefaultConfig("AgentAPI", version.Version)
	humaConfig.Info.Description = "HTTP API for Claude Code, Codex, Pi and Antigravity CLI.\n\nhttps://github.com/coder/agentapi"
	api := humachi.New(router, humaConfig)

	dispatcher, err := webhook.New(config.Webhook, logger, config.AgentType, config.Clock)
	if err != nil {
		return nil, fmt.Errorf("configure webhook: %w", err)
	}
	serverID, err := newServerID()
	if err != nil {
		return nil, err
	}
	// The status and the webhook name this run the same.
	dispatcher.SetServerID(serverID)
	stateDB := config.StateDB
	var terminal *shellterm.Terminal
	if config.Native.Terminal {
		terminal = shellterm.New(shellterm.Config{Dir: config.CWD, Env: terminalEnv(), Logger: logger.With("component", "terminal")})
	}
	emitter := newEventEmitter(config, serverID, dispatcher, terminal != nil)
	started := config.Clock.Now()
	restored, err := restoreState(config, stateDB, emitter, logger)
	if err != nil {
		return nil, err
	}

	// The directory for uploads: a temporary one unless the conversation
	// is kept, whose messages refer to uploads by path.
	uploads, err := newUploadStore(config.UploadDir)
	if err != nil {
		return nil, err
	}
	logger.Info("Using upload directory", "uploadDir", uploads.dir)

	var history *sessions.Store
	if sessions.Supported(string(config.AgentType)) {
		history, err = sessions.New(string(config.AgentType), config.CWD, sessions.Config{
			Prices:       config.Native.Prices,
			PiSessionDir: config.Native.PiSessionDir,
			Logger:       logger,
			Providers:    config.Native.ProviderLedger,
			// The providers' prices of their models price the calls to them.
			ProviderPrices: config.Native.Providers.Prices,
			Drift:          config.Native.Drift,
		})
		if err != nil {
			return nil, err
		}
	}
	if stateDB == nil && config.ResumeSession != "" {
		restored = resumeCarriedSession(config.ResumeSession, history, emitter, uploads, logger)
	}

	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())
	ledger := newLedgerWriter(config.Native.ProviderLedger, string(config.AgentType), logger)

	s := &Server{
		router:      router,
		api:         api,
		native:      newNativeConversation(config, restored, emitter, uploads, ledger, logger),
		logger:      logger,
		agentType:   config.AgentType,
		emitter:     emitter,
		uploads:     uploads,
		clock:       config.Clock,
		shutdownCtx: shutdownCtx,
		shutdown:    shutdownCancel,
		webhook:     dispatcher,
		terminal:    terminal,
		stateDB:     stateDB,
		queueStore:  queueStore{db: stateDB},
		sessions:    history,
		drift:       &driftReporter{collector: config.Native.Drift, emitter: emitter, clock: config.Clock},
		insights:    newInsightsAPI(dispatcher, config.AgentType, config.Clock, logger),
		providers: &modelProviders{
			source: config.Native.Providers, proxy: config.Native.ProviderProxy, ledger: ledger,
			emitter: emitter, logger: logger,
		},
	}
	s.pruner = &uploadPruner{uploads: uploads, logger: logger, refs: s.scanUploadRefs}
	// Clients follow the queue through queue_update events, and the state
	// database has every change: a message that went out isn't sent again
	// after a crash.
	s.queue.onChange = func(queue []convstate.QueuedMessage, lastID int, version uint64) {
		emitter.SetQueue(queue, version)
		s.queueStore.store(queue, lastID, version)
	}
	// The summary and the registry entry name the new address.
	dispatcher.OnURLChange(s.instanceChanged)
	if stateDB != nil {
		s.restoreQueue(restored.snapshot)
		restoreWebhook(dispatcher, restored.snapshot, logger)
	}

	s.startWebhook(config)
	s.registry = newInstanceRegistry(config.RegistryDir, bind, config.RestartsInPlace, auth != nil, dispatcher, config.Clock, logger)
	(&spendReporter{store: history, emitter: emitter, logger: logger}).start(s.shutdownCtx)
	s.providers.startHealth(s.shutdownCtx)
	s.drift.start(s.shutdownCtx)
	s.insights.start(s.shutdownCtx)
	s.observeInsights(s.shutdownCtx)
	s.taskCards = s.newTaskCards(config, started, logger)
	s.taskCards.start(s.shutdownCtx)
	if config.Native.Factory != nil {
		(&gitRepoReporter{sender: dispatcher, dir: config.CWD, off: !config.ReportGitRepos, clock: config.Clock, logger: logger}).start(s.shutdownCtx)
	}
	s.sup = s.native.Supervisor()
	// The updates wait for the agent the same way, and hold its turns.
	idle := &idleWaiter{emitter: emitter, changes: s.sup.Changes, clock: config.Clock, stopping: shutdownCtx}
	// Without a state database, a restart in place carries the agent's
	// session, which the next run resumes if it can read its log.
	s.updater = newUpdater(config.Update, s, idle, logger, stateDB != nil, stateDB != nil || s.sessions != nil)
	s.updater.watchBlocked()
	s.updater.registerHolds(s.sup.AddHold)
	s.agentCLI = newAgentCLI(config.Native.AgentCLI, config.Update.Allowed, config.Native.UpdateAgent, s, idle, logger)
	s.agentCLI.registerHolds(s.sup.AddHold)
	s.updater.ended = func(err error) {
		if err != nil && !errors.Is(err, errStopping) {
			s.insights.record(insights.Event{Name: "instance.update", Result: insights.ResultError, Error: updateErrorCode(err)})
		}
	}
	s.agentCLI.ended = func(err error) {
		switch {
		case err == nil:
			s.insights.record(insights.Event{Name: "agent_cli.update", Result: insights.ResultDone})
		case !errors.Is(err, errStopping):
			s.insights.record(insights.Event{Name: "agent_cli.update", Result: insights.ResultError, Error: updateErrorCode(err)})
		}
	}

	s.webhookAPI = &webhookAPI{webhook: dispatcher, stateDB: stateDB, instanceChanged: s.instanceChanged}
	s.hubKey = &hubKeyAPI{webhook: s.webhookAPI, path: config.ConfigPath, pinned: config.WebhookSecretPinned, clock: config.Clock, logger: logger}
	s.registerRoutes(routeOptions{
		cwd:            config.CWD,
		gitDraft:       config.Native.GitDraft,
		chatBasePath:   strings.TrimSuffix(config.ChatBasePath, "/"),
		allowedOrigins: allowedOrigins,
		accounts:       config.Native.Accounts,
		auth:           auth,
	})
	// Created here rather than in Start, so Stop can shut it down whichever
	// runs first. A client gets 10 s to send a request's headers and an idle
	// keep-alive connection is closed after 2 minutes; there is no write
	// timeout, as the event streams stay open.
	s.srv = &http.Server{
		Addr:              net.JoinHostPort(bind, strconv.Itoa(config.Port)),
		Handler:           s.router,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	// Without a factory (--print-openapi) no agent runs.
	if config.Native.Factory != nil {
		// Side by side: a hub that can't be reached holds each for 5 s.
		var synced sync.WaitGroup
		synced.Go(func() {
			s.providers.syncHub(s.shutdownCtx, config.Webhook, func() { s.leaveHubProviders(config.Native.Providers) })
		})
		synced.Go(func() { s.syncHubLogin(config) })
		synced.Wait()
		s.native.Start(ctx)
		go s.agentCLI.readVersion(s.shutdownCtx)
		s.startMessageQueue()
		s.pruner.start(s.shutdownCtx)
		s.hubKey.follow(s.shutdownCtx)
	}
	return s, nil
}

// newServerID returns a random ID for this run of the server.
func newServerID() (string, error) {
	var serverBytes [16]byte
	if _, err := rand.Read(serverBytes[:]); err != nil {
		return "", fmt.Errorf("generate server ID: %w", err)
	}
	return hex.EncodeToString(serverBytes[:]), nil
}

// hotTasks is how many of the latest tasks' rich messages and timeline
// events the server holds with a state database; without one it holds
// them all.
func (config ServerConfig) hotTasks() int {
	if config.HotTasks > 0 {
		return config.HotTasks
	}
	return convstate.DefaultHotTasks
}

// newEventEmitter returns the emitter of the conversation's events, which
// tells dispatcher of status changes, keeps the conversation in the state
// database if there is one and, with withTerminal, says a terminal is
// offered.
func newEventEmitter(config ServerConfig, serverID string, dispatcher *webhook.Dispatcher, withTerminal bool) *convstate.EventEmitter {
	options := []convstate.EventEmitterOption{
		convstate.WithAgentType(config.AgentType),
		convstate.WithServerID(serverID),
		convstate.WithClock(config.Clock),
		convstate.WithStatusChangeHandler(dispatcher.StatusChanged),
		convstate.WithInstance(dispatcher.Instance),
	}
	options = append(options, convstate.WithRecentTasks(config.RecentTasks))
	if config.StateDB != nil {
		options = append(options, convstate.WithPersister(config.StateDB), convstate.WithHotTasks(config.hotTasks()))
	}
	if withTerminal {
		options = append(options, convstate.WithTerminal())
	}
	return convstate.NewEventEmitter(options...)
}

// newRouter returns the router with the middleware every request goes
// through: the host check, request logs, compression, CORS, the
// cross-origin check and, with an API token, its authentication.
func newRouter(config ServerConfig, logger *slog.Logger, allowedHosts, allowedOrigins []string) (chi.Router, *tokenAuth) {
	router := chi.NewMux()

	// Enforce allowed hosts in a custom middleware that ignores the port during matching.
	badHostHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Invalid host header. Allowed hosts: "+strings.Join(allowedHosts, ", ")+" and IP addresses", http.StatusBadRequest)
	})
	router.Use(httpmw.HostAuthorization(allowedHosts, badHostHandler))

	router.Use(requestLogMiddleware(logger))
	router.Use(httpmw.Compress())

	corsMiddleware := cors.New(cors.Options{
		AllowedOrigins:   allowedOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token", "X-Tendyard-Client"},
		ExposedHeaders:   []string{"Link"},
		AllowCredentials: true,
		MaxAge:           300, // Maximum value not ignored by any of major browsers
	})
	router.Use(corsMiddleware.Handler)

	// After CORS, so that a refused request's 403 has the CORS headers.
	router.Use(httpmw.CrossOriginProtection(allowedOrigins, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logger.Warn("Refused a request a page of another origin sent", "method", r.Method, "path", r.URL.Path, "origin", r.Header.Get("Origin"))
		http.Error(w, "A page of another origin sent this request. To let it, add its origin to --allowed-origins.", http.StatusForbidden)
	})))

	// Token auth runs after CORS: preflight requests carry no credentials
	// and are answered by the CORS middleware, and a 401 still gets the CORS
	// headers, so a chat UI on another origin can read it and ask for the
	// token.
	var auth *tokenAuth
	if config.APIToken != "" {
		logger.Info("API token authentication enabled")
		auth = newTokenAuth(config.APIToken)
		router.Use(auth.middleware)
	}
	return router, auth
}

// newNativeConversation returns the conversation of a native agent, which
// continues the restored one.
func newNativeConversation(config ServerConfig, restored restoredState, emitter *convstate.EventEmitter, uploads *uploadStore, ledger *ledgerWriter, logger *slog.Logger) *native.Conversation {
	return native.NewConversation(native.Config{
		Factory:           config.Native.Factory,
		ResumeRef:         restored.resumeRef,
		State:             restored.state,
		Policy:            config.Native.Policy,
		Providers:         config.Native.Providers,
		Accounts:          config.Native.Accounts,
		InitialMessages:   restored.messages,
		InitialPrompt:     config.InitialPrompt,
		InitialPromptSent: config.InitialPromptSent,
		Emitter:           emitter,
		Observer:          &nativeObserver{emitter: emitter},
		ProviderUsed:      ledger.record,
		Logger:            logger,
		Clock:             config.Clock,
		PrepareRichMessage: func(msg *transcript.RichMessage) {
			uploads.storeRichImages(msg, logger)
		},
	})
}

// restoreWebhook restores the webhook settings stored in snap, which were
// changed through the API, unless its flags changed since.
func restoreWebhook(dispatcher *webhook.Dispatcher, snap statedb.Snapshot, logger *slog.Logger) {
	stored := snap.Meta[statedb.MetaWebhook]
	if stored == "" {
		return
	}
	switch ok, err := dispatcher.Restore(stored); {
	case err != nil:
		logger.Warn("Ignoring the stored webhook settings", "error", err)
	case ok:
		logger.Info("Restored the webhook settings changed through the API")
	default:
		logger.Info("The webhook flags changed since its settings were changed through the API; using the flags")
	}
}

// Handler returns the server's router. The tests of lib/httpapi and of
// the hub (which runs real servers behind it) serve it with httptest.
func (s *Server) Handler() http.Handler {
	return s.router
}

func (w *responseWriter) WriteHeader(code int) {
	w.statusCode = code
	w.ResponseWriter.WriteHeader(code)
}

// ListenAddr returns the address Start listens on, e.g. ":3284" (all
// interfaces), "127.0.0.1:3284" or "[::1]:3284".
func (s *Server) ListenAddr() string {
	return s.srv.Addr
}

// Start starts the HTTP server
// Start serves HTTP until Stop. After Stop it returns http.ErrServerClosed
// at once, even when Stop came first.
func (s *Server) Start() error {
	listener, err := net.Listen("tcp", s.srv.Addr)
	if err != nil {
		return err
	}
	if s.registry != nil {
		s.registry.listening(listener.Addr())
	}
	return s.srv.Serve(listener)
}

// instanceChanged tells the summary's subscribers and the registry that
// the instance's ID or URL may have changed.
func (s *Server) instanceChanged() {
	s.emitter.SummaryChanged()
	if s.registry != nil {
		s.registry.changed()
	}
}

// Stop gracefully stops the HTTP server and the agent. It is safe to call
// multiple times.
func (s *Server) Stop(ctx context.Context) error {
	var err error
	s.stopOnce.Do(func() {
		// What the insights counted since their last batch, and the tasks
		// the hub hasn't taken, for at most a second.
		var last sync.WaitGroup
		last.Go(func() { s.insights.flushOnStop(ctx) })
		last.Go(func() { s.taskCards.flushOnStop(ctx) })
		last.Wait()
		// Tells the webhook's receiver, while it can still be sent.
		s.webhook.Stop(ctx)
		if s.registry != nil {
			s.registry.stop()
		}
		// Ends the queue loop and the event streams, which the HTTP
		// shutdown would otherwise wait for, and a restart under way.
		s.shutdown()
		// From now on no replacement of the agent begins.
		s.sup.Stop()
		// No request can change the queue once the HTTP server, the queue
		// loop and the agent have stopped, so the queue is stored after
		// them.
		if s.srv != nil {
			if err = s.srv.Shutdown(ctx); errors.Is(err, http.ErrServerClosed) {
				err = nil
			}
		}
		if s.queueLoop != nil {
			// A tick under way may still send a message.
			_ = s.queueLoop.Wait("messageQueueDispatch")
		}
		if closeErr := s.native.Close(); closeErr != nil {
			s.logger.Error("Failed to stop the agent", "error", closeErr)
		}
		if s.terminal != nil {
			_ = s.terminal.Close()
		}
		// The agent stopped: nothing calls a provider.
		s.providers.stop()
		s.persistQueue()
		s.pruner.wait()
		s.cleanupUploadDir()
	})
	return err
}

// SaveState writes what the state database hasn't written yet, the queue
// included. It keeps every change as it happens, so this only narrows what
// a crash could lose; source says who asked (SIGUSR1). Without a state
// database there is nothing to save.
func (s *Server) SaveState(source string) error {
	if s.stateDB == nil {
		return nil
	}
	s.persistQueue()
	if err := s.stateDB.Flush(); err != nil {
		return fmt.Errorf("save the state database: %w", err)
	}
	s.logger.Info("Saved the state database", "source", source)
	return nil
}
