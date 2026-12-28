package hub

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/quartz"
	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/util"
)

// Source says how the hub learned of an instance.
type Source string

const (
	// SourceWebhook: the instance's webhook events (agentapi hub join).
	SourceWebhook Source = "webhook"
	// SourceManual: someone added it in the hub.
	SourceManual Source = "manual"
)

var sourceValues = []Source{SourceWebhook, SourceManual}

func (s Source) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "Source", sourceValues)
}

// Instance is an AgentAPI the hub watches, as GET /api/instances has it.
type Instance struct {
	Record
	Connection instanceapi.Connection   `json:"connection"`
	Error      string                   `json:"error,omitempty"`
	Summary    *instanceapi.SummaryBody `json:"summary,omitempty"`
	// State is what the hub's page shows of it, from the three above and
	// Muted.
	State instanceapi.State `json:"state"`
	// Work is how long the hub saw it working, as of when the hub sends it
	// (sent); nil inside the store.
	Work *WorkTime `json:"work,omitempty"`

	// answeredBy is the ID of another AgentAPI that answers at URL, while
	// it does: the proxy doesn't send it this instance's requests.
	answeredBy string
	// failed is whether the hub's watch failed at URL past the connect
	// grace since it last reached it there: the URL is dead, and an event
	// may move the instance (refuseMove).
	failed bool
	// confirmedURL is the URL at which the hub last read the instance's
	// summary, kept in the database: after a restart the hub follows it there
	// first, not at a URL an event moved it to that never answered.
	confirmedURL string
	// confirmedRun is the server ID of the summary the hub last read at
	// confirmedURL, since the hub started: whose task events the dispatch
	// takes (taskInstanceURL).
	confirmedRun string
	// refusedRun is the server ID of the last run whose URL change the hub
	// refused, to log it once.
	refusedRun string
	// activity is the last activity key (trackActivity) the hub knew of it, kept in the database:
	// ChangedAt moves when that changes. Empty before the hub knew one.
	activity string
	// work is when the hub saw it working, kept in the database.
	work workLog
	// workSent is the work time the hub last told the subscribers of, to
	// tell them again once its windows moved (refreshWork).
	workSent workMinutes
	// heard, set by a change that loses its summary stream, is when the
	// stream last said anything: a span of work ends there.
	heard time.Time
	// readAt, set by a change that read its summary, is the URL it read it
	// at: the dispatch's sighting (change.readAt).
	readAt string
	// activityOf is what activity stands for, to hash it again only once
	// that changes (trackActivity).
	activityOf activityFields
	// spansSaved is the end, in Unix seconds, of the latest span of work
	// the database has: the store adds those after it.
	spansSaved int64
	// spendHour is the hour the store last told the subscribers of its
	// spend in (changeSpend).
	spendHour time.Time
}

// Record is what the hub keeps of an instance in its file: not its
// summary or connection, which the hub finds out again.
type Record struct {
	// WebhookInstance is who it is, as its events and summary say. Its ID
	// (--instance-id) is what the hub's routes use; URL is where the hub
	// reaches it.
	instanceapi.WebhookInstance
	Source Source `json:"source"`
	// LastSeen is when the hub last heard from the instance's current run:
	// its events and its summaries.
	LastSeen time.Time `json:"last_seen"`
	// ChangedAt is when the hub last saw the instance change what its row
	// shows it does (trackActivity), or first saw it. Zero for one a hub
	// kept before it recorded this, until its next change.
	ChangedAt time.Time `json:"changed_at,omitzero"`
	// HeartbeatSeconds is how often the current run sends
	// instance.heartbeat, as its instance.* events say; 0 when unknown or
	// off.
	HeartbeatSeconds int `json:"heartbeat_seconds,omitempty"`
	// Group is the group someone put the instance in on the hub's page;
	// empty is none. The instance's own events never change it.
	Group string `json:"group,omitempty"`
	// Muted is what the instance waited for when someone muted it on the
	// hub's page (instanceapi.AttentionKey); empty is not muted. It ends
	// once that changes, so the next thing the instance needs counts again.
	Muted string `json:"muted,omitempty"`
	// Pin is the place of the instance's machine among those pinned to the
	// top of the hub's page, from 1; 0 is not pinned. Every instance of a
	// machine has the same (pinMachine). The store numbers the pinned
	// machines 1, 2, … without gaps.
	Pin int `json:"pin,omitempty"`
	// Token, for a manual instance that has its own, is sent to it; it
	// never leaves the hub.
	Token string `json:"token,omitempty" hidden:"true"`
}

