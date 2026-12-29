package hub

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/quartz"
	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/httpmw"
	"github.com/coder/agentapi/lib/hub/activity"
	"github.com/coder/agentapi/lib/hub/fleetdrift"
	hubinsights "github.com/coder/agentapi/lib/hub/insights"
	"github.com/coder/agentapi/lib/hub/limits"
	"github.com/coder/agentapi/lib/hub/logins"
	"github.com/coder/agentapi/lib/hub/machinekeys"
	"github.com/coder/agentapi/lib/hub/providers"
	"github.com/coder/agentapi/lib/hub/repos"
	hubtasks "github.com/coder/agentapi/lib/hub/tasks"
	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/netaddr"
	"github.com/coder/agentapi/lib/provider"
)

// Config is how the hub runs.
type Config struct {
	// Token is what a browser signs in with; it is required, unless
	// NoToken.
	Token string
	// NoToken lets in everyone who reaches the hub, without signing in:
	// for a hub only a sign-in of its own reaches (a Coder workspace app,
	// a private VPN). Token must be empty.
	NoToken bool
	// Secret is the shared secret machines without a key of their own
	// sign their events and requests with (--secret), unless
	// RefuseSharedSecret; empty takes only machines' own keys.
	Secret             string
	RefuseSharedSecret bool
	// Machines are the machines' keys (lib/hub/machinekeys), which the
	// dispatch checks the launchers with too; nil opens them on the hub's
	// database with Secret and RefuseSharedSecret.
	Machines *machinekeys.Keys
	// InstanceToken is sent to the instances that don't have their own.
	InstanceToken string
	// AllowedHosts, when set, are the names browsers may reach the hub by,
	// besides IP addresses and localhost ("*" is any): another name points
	// at it only to get around the browser's same-origin rule (DNS
	// rebinding), which matters most with NoToken. Empty allows any.
	AllowedHosts []string
	// Bind and Port are where the hub listens (an empty Bind is every
	// interface), which the URLs machines join it by name (GET /api/join).
	Bind string
	Port int
	// Storage is the hub's database (OpenStorage), which the caller closes
	// after the hub. Without it, StatePath names where the hub opens one of
	// its own (DatabasePath: next to it; the JSON files of a hub before 5.17
	// there make it refuse to start); empty keeps nothing across restarts.
	Storage   *Storage
	StatePath string
	// ChatBasePath is where the hub serves the chat UI, by default /chat.
	ChatBasePath string
	Logger       *slog.Logger
	// Client reaches the instances; nil is a client that uses the proxy
	// of the environment (HTTP_PROXY, HTTPS_PROXY, for a VPN in
	// userspace), connects to no address instancePolicy refuses and
	// follows no redirect (newInstanceClient). The hub checks an instance's
	// URL (checkInstanceURL) before any request, whichever client.
	Client *http.Client
	// AllowLoopbackInstances lets the hub reach an instance at a loopback
	// address, such as one on its own machine at http://127.0.0.1:3284
	// (--allow-loopback-instances). Without it such an instance shows
	// unreachable, with the error that says to set it.
	AllowLoopbackInstances bool
	// Clock is the clock; nil is the real one.
	Clock quartz.Clock
	// ConnectGrace is how long the hub keeps trying an instance it can't
	// reach before it calls it unreachable; zero is 10 seconds.
	ConnectGrace time.Duration
	// Dispatch, when set, is the issue dispatch: the launchers' host.*
	// events and the instances' task.* events go to it, and it serves its
	// routes (POST /api/dispatch, the machines, the jobs, GitHub).
	Dispatch *dispatch.Service
	// OpenRouterURL is where the hub gets OpenRouter's models and their
	// prices (providers.OpenRouterModelsURL), for its providers' models; empty looks
	// no price up.
	OpenRouterURL string
	// PushClient reaches the browsers' push services; nil is a client that
	// uses the proxy of the environment.
	PushClient *http.Client
	// PushServiceHosts are hosts the hub pushes to besides the browsers'
	// push services (pushServiceHosts): a name, or .domain for its
	// subdomains.
	PushServiceHosts []string
}

