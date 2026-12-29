package hub

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	hubinsights "github.com/coder/agentapi/lib/hub/insights"
	"github.com/coder/agentapi/lib/hub/repos"
	hubtasks "github.com/coder/agentapi/lib/hub/tasks"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/insights"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

const (
	// maxWebhookBody is the largest event the hub reads.
	maxWebhookBody = 1 << 20
	// badSignatureLogEvery is how often the hub logs the events it refuses
	// for their signature: a sender with a wrong --secret, or one probing
	// the hub, would fill the log.
	badSignatureLogEvery = time.Minute
)

// bodyReadTimeout bounds reading the body of a request the hub's secret
// signs (/hooks, the provider sync, a launcher's token request), which
// anyone who reaches the hub may send: a sender that trickles one in
// doesn't hold a connection and its handler. Only those routes have one; a
// server-wide ReadTimeout would end the browsers' event streams.
var bodyReadTimeout = 10 * time.Second

// boundBodyRead gives a request bodyReadTimeout to send its body in. Once
// the body is read whole the deadline goes, so it can't cut off the
// handler's work (the server's background read would cancel the request's
// context); after a failure, or a body the handler didn't read to its end
// (too large), it stays: the server would otherwise wait for the rest.
func boundBodyRead(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Now().Add(bodyReadTimeout))
		r.Body = &deadlineBody{ReadCloser: r.Body, rc: rc}
		next.ServeHTTP(w, r)
	})
}

// deadlineBody clears the read deadline once its body reaches its end.
type deadlineBody struct {
	io.ReadCloser
	rc   *http.ResponseController
	once sync.Once
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		b.once.Do(func() { _ = b.rc.SetReadDeadline(time.Time{}) })
	}
	return n, err
}

// logLimiter lets a log line through at most once per interval.
type logLimiter struct {
	mu         sync.Mutex
	next       time.Time
	suppressed int
}

// allow reports whether to log now, and how many lines it held back since
// the last.
func (l *logLimiter) allow(now time.Time, every time.Duration) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Before(l.next) {
		l.suppressed++
		return false, 0
	}
	suppressed := l.suppressed
	l.next, l.suppressed = now.Add(every), 0
	return true, suppressed
}

// webhookEvent is an AgentAPI webhook event as the hub reads it: the data
// is left as it came.
type webhookEvent struct {
	instanceapi.WebhookEvent
	Data json.RawMessage `json:"data"`
	// machine is the machine whose key (or the shared secret) signed it.
	machine string
}

// refusedSignature logs a request refused for its signature, at most once
// a minute.
func (h *Hub) refusedSignature(r *http.Request, reason error) {
	if ok, suppressed := h.badSignatures.allow(h.clock.Now(), badSignatureLogEvery); ok {
		h.logger.Warn("Refused a request with an invalid or missing signature, one more than 10 minutes off, or not of the machine it names",
			"reason", reason, "from", r.RemoteAddr, "path", r.URL.Path,
			"instance", r.Header.Get(instanceapi.HeaderInstance), "event", r.Header.Get(instanceapi.HeaderEvent),
			"refused_since_last_logged", suppressed)
	}
}

// deliveries remembers the IDs of the events the hub took, each until its
// signature no longer holds: a copy of one is refused until then. It keeps
// them in the database, so a hub that restarts still refuses a copy of an
// event it took just before. Each goes when it expires, not to make room:
// a count-capped list would forget one whose signature still holds.
type deliveries struct {
	mu sync.Mutex
	// seen is when each ID's signature stops holding.
	seen map[string]time.Time
	// added are the IDs the database doesn't have yet; marker has them
	// written (nil keeps none).
	added  map[string]struct{}
	marker *hubdb.Marker
	now    func() time.Time
}

// storedDelivery is a delivery ID in the database.
type storedDelivery struct {
	ID      string    `json:"id"`
	Expires time.Time `json:"expires"`
}