// public is the instance as the browser sees it: without its token.
func (i Instance) public() Instance {
	i.Token = ""
	return i
}

// sent is the instance as the hub sends it to the browser at now: public,
// with its work time.
func (i Instance) sent(now time.Time) Instance {
	i = i.public()
	work := i.work.at(now)
	i.Work = &work
	return i
}

// working says the hub sees the instance working: its state, while the
// hub follows its summary stream. One that is connecting again shows its
// last summary, which the hub doesn't see go on.
func (i Instance) working() bool {
	return i.State == instanceapi.StateWorking && i.Connection == instanceapi.ConnectionConnected
}

// seen is the instance as browsers see it, to tell a change they would see
// from one they wouldn't (a heartbeat): when it was last heard of shows
// only while it is offline.
func (i Instance) seen() []byte {
	i = i.public()
	if i.State != instanceapi.StateUnreachable && i.State != instanceapi.StateStopped {
		i.LastSeen = time.Time{}
	}
	data, _ := json.Marshal(i)
	return data
}

// state is what the hub's page shows of the instance.
func (i Instance) state() instanceapi.State {
	return instanceapi.StateOf(i.Connection, i.Summary, i.Muted)
}

// trackActivity returns the key of what the instance's row shows it does,
// which ChangedAt follows: whether the hub reaches it, its state, its
// latest task starting or ending, what it waits for, its title, queue, the
// updates of it and of its agent's CLI, and its version. Not what someone
// did on the hub's page (a group, a mute, reading a finished task), what
// moves on its own (spend, usage, the agent's latest message), a stream
// that drops and comes back, or when it was last heard of. Empty while the
// hub doesn't know what it does: it hasn't read a summary of it since the
// hub started. A hash, so the database keeps no titles or commands; hashed
// only when what it stands for changed since the store last looked: most
// summaries change only what it leaves out.
func (i *Instance) trackActivity() string {
	fields, known := i.activityFields()
	switch {
	case !known:
		return ""
	case fields == i.activityOf && i.activity != "":
		return i.activity
	}
	i.activityOf = fields
	return fields.key()
}

// activityFields is what trackActivity stands for: the connection while the
// hub doesn't reach the instance, else what its summary says. known is
// false while the hub doesn't know what it does.
type activityFields struct {
	connection      instanceapi.Connection
	status          instanceapi.AgentStatus
	lifecycle       instanceapi.LifecycleState
	attention       instanceapi.Attention
	title           string
	pendingRequests int
	request         string
	queuedMessages  int
	task            int
	taskStatus      instanceapi.TaskStatus
	login           string
	limitStop       time.Time
	retryWait       time.Time
	update          instanceapi.UpdateState
	updateError     string
	version         string
	agentUpdate     instanceapi.AgentUpdateState
	agentUpdateErr  string
}