// Hub is the server.
type Hub struct {
	config Config
	logger *slog.Logger
	// ownStorage is the database New opened, which Close closes.
	ownStorage *Storage
	// backups snapshots the database while Run runs; nil takes none.
	backups  *hubdb.Backups
	store    *store
	activity *activity.Activity
	usage    *usage.Usage
	limits   *limits.Limits
	drift    *fleetdrift.Drift
	// insights are what the pages and instances recorded (lib/hub/insights).
	insights *hubinsights.Insights
	// tasks are the cards of what the agents worked on (lib/hub/tasks).
	tasks *hubtasks.Tasks
	// repos are the git repositories the instances have (lib/hub/repos).
	repos *repos.Repos
	// live are the topics of the browsers' stream the Usage page's cards
	// follow.
	live      liveTopics
	sightings *sightings
	providers *providers.Service
	logins    *logins.Service
	machines  *machinekeys.Keys
	push      *pusher
	client    *http.Client
	// sessions is the sessions' epoch, which "Sign out everywhere" moves
	// on; signIns counts the clients' wrong tokens.
	sessions   *sessionEpoch
	signIns    *signInLimiter
	deliveries *deliveries
	// badSignatures limits the log of events refused for their signature.
	badSignatures logLimiter
	// usageReplays refuses copies of launchers' usage reports.
	usageReplays usageReplays
	clock        quartz.Clock
	// interfaces lists the machine's network interfaces, for the join URLs.
	interfaces func() ([]netaddr.Interface, error)
	// streamWriteTimeout is how long a write to a browser's stream may
	// take (streamWriteTimeout by default).
	streamWriteTimeout time.Duration

	ctx      context.Context
	watchMu  sync.Mutex
	watchers map[string]context.CancelFunc
	watchWG  sync.WaitGroup
}

// New returns the hub of config, with the instances it kept.
func New(config Config) (*Hub, error) {
	switch {
	case config.NoToken && config.Token != "":
		return nil, errors.New("the hub takes a token to sign in with (--token) or none (--no-token), not both")
	case !config.NoToken && config.Token == "":
		return nil, errors.New("the hub needs a token to sign in with (--token), or --no-token to let in everyone who reaches it")
	}
	if config.ChatBasePath == "" {
		config.ChatBasePath = "/chat"
	}
	if config.Logger == nil {
		config.Logger = slog.New(slog.DiscardHandler)
	}
	if config.Clock == nil {
		config.Clock = quartz.NewReal()
	}
	if config.ConnectGrace == 0 {
		config.ConnectGrace = defaultConnectGrace
	}
	client := config.Client
	if client == nil {
		client = newInstanceClient(instancePolicy(config.AllowLoopbackInstances))
	}
	// The database: the caller's (agentapi hub serve, whose dispatch keeps
	// its state in it too), else one of the hub's own next to StatePath.
	storage, owned := config.Storage, false
	if storage == nil && config.StatePath != "" {
		var err error
		if storage, err = OpenStorage(config.StatePath, StorageOptions{Logger: config.Logger}); err != nil {
			return nil, err
		}
		owned = true
	}
	h, err := newHub(config, storage, client)
	if err != nil {
		if owned {
			_ = storage.Close()
		}
		return nil, err
	}
	if owned {
		h.ownStorage = storage
	}
	return h, nil
}