// newDeliveries returns the delivery IDs kept in db (nil keeps none) whose
// signature still holds at now.
func newDeliveries(db *hubdb.DB, now func() time.Time) (*deliveries, error) {
	d := &deliveries{seen: map[string]time.Time{}, added: map[string]struct{}{}, now: now}
	if db == nil {
		return d, nil
	}
	err := hubdb.Each(db.SQL(), "SELECT id, expires FROM deliveries", func(scan func(...any) error) error {
		var id string
		var expires int64
		if err := scan(&id, &expires); err != nil {
			return err
		}
		if at := time.Unix(expires, 0); at.After(now()) {
			d.seen[id] = at
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("the hub's database %s: read the delivery IDs: %w", db.Path(), err)
	}
	d.marker = db.Register("the hub's delivery IDs", d, persistInterval)
	return d, nil
}

// add reports whether id is new at now, and remembers it until expires.
func (d *deliveries) add(id string, expires, now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if until, ok := d.seen[id]; ok && until.After(now) {
		return false
	}
	for other, until := range d.seen {
		if !until.After(now) {
			delete(d.seen, other)
		}
	}
	d.seen[id] = expires
	if d.marker != nil {
		d.added[id] = struct{}{}
		d.marker.Mark()
	}
	return true
}

// Persist writes the IDs taken since, and forgets those expired, in tx (a
// hubdb.Part).
func (d *deliveries) Persist(tx *sql.Tx) (func(bool), error) {
	d.mu.Lock()
	added := make([]storedDelivery, 0, len(d.added))
	for id := range d.added {
		if until, ok := d.seen[id]; ok {
			added = append(added, storedDelivery{ID: id, Expires: until})
		}
	}
	clear(d.added)
	d.mu.Unlock()
	done := func(committed bool) {
		if !committed {
			d.mu.Lock()
			for _, delivery := range added {
				d.added[delivery.ID] = struct{}{}
			}
			d.mu.Unlock()
		}
	}
	for _, delivery := range added {
		if err := putDelivery(tx, delivery); err != nil {
			return done, err
		}
	}
	_, err := tx.Exec("DELETE FROM deliveries WHERE expires <= ?", d.now().Unix())
	return done, err
}

func putDelivery(tx *sql.Tx, delivery storedDelivery) error {
	_, err := tx.Exec("INSERT INTO deliveries (id, expires) VALUES (?, ?) ON CONFLICT (id) DO UPDATE SET expires = excluded.expires",
		delivery.ID, delivery.Expires.Unix())
	return err
}

func (d *deliveries) close() error {
	return d.marker.Flush()
}

// receiveWebhook takes an AgentAPI's webhook event (POST /hooks): its
// instance.* events add, update and stop the instance. Any other event,
// which a machine that joined with an earlier version still sends, only
// says it is alive: the summary stream says what the instance does.
func (h *Hub) receiveWebhook(w http.ResponseWriter, r *http.Request) {
	event, ok := h.readEvent(w, r)
	if !ok {
		return
	}
	instance := *event.Instance
	if known, ok := h.store.get(instance.ID); ok && known.Hostname != "" && known.Hostname != event.machine {
		// An instance stays on its machine: another machine's key, or one
		// that names no machine, doesn't move or stop it.
		h.refusedSignature(r, fmt.Errorf("an event for the instance %s of the machine %s came from the machine %q", instance.ID, known.Hostname, event.machine))
		http.Error(w, fmt.Sprintf("the instance %s is on the machine %s", instance.ID, known.Hostname), http.StatusForbidden)
		return
	}
	// Verify read the timestamp; a copy is refused for as long as it
	// would pass.
	signedAt, _ := strconv.ParseInt(r.Header.Get(instanceapi.HeaderTimestamp), 10, 64)
	if !h.deliveries.add(event.ID, time.Unix(signedAt, 0).Add(instanceapi.MaxSkew), h.clock.Now()) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if event.Type == instanceapi.EventInsightsBatch {
		h.receiveInsights(w, r, event)
		return
	}
	if event.Type == instanceapi.EventTasksBatch {
		h.receiveTasks(w, r, event)
		return
	}
	if event.Type == instanceapi.EventGitRepos {
		h.receiveRepos(w, r, event)
		return
	}
	if strings.HasPrefix(event.Type, "host.") {
		// A launcher's (agentapi host): the machine, for the dispatch.
		// The machine it describes must be the one that signed it.
		var data struct {
			Hostname string `json:"hostname"`
		}
		if json.Unmarshal(event.Data, &data) == nil && data.Hostname != event.machine {
			http.Error(w, fmt.Sprintf("the launcher's event describes the machine %s, not %s it came from", data.Hostname, event.machine), http.StatusBadRequest)
			return
		}
		if h.config.Dispatch != nil {
			if err := h.config.Dispatch.HostEvent(event.Type, event.Data); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if h.config.Dispatch != nil && strings.HasPrefix(event.Type, "task.") {
		// A job's task: its state and cost.
		h.config.Dispatch.TaskEvent(r.Context(), instance.ID, instance.ServerID, h.taskInstanceURL(instance), event.Type, event.Data)
	}
	switch event.Type {
	case instanceapi.EventInstanceStarted, instanceapi.EventInstanceHeartbeat:
		url := instanceURL(instance)
		if url == "" {
			http.Error(w, "the instance names no URL or host and port", http.StatusBadRequest)
			return
		}
		// An instance on the hub's machine without
		// --allow-loopback-instances is kept, and shows the error that
		// says to set it (follow); any other URL the hub doesn't reach is
		// refused.
		if err := h.checkInstanceURL(url); err != nil && !refusedLoopback(err) {
			h.logger.Warn("Refused an instance event with a URL the hub doesn't reach", "instance", instance.ID, "url", url, "event", event.Type, "from", r.RemoteAddr, "error", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// An older AgentAPI doesn't say how often it sends a heartbeat.
		var state instanceapi.WebhookInstanceState
		_ = json.Unmarshal(event.Data, &state)
		h.upsertFromWebhook(instance, url, state.HeartbeatSeconds)
	case instanceapi.EventInstanceStopped:
		h.stopped(instance.ID, instance.ServerID)
	default:
		// The instance is alive; one the hub doesn't know yet is added
		// with its next heartbeat.
		_, _ = h.store.update(instance.ID, false, func(i *Instance) {
			if sameRun(i.ServerID, instance.ServerID) {
				i.LastSeen = h.clock.Now()
			}
		})
	}
	w.WriteHeader(http.StatusNoContent)
}

// receiveInsights takes an instance's insights.batch: its rows, each of
// the vocabulary's events from the chat or the instance, with sane
// figures, or none. It answers whether the hub takes insights; off, it
// drops them and the instance stops collecting.
func (h *Hub) receiveInsights(w http.ResponseWriter, r *http.Request, event webhookEvent) {
	rows, err := hubinsights.DecodeBatch(event.Data)
	if err != nil {
		h.logger.Warn("Refused an instance's insights", "instance", event.Instance.ID, "from", r.RemoteAddr, "error", err)
		jsonapi.WriteStatus(w, http.StatusBadRequest, "insights: "+err.Error())
		return
	}
	jsonapi.Write(w, http.StatusOK, insights.BatchAnswer{Enabled: h.insights.Ingest(rows, h.clock.Now())})
}

// receiveRepos takes the git repositories an instance has (git.repos). One
// the hub doesn't know yet sends them again.
func (h *Hub) receiveRepos(w http.ResponseWriter, r *http.Request, event webhookEvent) {
	list, err := repos.Decode(event.Data)
	if err != nil {
		h.logger.Warn("Refused an instance's git repositories", "instance", event.Instance.ID, "from", r.RemoteAddr, "error", err)
		jsonapi.WriteStatus(w, http.StatusBadRequest, "git repositories: "+err.Error())
		return
	}
	if _, ok := h.store.get(event.Instance.ID); !ok {
		jsonapi.WriteStatus(w, http.StatusNotFound, "the hub doesn't know the instance yet")
		return
	}
	h.repos.Take(event.Instance.ID, list)
	jsonapi.Write(w, http.StatusOK, struct{}{})
}

// receiveTasks takes an instance's tasks.batch, and answers whether the hub
// keeps task cards once it has written them; off, it keeps none and the
// instance stops sending them.
func (h *Hub) receiveTasks(w http.ResponseWriter, r *http.Request, event webhookEvent) {
	cards, err := hubtasks.DecodeBatch(event.Data, h.clock.Now())
	if err != nil {
		h.logger.Warn("Refused an instance's tasks", "instance", event.Instance.ID, "from", r.RemoteAddr, "error", err)
		jsonapi.WriteStatus(w, http.StatusBadRequest, "tasks: "+err.Error())
		return
	}
	enabled, err := h.tasks.Take(*event.Instance, event.machine, cards)
	if err != nil {
		// The instance sends them again.
		h.logger.Error("Failed to keep an instance's tasks", "instance", event.Instance.ID, "error", err)
		jsonapi.WriteStatus(w, http.StatusInternalServerError, err.Error())
		return
	}
	jsonapi.Write(w, http.StatusOK, instanceapi.TasksAnswer{Enabled: enabled})
}

// readEvent reads the body of a webhook delivery: whole, an AgentAPI
// event with an instance, signed with the key of the machine its instance
// claims (or the shared secret), with a delivery ID, and for an instance.*
// event the run it is of. Otherwise it answers why not,
// and reports false.
func (h *Hub) readEvent(w http.ResponseWriter, r *http.Request) (webhookEvent, bool) {
	// Within bodyReadTimeout (boundBodyRead).
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBody+1))
	if err != nil || len(body) > maxWebhookBody {
		http.Error(w, "unreadable event", http.StatusBadRequest)
		return webhookEvent{}, false
	}
	var event webhookEvent
	if err := json.Unmarshal(body, &event); err != nil || event.Instance == nil || event.Instance.ID == "" {
		// Signed, it is something else; else the signature is what's
		// wrong.
		if _, err := h.machines.VerifyAny(r.Header, body); err != nil {
			h.refusedSignature(r, err)
			http.Error(w, "invalid or missing signature", http.StatusUnauthorized)
			return webhookEvent{}, false
		}
		http.Error(w, "not an AgentAPI event", http.StatusBadRequest)
		return webhookEvent{}, false
	}
	// The machine the event says it is from, whose key alone may sign it.
	machine, err := instanceapi.ClaimedMachine(*event.Instance)
	if err != nil {
		h.refusedSignature(r, err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return webhookEvent{}, false
	}
	signer, err := h.machines.Verify(machine, r.Header, body)
	if err != nil {
		// A wrong --secret or key on the instance's side shows here.
		h.refusedSignature(r, err)
		http.Error(w, "invalid or missing signature: "+err.Error(), http.StatusUnauthorized)
		return webhookEvent{}, false
	}
	event.machine = signer.Machine
	if event.ID == "" {
		// Every AgentAPI delivery has one. Without it the hub couldn't tell
		// the event from a copy of it, which would work again for as long
		// as its signature holds.
		h.logger.Warn("Refused an event without a delivery ID", "instance", event.Instance.ID, "event", event.Type, "from", r.RemoteAddr)
		http.Error(w, "the event has no delivery ID (id): is it AgentAPI?", http.StatusBadRequest)
		return webhookEvent{}, false
	}
	isInstanceEvent := event.Type == instanceapi.EventInstanceStarted || event.Type == instanceapi.EventInstanceHeartbeat ||
		event.Type == instanceapi.EventInstanceStopped
	if isInstanceEvent && event.Instance.ServerID == "" {
		// Every AgentAPI since 1.0 names its run. An event without one
		// would pass for the run the hub follows, and move it.
		h.logger.Warn("Refused an instance event that names no server ID", "instance", event.Instance.ID, "event", event.Type, "from", r.RemoteAddr)
		http.Error(w, "the event names no server_id: is it AgentAPI 1.0 or later?", http.StatusBadRequest)
		return webhookEvent{}, false
	}
	return event, true
}

// taskInstanceURL is where the hub reads instance as the run its event
// names, from that instance's own summary: the address the dispatch checks
// against the job's machine. Empty when the hub doesn't read it there, or
// read another run there last; the event's own URL counts for nothing, as
// any machine with the secret can name one.
func (h *Hub) taskInstanceURL(instance instanceapi.WebhookInstance) string {
	i, ok := h.store.get(instance.ID)
	if !ok || i.Connection == instanceapi.ConnectionStopped || i.confirmedURL == "" || i.URL != i.confirmedURL ||
		instance.ServerID == "" || i.confirmedRun != instance.ServerID {
		return ""
	}
	return i.confirmedURL
}

// sameRun reports whether an event of the run serverID is of the run the
// hub knows, current. An unknown current run (the hub's first sighting) is
// no conflict; an event that names no run is of none.
func sameRun(current, serverID string) bool {
	return current == "" || (serverID != "" && current == serverID)
}

// upsertFromWebhook adds or updates the instance an instance.* event
// describes, and (re)starts watching it. An event that names another URL
// moves the instance there only once the hub knows its URL is dead, and
// never one added by hand (refuseMove): the hub sends the instance's token,
// and the user's messages, where it is.
func (h *Hub) upsertFromWebhook(instance instanceapi.WebhookInstance, url string, heartbeatSeconds int) {
	var restart bool
	now := h.clock.Now()
	updated, _ := h.store.update(instance.ID, true, func(i *Instance) {
		moved := i.URL != "" && i.URL != url
		if moved {
			refuse, check := h.refuseMove(i, instance, url)
			if check {
				// Stopped, as an event said: whether its URL still
				// answers decides.
				i.Connection = instanceapi.ConnectionConnecting
				i.Error = ""
				restart = true
			}
			if refuse {
				return
			}
		}
		restart = i.URL != url || i.ServerID != instance.ServerID || i.Connection == instanceapi.ConnectionStopped
		if moved {
			// A token given for the old URL is for the AgentAPI there.
			i.Token = ""
		}
		i.WebhookInstance = instance
		i.URL = url
		i.HeartbeatSeconds = heartbeatSeconds
		i.refusedRun = ""
		if i.Source == "" {
			i.Source = SourceWebhook
		}
		i.LastSeen = now
		if restart {
			h.logger.Info("Following an instance", "instance", instance.ID, "url", url, "server_id", instance.ServerID)
			i.Connection = instanceapi.ConnectionConnecting
			i.Error = ""
			i.failed = false
			i.answeredBy = ""
		}
	})
	if restart {
		h.watch(updated)
	}
}

// refuseMove reports whether an event of instance must not move i to url,
// and logs why once per run. An instance added by hand stays where it was
// added. A joined one moves only once the hub knows its URL is dead: it
// failed past the connect grace there (unreachable, or stopped after it
// missed its heartbeats), or another AgentAPI answers there. Not while the
// hub reaches it, nor while it connects (after the hub restarted, or a
// stream dropped): an event of another machine that has the secret would
// take it over, and get its token, messages and approvals. Two machines
// with the same name (the same instance ID) would also take turns at every
// heartbeat. check is set for one stopped as an event said, which is no
// sign its URL is dead: the hub tries that URL again, and the event after
// it fails there moves it.
func (h *Hub) refuseMove(i *Instance, instance instanceapi.WebhookInstance, url string) (refuse, check bool) {
	var reason string
	switch {
	case i.Source == SourceManual:
		reason = "An instance added by hand keeps its URL; refused an event that names another"
	case i.answeredBy != "" || (i.failed && (i.Connection == instanceapi.ConnectionUnreachable || i.Connection == instanceapi.ConnectionStopped)):
		return false, false
	case i.Connection == instanceapi.ConnectionStopped:
		check = true
		reason = "A stopped instance's event names another URL; the hub tries its URL first, and moves it if that doesn't answer"
	case i.Connection == instanceapi.ConnectionConnecting:
		reason = "An instance's event names another URL while the hub connects to its URL; it moves only if that doesn't answer"
	case sameRun(i.ServerID, instance.ServerID):
		reason = "An instance's event names another URL; the hub keeps following it where it reaches it"
	default:
		reason = "Two AgentAPIs report the same instance ID; keeping the one the hub follows"
	}
	if i.refusedRun != instance.ServerID || check {
		h.logger.Warn(reason, "instance", instance.ID, "url", i.URL, "refused_url", url, "refused_server_id", instance.ServerID)
		i.refusedRun = instance.ServerID
	}
	return true, check
}

// stopped marks an instance stopped and stops watching it, unless a newer
// run of it (another server ID) already started, or it was added by hand.
// The hub watches one added by hand directly and keeps trying it: a
// forged instance.stopped would otherwise stop it for good, since no
// heartbeat of its own follows it again.
func (h *Hub) stopped(id, serverID string) {
	stopped := false
	_, _ = h.store.update(id, false, func(i *Instance) {
		if !sameRun(i.ServerID, serverID) || i.Source == SourceManual {
			return
		}
		h.logger.Info("An instance stopped", "instance", id)
		i.Connection = instanceapi.ConnectionStopped
		i.Error = ""
		i.answeredBy = ""
		i.LastSeen = h.clock.Now()
		stopped = true
	})
	if stopped {
		h.unwatchStopped(id)
	}
}