func (i Instance) activityFields() (activityFields, bool) {
	switch {
	case i.Connection == instanceapi.ConnectionStopped || i.Connection == instanceapi.ConnectionUnreachable:
		return activityFields{connection: i.Connection}, true
	case i.Summary == nil:
		return activityFields{}, false
	}
	s := i.Summary
	f := activityFields{
		status: s.Status, lifecycle: s.Lifecycle, attention: s.Attention, title: s.Title,
		pendingRequests: s.PendingRequests, queuedMessages: s.QueuedMessages, version: s.Instance.Version,
	}
	if s.Request != nil {
		f.request = s.Request.ID
	}
	if s.Task != nil {
		f.task, f.taskStatus = s.Task.ID, s.Task.Status
	}
	if s.LoginRequired != nil {
		f.login = s.LoginRequired.Message
	}
	if s.LimitStop != nil {
		f.limitStop = s.LimitStop.StoppedAt
	}
	if s.RetryWait != nil {
		f.retryWait = s.RetryWait.StoppedAt
	}
	if s.Update != nil {
		f.update, f.updateError = s.Update.State, s.Update.Error
	}
	if s.AgentCLI != nil && s.AgentCLI.Update != nil {
		f.agentUpdate, f.agentUpdateErr = s.AgentCLI.Update.State, s.AgentCLI.Update.Error
	}
	return f, true
}