// newHub is New's hub on storage (nil keeps nothing).
func newHub(config Config, storage *Storage, client *http.Client) (*Hub, error) {
	var db *hubdb.DB
	var backups *hubdb.Backups
	if storage != nil {
		db, backups = storage.db, storage.backups
	}
	st, err := newStore(db, config.Logger, config.Clock)
	if err != nil {
		return nil, err
	}
	usageHistory, err := usage.New(db, config.Logger, config.Clock.Now())
	if err != nil {
		return nil, err
	}
	act, err := activity.New(db, usageHistory)
	if err != nil {
		return nil, err
	}
	lim, err := limits.New(db, config.Clock.Now())
	if err != nil {
		return nil, err
	}
	drift, err := fleetdrift.New(db, config.Clock.Now())
	if err != nil {
		return nil, err
	}
	ins, err := hubinsights.New(db, config.Clock.Now())
	if err != nil {
		return nil, err
	}
	cards, err := hubtasks.New(db)
	if err != nil {
		return nil, err
	}
	gitRepos, err := repos.New(db)
	if err != nil {
		return nil, err
	}
	deliveries, err := newDeliveries(db, func() time.Time { return config.Clock.Now() })
	if err != nil {
		return nil, err
	}
	providers, err := providers.New(providers.Config{
		DB: db, OpenRouterURL: config.OpenRouterURL, Client: &http.Client{Transport: newTransport()}, Logger: config.Logger, Clock: config.Clock,
	})
	if err != nil {
		return nil, err
	}
	devices, err := newPushStore(db, pushTokenID(config.Token), config.Logger)
	if err != nil {
		return nil, err
	}
	sessions, err := newSessionEpoch(db)
	if err != nil {
		return nil, err
	}
	machines := config.Machines
	if machines == nil {
		if machines, err = machinekeys.Open(machinekeys.Config{
			DB: db, Shared: config.Secret, RefuseShared: config.RefuseSharedSecret, Now: func() time.Time { return config.Clock.Now() }, Logger: config.Logger,
		}); err != nil {
			return nil, err
		}
	}
	tokens, err := logins.New(logins.Config{DB: db, HasKey: machines.HasKey, Logger: config.Logger, Clock: config.Clock})
	if err != nil {
		return nil, err
	}
	pushClient := config.PushClient
	if pushClient == nil {
		pushClient = newPushClient()
	}
	h := &Hub{
		config: config, logger: config.Logger, backups: backups, store: st, activity: act, usage: usageHistory, limits: lim, drift: drift, insights: ins, tasks: cards, repos: gitRepos, live: newLiveTopics(), providers: providers, logins: tokens, machines: machines, client: client,
		clock: config.Clock, deliveries: deliveries, sessions: sessions, signIns: newSignInLimiter(),
		interfaces: netaddr.Interfaces, watchers: map[string]context.CancelFunc{},
		streamWriteTimeout: streamWriteTimeout,
	}
	// What the browsers' streams tell of, besides the store's changes.
	h.activity.Notify(h.live.activity.changed)
	// The Activity card and the year in review read the usage history.
	h.usage.Notify(func() { h.live.usage.changed(); h.live.activity.changed() })
	h.limits.Notify(h.live.limits.changed)
	h.drift.Notify(h.live.drift.changed)
	h.insights.Notify(h.live.insights.changed)
	h.tasks.Notify(h.live.tasks.changed)
	h.logins.Notify(h.live.logins.changed)
	// A running task's card says so once its instance's run is over
	// (instanceGone).
	st.onChange(func(c change) {
		stopped := func(i Instance) bool { return i.Connection == instanceapi.ConnectionStopped }
		if c.kind == changeRemoved || c.kind == changeInstance && c.before != nil &&
			(stopped(*c.before) != stopped(c.instance) || c.before.ServerID != c.instance.ServerID) {
			h.live.tasks.changed()
		}
	})
	st.onChange(func(c change) {
		if c.kind == changeRemoved {
			h.repos.Forget(c.instance.ID)
		}
	})
	// What the store's changes set off elsewhere.
	followUsage(h.usage, st)
	followLimits(h.limits, st)
	followDrift(h.drift, st)
	h.sightings = newSightings()
	if config.Dispatch != nil {
		st.onChange(h.sightings.see)
	}
	h.push = newPusher(devices, pushClient, config.PushServiceHosts, config.Clock, config.Logger, h.needingYou, h.groupsNow)
	return h, nil
}

// Run follows the instances' summaries until ctx ends.
func (h *Hub) Run(ctx context.Context) {
	h.watchMu.Lock()
	h.ctx = ctx
	h.watchMu.Unlock()
	var refused []string
	for _, instance := range h.store.list() {
		if refusedLoopback(h.checkInstanceURL(instance.URL)) {
			refused = append(refused, instance.ID+" ("+instance.URL+")")
		}
		if instance.Connection != instanceapi.ConnectionStopped {
			h.watch(instance)
		}
	}
	if len(refused) > 0 {
		// The hub doesn't reach them without the flag, and says so once
		// here and on each one's row.
		h.logger.Error("The hub doesn't reach instances on its own machine (loopback) without "+loopbackInstancesFlag+
			" (AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES=1); they show unreachable until it is set", "instances", strings.Join(refused, ", "))
	}
	h.watchWG.Go(func() { h.maintain(ctx) })
	h.watchWG.Go(func() { h.providers.Run(ctx) })
	h.watchWG.Go(func() { h.usage.Run(ctx, h.fetchSpendHistory, h.clock) })
	h.watchWG.Go(func() { h.notifyPush(ctx) })
	h.live.run(ctx, &h.watchWG, h.clock)
	if h.backups != nil {
		h.watchWG.Go(func() { h.backups.Run(ctx) })
	}
	if d := h.config.Dispatch; d != nil {
		h.watchWG.Go(func() { h.sightings.run(ctx, d.Saw) })
		h.watchWG.Go(func() { h.notifyIssues(ctx, d) })
		h.watchWG.Go(func() { h.activity.Counts.CountIssues(ctx, d, h.clock) })
	}
	<-ctx.Done()
	h.watchWG.Wait()
	h.push.stop()
}

// maintenanceInterval is how often the hub looks at what changes with
// time alone: the work times whose windows moved, and the machines that
// went offline without a word.
const maintenanceInterval = 15 * time.Second

// maintain does the hub's upkeep every maintenanceInterval until ctx ends:
// once for the hub, whether or not a browser watches; the browsers get what
// changed as events.
func (h *Hub) maintain(ctx context.Context) {
	ticker := h.clock.NewTicker(maintenanceInterval, "hub", "maintenance")
	defer ticker.Stop()
	hour := h.clock.Now().Truncate(time.Hour)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := h.clock.Now()
			h.store.refreshWork()
			h.usage.Maintain(now)
			h.drift.Maintain(now)
			h.insights.Maintain(now)
			if next := now.Truncate(time.Hour); !next.Equal(hour) {
				// A new hour, maybe a new day where the browser is.
				hour = next
				h.live.timeChanged()
			}
			if d := h.config.Dispatch; d != nil {
				d.CheckOnline()
			}
		}
	}
}

// Close writes the changes the database doesn't have yet (it writes a
// change within a second, and on Close), and closes the database if New
// opened it. Call it once the hub stops, after Run returned.
func (h *Hub) Close() error {
	// The store first: the spans of work it ends go to the usage history.
	err := errors.Join(h.store.close(), h.activity.Close(), h.usage.Close(), h.limits.Close(), h.drift.Close(), h.insights.Close(), h.repos.Close(), h.deliveries.close(), h.push.devices.close())
	if h.ownStorage != nil {
		err = errors.Join(err, h.ownStorage.Close())
	}
	return err
}

// instanceGone reports whether the run serverID of the instance id is over:
// it stopped, the hub forgot it, or another run took its ID.
func (h *Hub) instanceGone(id, serverID string) bool {
	instance, ok := h.store.get(id)
	return !ok || instance.Connection == instanceapi.ConnectionStopped ||
		(serverID != "" && instance.ServerID != "" && instance.ServerID != serverID)
}