// key is the activity key of f (trackActivity): the connection of an instance the hub
// doesn't reach, else a hash, the same as the hub kept since 3.x.
func (f activityFields) key() string {
	if f.connection != "" {
		return string(f.connection)
	}
	activity := struct {
		Status          instanceapi.AgentStatus      `json:"status"`
		Lifecycle       instanceapi.LifecycleState   `json:"lifecycle"`
		Attention       instanceapi.Attention        `json:"attention"`
		Title           string                       `json:"title"`
		PendingRequests int                          `json:"pending_requests"`
		Request         string                       `json:"request,omitempty"`
		QueuedMessages  int                          `json:"queued_messages"`
		Task            int                          `json:"task,omitempty"`
		TaskStatus      instanceapi.TaskStatus       `json:"task_status,omitempty"`
		Login           string                       `json:"login,omitempty"`
		LimitStop       time.Time                    `json:"limit_stop,omitzero"`
		RetryWait       time.Time                    `json:"retry_wait,omitzero"`
		Update          instanceapi.UpdateState      `json:"update,omitempty"`
		UpdateError     string                       `json:"update_error,omitempty"`
		Version         string                       `json:"version,omitempty"`
		AgentUpdate     instanceapi.AgentUpdateState `json:"agent_update,omitempty"`
		AgentUpdateErr  string                       `json:"agent_update_error,omitempty"`
	}{
		Status: f.status, Lifecycle: f.lifecycle, Attention: f.attention, Title: f.title,
		PendingRequests: f.pendingRequests, Request: f.request, QueuedMessages: f.queuedMessages,
		Task: f.task, TaskStatus: f.taskStatus, Login: f.login, LimitStop: f.limitStop, RetryWait: f.retryWait,
		Update: f.update, UpdateError: f.updateError, Version: f.version, AgentUpdate: f.agentUpdate, AgentUpdateErr: f.agentUpdateErr,
	}
	data, _ := json.Marshal(activity)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// instanceURL is where the hub reaches the instance an event names: its
// public URL, else its host and port.
func instanceURL(instance instanceapi.WebhookInstance) string {
	if instance.URL != "" {
		return strings.TrimRight(instance.URL, "/")
	}
	if instance.Hostname != "" && instance.Port != 0 {
		return fmt.Sprintf("http://%s:%d", instance.Hostname, instance.Port)
	}
	return ""
}

// store holds the instances, keeps them in a file and tells subscribers
// of changes.
type store struct {
	// marker has the database write the instances that changed (dirty)
	// and the settings (settingsDirty) soon after; nil keeps none.
	marker *hubdb.Marker
	clock  quartz.Clock

	mu            sync.Mutex
	instances     map[string]*Instance
	settings      hubSettings
	dirty         map[string]struct{}
	settingsDirty bool
	// seq numbers the changes; queue holds those recorded and not handed
	// to the subscribers yet, which a goroutine does while delivering
	// (unlockAndDeliver).
	seq         uint64
	queue       []change
	delivering  bool
	subscribers []func(change)

	// chMu guards subs, the channel subscribers, each with the seq of the
	// last change the instances it got at first had.
	chMu sync.Mutex
	subs map[chan storeEvent]uint64
}

// hubSettings are what the hub's page sets for the whole hub, which the
// store keeps beside the instances.
type hubSettings struct {
	// Favorites are the prompts kept on the hub, in their order; never
	// nil.
	Favorites []Favorite `json:"favorites"`
}

// clone is a copy of the settings that shares nothing with them.
func (s hubSettings) clone() hubSettings {
	favorites := slices.Clone(s.Favorites)
	if favorites == nil {
		favorites = []Favorite{}
	}
	return hubSettings{Favorites: favorites}
}

func (s hubSettings) equal(other hubSettings) bool {
	return slices.Equal(s.Favorites, other.Favorites)
}

// storedInstance is an instance in the database: its record, and the columns beside it.
type storedInstance struct {
	Record
	Stopped bool `json:"stopped,omitempty"`
	// Activity is its activity key (trackActivity): after a restart, a summary that says
	// what the last one did isn't a change.
	Activity string `json:"activity,omitempty"`
	// ConfirmedURL is its confirmedURL.
	ConfirmedURL string `json:"confirmed_url,omitempty"`
	// Work is when the hub saw it working; the store tells a change of it
	// apart (workLog.track), so kept leaves it out.
	Work *storedWork `json:"work,omitempty"`
}

func (i Instance) stored() storedInstance {
	return storedInstance{Record: i.Record, Stopped: i.Connection == instanceapi.ConnectionStopped, Activity: i.activity, ConfirmedURL: i.confirmedURL, Work: i.work.stored()}
}

// kept is what the database keeps of the instance, but when it was last seen
// and its work, to compare.
func (i Instance) kept() storedInstance {
	stored := storedInstance{Record: i.Record, Stopped: i.Connection == instanceapi.ConnectionStopped, Activity: i.activity, ConfirmedURL: i.confirmedURL}
	stored.LastSeen = time.Time{}
	return stored
}

// newStore returns the store that keeps the instances in db (nil keeps
// none), with those it kept, on clock.
func newStore(db *hubdb.DB, logger *slog.Logger, clock quartz.Clock) (*store, error) {
	s := &store{
		clock: clock, instances: map[string]*Instance{}, settings: hubSettings{}.clone(),
		subs: map[chan storeEvent]uint64{}, dirty: map[string]struct{}{},
	}
	if db == nil {
		return s, nil
	}
	file, err := readStateDB(db)
	if err != nil {
		return nil, fmt.Errorf("the hub's database %s: %w", db.Path(), err)
	}
	// Favorites edited by hand may be some the API refuses: the hub starts
	// without them.
	var settings hubSettings
	if file.Settings != nil {
		settings = *file.Settings
	}
	if favorites, err := normalizeFavorites(settings.Favorites); err == nil {
		s.settings.Favorites = favorites
	} else if len(settings.Favorites) > 0 {
		logger.Warn("The hub's favorites in its database aren't valid; starting without them", "database", db.Path(), "error", err)
	}
	now := clock.Now()
	for _, si := range file.Instances {
		connection := instanceapi.ConnectionConnecting
		if si.Stopped {
			connection = instanceapi.ConnectionStopped
		}
		i := &Instance{Record: si.Record, Connection: connection, activity: si.Activity, confirmedURL: si.ConfirmedURL, work: si.Work.log(si.LastSeen, now)}
		for _, span := range si.Work.Spans {
			i.spansSaved = max(i.spansSaved, span[1])
		}
		if si.Work != nil && si.Work.Since > 0 {
			// The span a hub that was killed didn't end ended where it
			// last kept the instance: written as a span now.
			s.dirty[si.ID] = struct{}{}
		}
		i.Pin = max(i.Pin, 0)
		if i.confirmedURL != "" && i.Source != SourceManual {
			// Moved by an event to a URL that never answered: the hub
			// tries where it last reached it first.
			i.URL = i.confirmedURL
		}
		i.State = i.state()
		s.instances[si.ID] = i
	}
	// Rows edited by hand may have gaps or twins.
	for _, i := range s.numberPinsLocked() {
		s.dirty[i.ID] = struct{}{}
	}
	s.marker = db.Register("the hub's instances", s, persistInterval)
	if len(s.dirty) > 0 {
		s.marker.Mark()
	}
	return s, nil
}

// touchLocked says the database is behind on the instance id, which it
// writes with the next change: when the hub last heard of an instance
// isn't worth a write of its own. Caller holds s.mu.
func (s *store) touchLocked(id string) {
	if s.marker != nil {
		s.dirty[id] = struct{}{}
	}
}

// changedLocked says the database is behind on the instances ids; it
// writes them soon after. Caller holds s.mu.
func (s *store) changedLocked(ids ...string) {
	if s.marker == nil {
		return
	}
	for _, id := range ids {
		s.dirty[id] = struct{}{}
	}
	s.marker.Mark()
}

// idsOf are the IDs of instances.
func idsOf(instances []*Instance) []string {
	ids := make([]string, len(instances))
	for n, i := range instances {
		ids[n] = i.ID
	}
	return ids
}

// close ends the spans of work going on, writes what the database is behind
// on, and stops writing it. The hub saw the instances work until it
// stopped; after it starts again, they count from their next summary.
func (s *store) close() error {
	s.mu.Lock()
	now := s.clock.Now()
	for _, i := range s.sortedLocked() {
		if since := i.work.since; !since.IsZero() {
			i.work.end(now, now)
			s.emitLocked(storeChange(changeWork, now, i, func(c *change) { c.start, c.end = since, now }))
			s.changedLocked(i.ID)
		}
	}
	s.unlockAndDeliver()
	return s.marker.Flush()
}

// workLogs calls add with each span of work the instances' logs have, for
// the usage history to take what it didn't count (usage.AddWork): all of it
// the first time, the spans a hub that was killed didn't add.
func (s *store) workLogs(add func(i *Instance, start, end time.Time)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, i := range s.sortedLocked() {
		for _, span := range i.work.spans {
			add(i, span.start, span.end)
		}
	}
}

func (s *store) sortedLocked() []*Instance {
	list := make([]*Instance, 0, len(s.instances))
	for _, i := range s.instances {
		list = append(list, i)
	}
	slices.SortFunc(list, func(a, b *Instance) int { return strings.Compare(a.ID, b.ID) })
	return list
}

// list returns copies of the instances, by ID.
func (s *store) list() []Instance {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listLocked()
}

// listLocked is list. Caller holds s.mu.
func (s *store) listLocked() []Instance {
	list := make([]Instance, 0, len(s.instances))
	for _, i := range s.sortedLocked() {
		list = append(list, *i)
	}
	return list
}

func (s *store) get(id string) (Instance, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.instances[id]
	if !ok {
		return Instance{}, false
	}
	return *i, true
}

// pinLast, as a change sets an instance's Pin, pins its machine below the
// pinned ones: the store numbers it after them.
const pinLast = math.MaxInt

// update changes the instance id with change, or adds it when create is
// set, and reports whether it did. The file is written (soon after) when
// what it keeps changed; when the instance was last seen isn't worth a
// write of its own and goes with the next one. ChangedAt moves when the
// change is one its row shows of what it does (trackActivity), and for a new
// instance. A change of its Pin is its machine's, and one that comes to a
// pinned machine is pinned with it. A span of
// work starts or ends when the instance starts or stops working
// (workLog.track); its ChangedAt doesn't move for that.
func (s *store) update(id string, create bool, apply func(*Instance)) (Instance, bool) {
	s.mu.Lock()
	defer s.unlockAndDeliver()
	i, ok := s.instances[id]
	if !ok {
		if !create {
			return Instance{}, false
		}
		i = &Instance{Connection: instanceapi.ConnectionConnecting}
		i.ID = id
		s.instances[id] = i
	}
	// What the browsers saw of it, compared once the store unlocks
	// (change.visible): a copy shares only what a change replaces rather
	// than changes (the summary) or doesn't see (the spans past its end).
	var previous *Instance
	if ok {
		copied := *i
		previous = &copied
	}
	before, pin, machine, summary := i.kept(), i.Pin, pinMachine(i), i.Summary
	since := i.work.since
	apply(i)
	var renumbered []*Instance
	switch {
	case i.Pin == 0 && pin != 0:
		machine := pinMachine(i)
		renumbered = s.setPinsLocked(slices.DeleteFunc(s.pinnedLocked(), func(other string) bool { return other == machine }))
	case i.Pin != pin || !ok || pinMachine(i) != machine:
		renumbered = s.numberPinsLocked()
	}
	i.State = i.state()
	activity := i.trackActivity()
	// One kept by a hub that didn't record changes has nothing to differ
	// from until the hub knows what it does.
	known := i.activity != "" || !i.ChangedAt.IsZero()
	now := s.clock.Now()
	if !ok || (activity != "" && activity != i.activity && known) {
		i.ChangedAt = now
	}
	if activity != "" {
		i.activity = activity
	}
	worked := i.work.track(i.working(), now, i.heard)
	i.heard = time.Time{}
	readAt := i.readAt
	i.readAt = ""
	if worked && !since.IsZero() && i.work.since.IsZero() && len(i.work.spans) > 0 {
		// The span that ended: the last, unless it was empty.
		span := i.work.spans[len(i.work.spans)-1]
		s.emitLocked(storeChange(changeWork, now, i, func(c *change) { c.start, c.end = span.start, span.end }))
	}
	// A scope without hours too: the usage history backfills it.
	// Once an hour too, unchanged: the usage history notes the hours each
	// scope's summaries reached it in, to find those they didn't.
	if spend := scopedSpend(i.Summary); spend != nil && (summary == nil || summary.Spend == nil || !summary.Spend.Equal(*spend) || now.Truncate(time.Hour) != i.spendHour) {
		i.spendHour = now.Truncate(time.Hour)
		s.emitLocked(storeChange(changeSpend, now, i, func(c *change) { c.spend = spend }))
	}
	s.touchLocked(id)
	if !ok || worked || i.kept() != before {
		s.changedLocked(idsOf(renumbered)...)
	}
	changed := *i
	s.emitLocked(change{kind: changeInstance, at: now, instance: changed, before: previous, worked: worked, readAt: readAt})
	s.emitEachLocked(renumbered, i)
	return changed, true
}

// storeChange is a change of kind of the instance i at now, as the usage
// history takes it (subject), set up further by set.
func storeChange(kind changeKind, now time.Time, i *Instance, set func(*change)) change {
	c := change{kind: kind, at: now, subject: subjectOf(i)}
	set(&c)
	return c
}

// remove forgets the instance id. The pin of a machine goes with its last
// instance: the pinned ones below it move up.
func (s *store) remove(id string) bool {
	s.mu.Lock()
	defer s.unlockAndDeliver()
	i, ok := s.instances[id]
	if !ok {
		return false
	}
	delete(s.instances, id)
	if since := i.work.since; !since.IsZero() {
		now := s.clock.Now()
		s.emitLocked(storeChange(changeWork, now, i, func(c *change) { c.start, c.end = since, now }))
	}
	var renumbered []*Instance
	if i.Pin > 0 {
		renumbered = s.numberPinsLocked()
	}
	s.changedLocked(append(idsOf(renumbered), id)...)
	s.emitLocked(change{kind: changeRemoved, instance: *i})
	s.emitEachLocked(renumbered, nil)
	return true
}

// removeStopped forgets those of ids whose state is stopped, as remove
// does, at once, and returns them in the order of ids.
func (s *store) removeStopped(ids []string) []string {
	s.mu.Lock()
	defer s.unlockAndDeliver()
	forgot := []string{}
	var removed []*Instance
	repin := false
	for _, id := range ids {
		i, ok := s.instances[id]
		if !ok || i.State != instanceapi.StateStopped {
			continue
		}
		delete(s.instances, id)
		forgot = append(forgot, id)
		removed = append(removed, i)
		repin = repin || i.Pin > 0
	}
	if len(forgot) == 0 {
		return forgot
	}
	var renumbered []*Instance
	if repin {
		renumbered = s.numberPinsLocked()
	}
	s.changedLocked(append(idsOf(renumbered), forgot...)...)
	for _, i := range removed {
		s.emitLocked(change{kind: changeRemoved, instance: *i})
	}
	s.emitEachLocked(renumbered, nil)
	return forgot
}

// pinMachine tells the machine an instance is pinned with: its host name, or
// itself for one that names none.
func pinMachine(i *Instance) string {
	if i.Hostname == "" {
		return "instance " + i.ID
	}
	return "host " + i.Hostname
}

// pinnedLocked returns the pinned machines (pinMachine) from the top: by the
// lowest Pin of their instances, then by name. Caller holds s.mu.
func (s *store) pinnedLocked() []string {
	pins := map[string]int{}
	for _, i := range s.instances {
		if i.Pin > 0 {
			machine := pinMachine(i)
			if pin, ok := pins[machine]; !ok || i.Pin < pin {
				pins[machine] = i.Pin
			}
		}
	}
	return slices.SortedFunc(maps.Keys(pins), func(a, b string) int { return cmp.Or(cmp.Compare(pins[a], pins[b]), strings.Compare(a, b)) })
}

// numberPinsLocked numbers the pinned machines 1, 2, … in their order, gives
// each one's instances its number, and returns those whose Pin it changed.
// Caller holds s.mu.
func (s *store) numberPinsLocked() []*Instance {
	return s.setPinsLocked(s.pinnedLocked())
}

// setPinsLocked pins machines, from the top, and no other, and returns the
// instances whose Pin it changed, by ID. Caller holds s.mu.
func (s *store) setPinsLocked(machines []string) []*Instance {
	place := map[string]int{}
	for n, machine := range machines {
		place[machine] = n + 1
	}
	var renumbered []*Instance
	for _, id := range slices.Sorted(maps.Keys(s.instances)) {
		i := s.instances[id]
		if pin := place[pinMachine(i)]; i.Pin != pin {
			i.Pin = pin
			renumbered = append(renumbered, i)
		}
	}
	return renumbered
}

// pinnedIDsLocked are the IDs of the pinned machines' instances, the
// machines from the top. Caller holds s.mu.
func (s *store) pinnedIDsLocked() []string {
	ids := []string{}
	for id, i := range s.instances {
		if i.Pin > 0 {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(cmp.Compare(s.instances[a].Pin, s.instances[b].Pin), strings.Compare(a, b))
	})
	return ids
}

// errPinsDiffer: the IDs to order the pinned machines by aren't of exactly
// the pinned ones, such as when one was pinned or unpinned since.
var errPinsDiffer = errors.New("list each pinned machine, by an instance of it, and only those")

// unknownInstanceError is an ID the hub doesn't have.
type unknownInstanceError string

func (e unknownInstanceError) Error() string { return "no such instance: " + string(e) }

// setPins orders the pinned machines as ids, each named by one or more of
// its instances, from the top (the first of each counts), and returns the
// pinned instances' IDs in their order. ids must name each pinned machine
// and nothing else: an ID the hub doesn't have is an unknownInstanceError,
// any other difference errPinsDiffer, and neither changes anything.
func (s *store) setPins(ids []string) ([]string, error) {
	s.mu.Lock()
	defer s.unlockAndDeliver()
	current := s.pinnedIDsLocked()
	var machines []string
	for _, id := range ids {
		i, ok := s.instances[id]
		if !ok {
			return current, unknownInstanceError(id)
		}
		if machine := pinMachine(i); !slices.Contains(machines, machine) {
			machines = append(machines, machine)
		}
	}
	if !slices.Equal(slices.Sorted(slices.Values(machines)), slices.Sorted(slices.Values(s.pinnedLocked()))) {
		return current, errPinsDiffer
	}
	renumbered := s.setPinsLocked(machines)
	if len(renumbered) == 0 {
		return current, nil
	}
	s.changedLocked(idsOf(renumbered)...)
	s.emitEachLocked(renumbered, nil)
	return s.pinnedIDsLocked(), nil
}

// refreshWork tells the subscribers of each instance whose work time, in
// whole minutes, moved since they last heard of it: a span that slides out
// of a window changes it without a change of the instance. The page adds
// the span going on itself.
func (s *store) refreshWork() {
	s.mu.Lock()
	defer s.unlockAndDeliver()
	now := s.clock.Now()
	for _, i := range s.sortedLocked() {
		minutes := i.work.at(now).minutes()
		if minutes != i.workSent {
			i.workSent = minutes
			s.emitLocked(change{kind: changeInstance, at: now, instance: *i, before: copyOf(i), shown: true})
		}
	}
}

// subscribe returns the instances, the settings and a channel of the
// changes after them.
func (s *store) subscribe() ([]Instance, hubSettings, chan storeEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan storeEvent, 256)
	s.chMu.Lock()
	s.subs[ch] = s.seq
	s.chMu.Unlock()
	return s.listLocked(), s.settings.clone(), ch
}