// taskInstances is what the task cards need to know of the instances.
func (h *Hub) taskInstances() hubtasks.Instances {
	return hubtasks.Instances{
		Find: func(id string) (instanceapi.WebhookInstance, string, bool) {
			i, ok := h.store.get(id)
			if !ok || i.Source != SourceWebhook {
				return instanceapi.WebhookInstance{}, "", false
			}
			return instanceapi.WebhookInstance{ID: i.ID, Name: i.Name, Hostname: i.Hostname, CWD: i.CWD, AgentType: i.AgentType}, i.Hostname, true
		},
		Gone: h.instanceGone,
		Idle: func(id string) bool {
			i, ok := h.store.get(id)
			if !ok || i.Connection == instanceapi.ConnectionStopped {
				return true
			}
			return i.Connection == instanceapi.ConnectionConnected && i.Summary != nil &&
				i.Summary.QueuedMessages == 0 && i.Summary.Status == instanceapi.AgentStatusStable
		},
	}
}

// machineOf is the machine of the instance id; false for one the hub
// doesn't know.
func (h *Hub) machineOf(id string) (string, bool) {
	instance, ok := h.store.get(id)
	return instance.Hostname, ok
}

// tokenFor is the API token the hub sends to instance.
func (h *Hub) tokenFor(instance Instance) string {
	if instance.Token != "" {
		return instance.Token
	}
	if h.config.Dispatch != nil {
		// A job's AgentAPI takes its launcher's token.
		if token := h.config.Dispatch.InstanceToken(instance.ID, instance.URL); token != "" {
			return token
		}
	}
	return h.config.InstanceToken
}

// Handler serves the hub: the webhook receiver, sign-in, the API, the
// instances through the proxy, and the chat UI.
func (h *Hub) Handler() http.Handler {
	r := chi.NewRouter()
	// The instances' responses through the proxy come compressed already.
	r.Use(httpmw.Compress())
	// Signed with the hub's secret rather than behind a session, so each
	// reads its body within bodyReadTimeout.
	r.Group(func(r chi.Router) {
		r.Use(boundBodyRead)
		// Instances sign their webhook events, whatever name or origin they
		// come by.
		r.Post("/hooks", h.receiveWebhook)
		// Signed with the hub's secret too: an AgentAPI gets the providers.
		r.Post(provider.SyncPath, h.syncProviders)
		// And its machine's login tokens, signed with its own key.
		r.Post(hublogin.SyncPath, h.syncLogins)
		// An agent looks tasks up, signed with its machine's own key.
		r.Post(instanceapi.AgentQueryPath, h.queryAgents)
		// A machine gets its own key: for a join code, or signed with
		// the key it has.
		r.Post(instanceapi.EnrollPath, h.enrollMachine)
		r.Post(instanceapi.RotatePath, h.rotateMachine)
		// A launcher reports its machine's usage, signed with its key.
		r.Post(hostapi.UsageReportPath, h.reportUsage)
		if h.config.Dispatch != nil {
			// Signed with the hub's secret, as the events are.
			h.config.Dispatch.MountLauncher(r)
		}
	})
	r.Group(func(r chi.Router) {
		r.Use(h.checkHost)
		r.Use(httpmw.CrossOriginProtection(nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.logger.Warn("Refused a request a page of another origin sent", "method", r.Method, "path", r.URL.Path, "origin", r.Header.Get("Origin"))
			jsonapi.WriteStatus(w, http.StatusForbidden, "a page of another origin sent this request")
		})))
		h.routes(r)
	})
	return r
}

// routes are the hub's routes for browsers.
func (h *Hub) routes(r chi.Router) {
	r.Get("/api/session", h.getSession)
	r.Post("/api/session", h.createSession)
	r.Delete("/api/session", h.deleteSession)
	if h.config.Dispatch != nil {
		// A signed-in browser, or the dispatch token alone; wrong bearer
		// tokens count toward the client's limit (authorizeDispatch).
		h.config.Dispatch.MountDispatch(r, h.authorizeDispatch)
	}
	r.Group(func(r chi.Router) {
		r.Use(h.requireSession)
		if h.config.Dispatch != nil {
			h.config.Dispatch.MountSession(r)
		}
		r.Post("/api/session/revoke-all", h.revokeSessions)
		r.Get("/api/instances", h.listInstances)
		r.Post("/api/instances", h.addInstance)
		r.Patch("/api/instances/{id}", h.updateInstance)
		r.Delete("/api/instances/{id}", h.removeInstance)
		r.Post("/api/instances/forget", h.forgetStopped)
		r.Put("/api/pins", h.setPins)
		r.Get("/api/favorites", h.getFavorites)
		r.Put("/api/favorites", h.setFavorites)
		h.providers.Mount(r)
		h.logins.Mount(r)
		r.Get("/api/events", h.streamEvents)
		r.Get("/api/join", h.getJoin)
		r.Get("/api/machines", h.listMachines)
		r.Post("/api/machines/join-codes", h.newJoinCode)
		r.Post("/api/machines/{name}/revoke", h.revokeMachine)
		h.activity.Mount(r, h.store.workingNow)
		h.usage.Mount(r, h.store.workingNow)
		h.limits.Mount(r, func() time.Time { return h.clock.Now() })
		h.insights.Mount(r, func() time.Time { return h.clock.Now() })
		h.tasks.Mount(r, func() time.Time { return h.clock.Now() }, h.taskInstances())
		h.repos.Mount(r, h.machineOf)
		r.Get("/api/push", h.getPush)
		r.Put("/api/push/subscription", h.putPushSubscription)
		r.Delete("/api/push/subscription", h.deletePushSubscription)
		r.Post("/api/push/test", h.testPush)
		r.Get("/api/push/devices", h.listPushDevices)
		r.Patch("/api/push/devices/{id}", h.patchPushDevice)
		r.Delete("/api/push/devices/{id}", h.deletePushDevice)
		r.Handle("/i/{id}", http.HandlerFunc(h.proxy))
		r.Handle("/i/{id}/*", http.HandlerFunc(h.proxy))
	})
	chat := http.StripPrefix(h.config.ChatBasePath, httpmw.FileServerWithIndexFallback(h.config.ChatBasePath, nil))
	r.Handle(h.config.ChatBasePath, chat)
	r.Handle(h.config.ChatBasePath+"/*", chat)
	r.Get("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, h.config.ChatBasePath+"/hub/", http.StatusTemporaryRedirect)
	})
}

// checkHost refuses a request for a name the hub doesn't answer to, when
// AllowedHosts are set. IP addresses and localhost always pass: a page
// can't take over an address the way it takes over a name it controls.
func (h *Hub) checkHost(next http.Handler) http.Handler {
	if len(h.config.AllowedHosts) == 0 || slices.Contains(h.config.AllowedHosts, "*") {
		return next
	}
	allowed := make(map[string]bool, len(h.config.AllowedHosts))
	for _, host := range h.config.AllowedHosts {
		allowed[strings.ToLower(host)] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if name, _, err := net.SplitHostPort(host); err == nil {
			host = name
		}
		host = strings.ToLower(strings.Trim(host, "[]"))
		if net.ParseIP(host) != nil || host == "localhost" || allowed[host] {
			next.ServeHTTP(w, r)
			return
		}
		h.logger.Warn("Refused a request for a name not in --allowed-hosts", "host", r.Host, "path", r.URL.Path)
		jsonapi.WriteStatus(w, http.StatusMisdirectedRequest, "the hub doesn't answer to "+host+"; add it to --allowed-hosts")
	})
}