// getSettings returns a copy of the settings.
func (s *store) getSettings() hubSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings.clone()
}

// updateSettings changes the settings with change, which gets a copy of
// them, and returns them as the store keeps them after it. An error from
// change changes nothing; a change keeps them in the database and tells the
// subscribers.
func (s *store) updateSettings(change func(*hubSettings) error) (hubSettings, error) {
	s.mu.Lock()
	defer s.unlockAndDeliver()
	next := s.settings.clone()
	if err := change(&next); err != nil {
		return s.settings.clone(), err
	}
	next = next.clone()
	if next.equal(s.settings) {
		return next, nil
	}
	s.settings = next
	s.settingsDirty = s.marker != nil
	s.changedLocked()
	s.emitLocked(changeOfSettings(next.clone()))
	return next.clone(), nil
}

func (s *store) unsubscribe(ch chan storeEvent) {
	s.chMu.Lock()
	defer s.chMu.Unlock()
	if _, ok := s.subs[ch]; ok {
		delete(s.subs, ch)
		close(ch)
	}
}

// copyOf is a copy of i, for a change that tells it was there before.
func copyOf(i *Instance) *Instance {
	c := *i
	return &c
}

// changeOfSettings is the change to settings.
func changeOfSettings(settings hubSettings) change {
	return change{kind: changeSettings, settings: settings}
}

// emitEachLocked records a change, which the browsers see, of each
// instance in changed but except, which has one of its own. Caller holds
// s.mu.
func (s *store) emitEachLocked(changed []*Instance, except *Instance) {
	for _, i := range changed {
		if i != except {
			s.emitLocked(change{kind: changeInstance, instance: *i, before: copyOf(i), shown: true})
		}
	}
}

// scopedSpend is the spend of summary when it has a scope; nil otherwise.
func scopedSpend(summary *instanceapi.SummaryBody) *instanceapi.SummarySpend {
	if summary == nil || summary.Spend == nil || summary.Spend.Scope == "" {
		return nil
	}
	return summary.Spend
}

// spendHours is the spend of summary when it lists its hours; nil
// otherwise: an AgentAPI before 4.2's, or one whose spend isn't worked out.
func spendHours(summary *instanceapi.SummaryBody) *instanceapi.SummarySpend {
	if summary == nil || summary.Spend == nil || len(summary.Spend.Hours) == 0 {
		return nil
	}
	return summary.Spend
}
