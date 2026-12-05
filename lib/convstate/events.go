package convstate

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/transcript"
)

type EventType string

const (
	EventTypeMessageUpdate     EventType = "message_update"
	EventTypeStatusChange      EventType = "status_change"
	EventTypeError             EventType = "agent_error"
	EventTypeRichMessageUpdate EventType = "rich_message_update"
	EventTypeHeartbeat         EventType = "heartbeat"
	EventTypeSessionSync       EventType = "session_sync"
	EventTypeRequestUpdate     EventType = "request_update"
	EventTypeTaskUpdate        EventType = "task_update"
	EventTypeQueueUpdate       EventType = "queue_update"
	EventTypeSummaryUpdate     EventType = "summary_update"
)

type MessageUpdateBody struct {
	Id      int       `json:"id" doc:"Unique identifier for the message. This identifier also represents the order of the message in the conversation history."`
	Role    conv.Role `json:"role" doc:"Role of the message author"`
	Message string    `json:"message" doc:"Message content: the user's message, or the agent's reply as text."`
	Time    time.Time `json:"time" doc:"Timestamp of the message"`
	Seq     uint64    `json:"seq" doc:"Sequence number of this change. Pass the highest one seen as ?since= when reconnecting to /events to receive only later changes."`
}

// SessionSyncBody is the first event on /events. It tells the client whether
// the replay that follows is the full state (discard anything cached) or
// only the changes after the ?since= sequence it asked for. It is sent
// again, with a new epoch, when the conversation is reset, which leaves it
// empty. When the conversation changes in a way updates can't express (a
// message was removed), it gets a new epoch and the stream ends instead:
// the client reconnects with its old epoch and gets the full state.
type SessionSyncBody struct {
	Epoch string `json:"epoch" doc:"Identifies this conversation state. It changes when the conversation is reset or rebuilt, and when the server restarts (with --state-db, only after an unclean exit); a cache from another epoch must be discarded. A rebuild (a message was taken back) ends the stream: reconnect with the old epoch to get the full state."`
	Full  bool   `json:"full" doc:"True when the replay that follows is the full state rather than the changes after ?since=."`
	Seq   uint64 `json:"seq" doc:"Highest sequence number in the replay that follows (the ?since= value when it holds nothing new). The replay is grouped by kind, not in seq order: it is complete at its last event, the first to carry an SSE id, and only then can a client resume from this seq."`
}

type StatusChangeBody struct {
	Status    instanceapi.AgentStatus    `json:"status" doc:"Backward-compatible agent activity status."`
	Lifecycle instanceapi.LifecycleState `json:"lifecycle" doc:"Detailed process lifecycle state."`
	ServerID  string                     `json:"server_id" doc:"Random identifier of this AgentAPI run: it changes every time AgentAPI starts."`
	Turn      uint64                     `json:"turn" doc:"How many times the agent started working since AgentAPI started."`
	// AgentSessionID is the agent's own session.
	AgentSessionID string                `json:"agent_session_id,omitempty" doc:"The agent's own session ID, which GET /sessions lists and resuming opens, once the agent reports it."`
	AgentType      instanceapi.AgentType `json:"agent_type" doc:"Type of the agent being used by the server."`
	Transport      instanceapi.Transport `json:"transport" doc:"How AgentAPI drives the agent: native. AgentAPI 2 also had pty."`
	Version        string                `json:"agentapi_version" doc:"Version of the AgentAPI server."`
	// SessionName is what the agent calls the session, for telling
	// sessions apart.
	SessionName string `json:"session_name,omitempty" doc:"Name the agent gave the session: Claude Code's title (or its /rename), Codex's thread name or Pi's /name. Empty until the agent names it."`
	// PendingRequests counts the structured requests the agent is
	// waiting on.
	PendingRequests int                      `json:"pending_requests,omitempty" doc:"Number of requests (approvals, questions, plans) the agent is waiting on; see GET /requests."`
	Capabilities    *agentstate.Capabilities `json:"capabilities,omitempty" doc:"Optional operations the agent supports."`
	// LoginRequired is set while the agent can't work until the user logs
	// in.
	LoginRequired *agentstate.LoginRequired `json:"login_required,omitempty" doc:"Set while the agent waits for the user to log in: the command to run in a terminal on the machine AgentAPI runs on."`
	// Settings is set for agents whose settings can change.
	Settings *agentstate.Settings `json:"settings,omitempty" doc:"The agent's permission mode, model and reasoning effort, for agents with the settings capability; see GET /settings."`
	// Usage is set once the agent reports it.
	Usage *agentstate.AgentUsage `json:"usage,omitempty" doc:"How full the agent's context window is and the account's rate limits, as the agent last reported them."`
	// LimitStop is set while a turn a usage limit stopped holds the queue.
	LimitStop *agentstate.LimitStop `json:"limit_stop,omitempty" doc:"Set when the agent's last turn stopped because the account reached a usage limit, until a turn starts or the stop is dismissed (DELETE /limit)."`
	// RetryWait is set while a failed turn waits to be tried again, which
	// holds the queue.
	RetryWait *agentstate.RetryWait `json:"retry_wait,omitempty" doc:"Set when the agent's last turn failed on an upstream error that may pass (an HTTP 5xx or 429, an overloaded API) and AgentAPI tries it again at retry_at, until a turn starts or the retry is cancelled (DELETE /retry)."`
	// Terminal says whether GET /terminal has a shell.
	Terminal bool `json:"terminal,omitempty" doc:"A shell terminal in the agent's working directory is available at GET /terminal."`
	// AgentCLI is the agent's CLI, once the server set it.
	AgentCLI *instanceapi.AgentCLI `json:"agent_cli,omitempty" doc:"The agent's CLI: its version, whether POST /agent/update can update it, and how far an update is. Missing from earlier releases."`
}

type ErrorBody struct {
	Message string          `json:"message" doc:"Error message"`
	Level   conv.ErrorLevel `json:"level" doc:"Error level"`
	Time    time.Time       `json:"time" doc:"Timestamp when the error occurred"`
	// number counts the errors the emitter stored, from 1. A subscription
	// replays the stored errors, so the webhook observer, which subscribes
	// again when its subscription ends, tells the ones it sent by it.
	number uint64
}

// Number counts the errors the emitter stored, from 1, so that a replayed
// error can be told from a new one.
func (b ErrorBody) Number() uint64 { return b.number }

// RichMessageUpdateBody is the SSE payload for rich message updates.
type RichMessageUpdateBody struct {
	transcript.RichMessage
	Seq uint64 `json:"seq" doc:"Sequence number of this change; see message_update."`
}

// RequestUpdateBody is the SSE payload for a structured request that was
// opened or changed state.
type RequestUpdateBody struct {
	agentstate.RequestState
	Seq uint64 `json:"seq" doc:"Sequence number of this change; see message_update."`
}

// HeartbeatBody is a periodic SSE keep-alive. It lets clients detect
// connections that died without a FIN (e.g. after system sleep), which
// otherwise never produce an error on the client side.
type HeartbeatBody struct {
	Time time.Time `json:"time" doc:"Server time when the heartbeat was sent"`
}

type Event struct {
	Type    EventType
	Payload any
}

// Seq is the sequence number of the change the event carries, or 0 for an
// event without one (the status, an error, the summary).
func (event Event) Seq() uint64 {
	switch body := event.Payload.(type) {
	case MessageUpdateBody:
		return body.Seq
	case RichMessageUpdateBody:
		return body.Seq
	case RequestUpdateBody:
		return body.Seq
	case TaskUpdateBody:
		return body.Seq
	case QueueUpdateBody:
		return body.Seq
	}
	return 0
}

type EventEmitter struct {
	mu       sync.Mutex
	messages []conv.Message
	// epoch identifies the current conversation state; seq numbers every
	// message, rich message and request change so a reconnecting client can
	// ask for only what it hasn't seen. messageSeq, richSeq and requestSeq
	// hold the seq of each entry's latest change.
	epoch        string
	seq          uint64
	messageSeq   []uint64
	richSeq      []uint64
	richMessages []transcript.RichMessage
	richIndex    map[richKey]int // a rich message's position, by its key
	// hotTasks is how many of the latest tasks' rich messages and timeline
	// events are held (0: all), recentTasks how many tasks a full replay
	// holds; win is what was let go of (window.go).
	hotTasks    int
	recentTasks int
	win         window
	requests    []agentstate.RequestState
	requestSeq  []uint64
	// agent is the conversation's state as lib/native last reported it
	// (SetState), stored what of it was stored last. The status updates
	// show the parts below, each nil until the agent reported it.
	agent              agentstate.ConversationState
	stored             agentstate.StoredState
	capabilities       *agentstate.Capabilities
	loginRequired      *agentstate.LoginRequired
	settings           *agentstate.Settings
	usage              *agentstate.AgentUsage
	limitStop          *agentstate.LimitStop
	retryWait          *agentstate.RetryWait
	terminal           bool
	agentCLI           *instanceapi.AgentCLI // as the server last set it (SetAgentCLI)
	sessionEvents      []transcript.SessionEvent
	nextSessionEventID int
	status             instanceapi.AgentStatus
	lifecycle          instanceapi.LifecycleState
	// lifecycleHeld: the server set lifecycle to restarting, exited or
	// failed, which the conversation's status doesn't change until the
	// server releases it (ReleaseLifecycle); reported is the lifecycle the
	// conversation's status gives meanwhile.
	lifecycleHeld       bool
	reported            instanceapi.LifecycleState
	serverID            string
	turn                uint64
	agentSessionID      string
	handoffRevision     uint64
	agentType           instanceapi.AgentType
	sessionName         string
	chans               map[int]subscriber
	chanIdx             int
	subscriptionBufSize uint
	errors              []ErrorBody
	errorCount          uint64 // the errors emitted, also before a reset
	// tasks derives the tasks from the changes; taskSeq holds the seq of
	// each task's latest change, by its ID.
	tasks   *taskTracker
	taskSeq map[int]uint64
	// taskTimer ends a task whose agent stays idle after an answer; see
	// taskTracker.statusChanged.
	taskTimer *quartz.Timer
	// queue is the message queue as the server last reported it (version
	// queueVersion), sent with seq queueSeq.
	queue        []QueuedMessage
	queueVersion uint64
	queueSeq     uint64
	// instance names the AgentAPI in summaries, which summary sends.
	instance func() instanceapi.WebhookInstance
	summary  summaryFeed
	// seenAt is when a client last showed the conversation to the user: a
	// task that ended after it is unread.
	seenAt         time.Time
	clock          quartz.Clock
	onStatusChange func(previous, current instanceapi.AgentStatus)
	// persister, if set, stores every change of the conversation state.
	persister Persister
}

// Persister stores conversation state changes so they survive a restart.
// The emitter calls it with its lock held, so its methods must not block
// (statedb.DB queues the writes).
type Persister interface {
	PutMessage(msg conv.Message, seq uint64)
	// TruncateMessages removes the messages with an ID of at least fromID.
	TruncateMessages(fromID int)
	// PutRichMessage stores msg, which it may keep: the emitter never
	// changes a stored rich message (or its content) in place.
	PutRichMessage(pos int, msg transcript.RichMessage, seq uint64)
	AppendSessionEvents(events []transcript.SessionEvent)
	PutRequest(state agentstate.RequestState, seq uint64)
	DeleteRequest(id string)
	SetSeq(epoch string, seq uint64)
	SetSessionName(name string)
	// SetSessionRef stores what resumes the agent's session.
	SetSessionRef(ref string)
	// SetStoredState stores the part of the conversation's state that
	// survives a restart (agentstate.StoredState) whenever it changes. It
	// may keep state: the emitter doesn't change it.
	SetStoredState(state agentstate.StoredState)
	// SetSeenAt stores when a client last showed the conversation.
	SetSeenAt(at time.Time)
	// PutTask stores the task the user's message id started, encoded as
	// JSON.
	PutTask(id int, data []byte, seq uint64)
	// DeleteTask removes the task the user's message id started.
	DeleteTask(id int)
	// Reset removes the conversation; epoch is the new epoch.
	Reset(epoch string)
}

// EmitterState is conversation state restored from a Persister.
type EmitterState struct {
	Epoch         string
	Seq           uint64
	Messages      []conv.Message
	MessageSeqs   []uint64
	RichMessages  []transcript.RichMessage
	RichSeqs      []uint64
	SessionEvents []transcript.SessionEvent
	// RichBase is the stored position of RichMessages[0]. Cold is set when
	// the rich messages and timeline events of the tasks before HotTask,
	// which started at HotTime, stayed in the state database; ColdSeq is
	// the latest change of those rich messages.
	RichBase    int
	Cold        bool
	HotTask     int
	HotTime     time.Time
	ColdSeq     uint64
	Requests    []agentstate.RequestState
	RequestSeqs []uint64
	Tasks       []instanceapi.Task
	TaskSeqs    []uint64
	SessionName string
	// SessionRef is what resumes the agent's session, shown as its
	// session ID until the agent reports one.
	SessionRef string
	// Stored is the part of the conversation's state that survived the
	// restart (a limit stop, a retry wait), which status updates show
	// until the conversation reports its state.
	Stored agentstate.StoredState
	// SeenAt is when a client last showed the conversation; zero takes
	// the restored tasks as seen.
	SeenAt time.Time
}

// ConvertStatus is the agent status a conversation status reports.
func ConvertStatus(status conv.Status) instanceapi.AgentStatus {
	switch status {
	case conv.StatusInitializing:
		return instanceapi.AgentStatusRunning
	case conv.StatusStable:
		return instanceapi.AgentStatusStable
	case conv.StatusChanging:
		return instanceapi.AgentStatusRunning
	default:
		panic(fmt.Sprintf("unknown conversation status: %s", status))
	}
}

const defaultSubscriptionBufSize uint = 1024

// maxStoredErrors caps the number of errors retained for late subscribers.
const maxStoredErrors = 100

type EventEmitterOption func(*EventEmitter)

func WithAgentType(agentType instanceapi.AgentType) EventEmitterOption {
	return func(e *EventEmitter) {
		e.agentType = agentType
	}
}

// WithTerminal reports in status updates that GET /terminal has a shell.
func WithTerminal() EventEmitterOption {
	return func(e *EventEmitter) { e.terminal = true }
}

// WithServerID sets the identifier of this AgentAPI run reported in status
// updates.
func WithServerID(serverID string) EventEmitterOption {
	return func(e *EventEmitter) { e.serverID = serverID }
}

func WithClock(clock quartz.Clock) EventEmitterOption {
	return func(e *EventEmitter) {
		e.clock = clock
	}
}

// WithPersister stores every change of the conversation state with p.
func WithPersister(p Persister) EventEmitterOption {
	return func(e *EventEmitter) { e.persister = p }
}

// Restore replaces the conversation state with state, without storing it
// again. Call it before anyone subscribes.
func (e *EventEmitter) Restore(state EmitterState) {
	e.mu.Lock()
	defer e.unlock()
	if state.Epoch != "" {
		e.epoch = state.Epoch
	}
	e.seq = state.Seq
	e.messages = slices.Clone(state.Messages)
	e.messageSeq = slices.Clone(state.MessageSeqs)
	e.richMessages = slices.Clone(state.RichMessages)
	for i := range e.richMessages {
		e.richMessages[i].Content = nonNilContent(e.richMessages[i].Content)
	}
	e.richSeq = slices.Clone(state.RichSeqs)
	e.win = window{richBase: state.RichBase, cold: state.Cold, hotTask: state.HotTask, hotTime: state.HotTime, coldSeq: state.ColdSeq}
	e.seq = max(e.seq, state.ColdSeq)
	e.richIndex = make(map[richKey]int, len(e.richMessages))
	for i, msg := range e.richMessages {
		e.richIndex[richKey{msg.MessageID, msg.Role}] = i
	}
	e.sessionEvents = slices.Clone(state.SessionEvents)
	shareRestoredContent(e.richMessages, e.sessionEvents)
	e.nextSessionEventID = 1
	for _, ev := range e.sessionEvents {
		e.nextSessionEventID = max(e.nextSessionEventID, ev.EventID+1)
	}
	e.requests = slices.Clone(state.Requests)
	e.requestSeq = slices.Clone(state.RequestSeqs)
	e.sessionName = state.SessionName
	e.agentSessionID = state.SessionRef
	e.stored = state.Stored.Clone()
	e.agent.Stored = e.stored
	e.limitStop = e.stored.LimitStop
	e.retryWait = e.stored.RetryWait
	e.seenAt = state.SeenAt
	if e.seenAt.IsZero() {
		e.seenAt = e.clock.Now()
	}
	// A task that ran when AgentAPI stopped is over, and the restored
	// messages are history: a database written before tasks were kept has
	// none for them, which are derived as done. A task whose message is
	// gone goes (taskTracker.restore).
	changed := e.tasks.restore(slices.Clone(state.Tasks), e.messages, e.clock.Now())
	e.taskSeq = map[int]uint64{}
	for i, task := range state.Tasks {
		if p := e.tasks.owner(task.ID); p >= 0 && e.tasks.tasks[p].ID == task.ID {
			e.taskSeq[task.ID] = state.TaskSeqs[i]
		} else if e.persister != nil {
			e.persister.DeleteTask(task.ID)
		}
	}
	e.tasksChangedLocked(changed)
	if n := len(e.messages); n > 0 && !e.messages[n-1].Time.Before(e.tasks.since) {
		e.tasks.since = e.messages[n-1].Time.Add(time.Nanosecond)
	}
	e.trimLocked()
}

// Epoch identifies the current conversation state; see SessionSyncBody.
func (e *EventEmitter) Epoch() string {
	e.mu.Lock()
	defer e.unlock()
	return e.epoch
}

func WithStatusChangeHandler(handler func(previous, current instanceapi.AgentStatus)) EventEmitterOption {
	return func(e *EventEmitter) {
		e.onStatusChange = handler
	}
}

func NewEventEmitter(opts ...EventEmitterOption) *EventEmitter {
	e := &EventEmitter{
		messages:            make([]conv.Message, 0),
		sessionEvents:       make([]transcript.SessionEvent, 0),
		nextSessionEventID:  1,
		status:              instanceapi.AgentStatusRunning,
		lifecycle:           instanceapi.LifecycleStarting,
		reported:            instanceapi.LifecycleStarting,
		chans:               make(map[int]subscriber),
		subscriptionBufSize: defaultSubscriptionBufSize,
		epoch:               NewEpoch(),
		recentTasks:         DefaultRecentTasks,
	}
	for _, opt := range opts {
		opt(e)
	}
	if e.hotTasks > 0 {
		e.hotTasks = max(e.hotTasks, e.recentTasks)
	}
	if e.clock == nil {
		e.clock = quartz.NewReal()
	}
	e.tasks = newTaskTracker(e.clock.Now())
	e.taskSeq = map[int]uint64{}
	return e
}

// subscriber is a subscription's channel and the events it gets.
type subscriber struct {
	ch    chan Event
	wants func(EventType) bool
}

// AllEvents picks the events a subscription gets (GET /events): all but
// the summary, a view of the others, which goes only to subscriptions that
// ask for it (SummaryEvents).
func AllEvents(t EventType) bool { return t != EventTypeSummaryUpdate }

// unlock releases e.mu, which every method that holds it does through
// unlock: what changed the conversation may have changed its summary,
// which is sent once, with all the changes made.
func (e *EventEmitter) unlock() {
	e.sendSummaryLocked()
	e.mu.Unlock()
}

// Assumes the caller holds the lock.
func (e *EventEmitter) notifyChannels(eventType EventType, payload any) {
	event := Event{Type: eventType, Payload: payload}
	for chanId, sub := range e.chans {
		if !sub.wants(eventType) {
			continue
		}
		select {
		case sub.ch <- event:
		default:
			// If the channel is full, close it.
			// Listeners must actively drain the channel.
			e.unsubscribeInner(chanId)
		}
	}
	// What changes the conversation's state may change its summary.
	if eventType != EventTypeSummaryUpdate && eventType != EventTypeHeartbeat {
		e.summary.changed = true
	}
}

// NewEpoch returns a new random epoch (see SessionSyncBody).
func NewEpoch() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Reset clears all conversation state — messages, rich messages, requests,
// timeline and errors. Used when restarting with a clean slate.
func (e *EventEmitter) Reset() {
	e.mu.Lock()
	defer e.unlock()
	e.handoffRevision++
	e.messages = nil
	e.messageSeq = nil
	e.richMessages = nil
	e.richSeq = nil
	e.richIndex = nil
	e.win = window{}
	e.requests = nil
	e.requestSeq = nil
	e.tasks.reset(e.clock.Now())
	e.taskSeq = map[int]uint64{}
	// A new epoch makes reconnecting clients drop their cache; connected
	// clients are told now so they clear the old conversation.
	e.epoch = NewEpoch()
	if e.persister != nil {
		e.persister.Reset(e.epoch)
	}
	e.notifyChannels(EventTypeSessionSync, SessionSyncBody{Epoch: e.epoch, Full: true})
	e.sessionEvents = nil
	e.nextSessionEventID = 1
	e.errors = nil
	e.sessionName = ""
}

// currentStateAsEvents returns the events wants accepts that rebuild the
// current state for a new subscriber. With a matching epoch, only messages,
// rich messages and requests changed after since are included; otherwise
// the full state is, of the recent tasks only (see DefaultRecentTasks):
// the earlier ones are read a page at a time. A full replay that starts
// with a session_sync holds the tasks the newest first
// (newestTaskFirstLocked). Caller holds e.mu.
func (e *EventEmitter) currentStateAsEvents(since uint64, epoch string, wants func(EventType) bool) []Event {
	// since 0 asks for everything: the client must replace its state rather
	// than merge into what it holds. So does a client that resumes from
	// before a change the emitter let go of (trimLocked).
	full := epoch != e.epoch || since == 0 || since > e.seq || since < e.win.coldSeq
	var recent PageRange
	if full {
		since = 0
		recent = e.recentLocked()
	}
	var events []Event
	// The session sync goes first; its Seq is filled in below with the
	// highest seq in the replay, so the client knows when the replay is
	// complete and can apply it at once.
	sync := wants(EventTypeSessionSync)
	if sync {
		events = append(events, Event{Type: EventTypeSessionSync})
	}
	replaySeq := since
	var messages, rich []Event
	// richTasks has the task of each rich message, for
	// newestTaskFirstLocked.
	var richTasks []int
	if wants(EventTypeMessageUpdate) {
		messages = make([]Event, 0, len(e.messages))
		for i, msg := range e.messages {
			if e.messageSeq[i] <= since || full && !recent.holdsMessage(msg.Id) {
				continue
			}
			replaySeq = max(replaySeq, e.messageSeq[i])
			messages = append(messages, Event{
				Type:    EventTypeMessageUpdate,
				Payload: MessageUpdateBody{Id: msg.Id, Role: msg.Role, Message: msg.Message, Time: msg.Time, Seq: e.messageSeq[i]},
			})
		}
	}
	if wants(EventTypeRichMessageUpdate) {
		// The rich messages come by task: one without a TaskID goes with
		// the one before it.
		task := beforeTasks
		for i, msg := range e.richMessages {
			if msg.TaskID != nil {
				task = *msg.TaskID
			}
			if e.richSeq[i] <= since || full && !recent.HoldsRich(msg.TaskID) {
				continue
			}
			replaySeq = max(replaySeq, e.richSeq[i])
			richTasks = append(richTasks, task)
			rich = append(rich, Event{
				Type:    EventTypeRichMessageUpdate,
				Payload: RichMessageUpdateBody{RichMessage: msg, Seq: e.richSeq[i]},
			})
		}
	}
	// A client that wants session_sync gets the status first, then the
	// tasks of a full replay the newest first, each with its rich
	// messages: the one it looks at is whole before the earlier ones
	// arrive. Other clients get the order they always had.
	newestFirst := full && sync
	events = slices.Grow(events, len(messages)+len(rich)+len(e.errors)+len(e.requests)+len(e.tasks.tasks)+4)
	if !newestFirst {
		events = append(events, messages...)
	}
	if wants(EventTypeStatusChange) {
		events = append(events, Event{
			Type:    EventTypeStatusChange,
			Payload: e.statusChangeBody(),
		})
	}
	if wants(EventTypeError) {
		for _, err := range e.errors {
			events = append(events, Event{
				Type:    EventTypeError,
				Payload: err,
			})
		}
	}
	if newestFirst {
		events = append(events, e.newestTaskFirstLocked(messages, rich, richTasks)...)
	} else {
		events = append(events, rich...)
	}

	if wants(EventTypeRequestUpdate) {
		for i, req := range e.requests {
			if e.requestSeq[i] <= since {
				continue
			}
			replaySeq = max(replaySeq, e.requestSeq[i])
			events = append(events, Event{
				Type:    EventTypeRequestUpdate,
				Payload: RequestUpdateBody{RequestState: req, Seq: e.requestSeq[i]},
			})
		}
	}

	if wants(EventTypeQueueUpdate) && e.queueSeq > since {
		replaySeq = max(replaySeq, e.queueSeq)
		events = append(events, Event{
			Type:    EventTypeQueueUpdate,
			Payload: QueueUpdateBody{Queue: slices.Clone(e.queue), Seq: e.queueSeq},
		})
	}
	if wants(EventTypeTaskUpdate) {
		for i, task := range e.tasks.tasks {
			seq := e.taskSeq[task.ID]
			if seq <= since || full && !recent.holdsMessage(task.ID) {
				continue
			}
			replaySeq = max(replaySeq, seq)
			events = append(events, Event{
				Type:    EventTypeTaskUpdate,
				Payload: TaskUpdateBody{Task: numbered(task, i), Seq: seq},
			})
		}
	}

	if wants(EventTypeSummaryUpdate) {
		events = append(events, Event{Type: EventTypeSummaryUpdate, Payload: SummaryUpdateBody{SummaryBody: e.summaryLocked()}})
	}

	if full && recent.More {
		// The client holds the state as of now, but the earlier tasks it
		// reads a page at a time.
		replaySeq = e.seq
	}
	if sync {
		events[0].Payload = SessionSyncBody{Epoch: e.epoch, Full: full, Seq: replaySeq}
	}
	return events
}

// beforeTasks is the block, in a replay, of what came before the first task.
const beforeTasks = math.MinInt

// newestTaskFirstLocked orders the message and rich message events of a
// full replay by task, the newest task first, and what came before the
// first task last. Within a task the messages come in ascending order,
// then its rich messages in the order they have. A message belongs to the
// task with the greatest ID not above its own; a rich message to
// richTasks' task at its index. Caller holds e.mu.
func (e *EventEmitter) newestTaskFirstLocked(messages, rich []Event, richTasks []int) []Event {
	starts := make([]int, len(e.tasks.tasks))
	for i, task := range e.tasks.tasks {
		starts[i] = task.ID
	}
	slices.Sort(starts)
	type block struct{ messages, rich []Event }
	blocks := map[int]*block{}
	at := func(task int) *block {
		b := blocks[task]
		if b == nil {
			b = &block{}
			blocks[task] = b
		}
		return b
	}
	for _, event := range messages {
		id := event.Payload.(MessageUpdateBody).Id
		task := beforeTasks
		if i, found := slices.BinarySearch(starts, id); found {
			task = starts[i]
		} else if i > 0 {
			task = starts[i-1]
		}
		b := at(task)
		b.messages = append(b.messages, event)
	}
	for i, event := range rich {
		b := at(richTasks[i])
		b.rich = append(b.rich, event)
	}
	tasks := slices.Sorted(maps.Keys(blocks))
	slices.Reverse(tasks)
	out := make([]Event, 0, len(messages)+len(rich))
	for _, task := range tasks {
		b := blocks[task]
		slices.SortStableFunc(b.messages, func(x, y Event) int {
			return cmp.Compare(x.Payload.(MessageUpdateBody).Id, y.Payload.(MessageUpdateBody).Id)
		})
		out = append(out, b.messages...)
		out = append(out, b.rich...)
	}
	return out
}

// Subscribe returns:
// - a subscription ID that can be used to unsubscribe.
// - a channel for receiving events.
// - a list of events that allow to recreate the state of the conversation right before the subscription was created.
func (e *EventEmitter) Subscribe() (int, <-chan Event, []Event) {
	return e.SubscribeTo(AllEvents, 0, "")
}

// SubscribeSince is Subscribe for a client that already has the state up to
// sequence since in epoch: the returned events start with a session_sync and
// hold only later changes, or the full state if the epoch doesn't match.
func (e *EventEmitter) SubscribeSince(since uint64, epoch string) (int, <-chan Event, []Event) {
	return e.SubscribeTo(AllEvents, since, epoch)
}

// SubscribeTo is SubscribeSince for the events wants accepts: neither the
// channel nor the replay holds others.
func (e *EventEmitter) SubscribeTo(wants func(EventType) bool, since uint64, epoch string) (int, <-chan Event, []Event) {
	e.mu.Lock()
	defer e.unlock()
	stateEvents := e.currentStateAsEvents(since, epoch, wants)

	// Once a channel becomes full, it will be closed.
	ch := make(chan Event, e.subscriptionBufSize)
	e.chans[e.chanIdx] = subscriber{ch: ch, wants: wants}
	e.chanIdx++
	if wants(EventTypeSummaryUpdate) && e.summary.sent == nil {
		// The replay holds the summary: what changes next is news.
		summary := stateEvents[len(stateEvents)-1].Payload.(SummaryUpdateBody).SummaryBody
		e.summary.sent = &summary
	}
	return e.chanIdx - 1, ch, stateEvents
}

// Assumes the caller holds the lock.
func (e *EventEmitter) unsubscribeInner(chanId int) {
	sub, ok := e.chans[chanId]
	if !ok {
		return
	}
	close(sub.ch)
	delete(e.chans, chanId)
}

// Subscribers returns how many subscriptions are open.
func (e *EventEmitter) Subscribers() int {
	e.mu.Lock()
	defer e.unlock()
	return len(e.chans)
}

func (e *EventEmitter) Unsubscribe(chanId int) {
	e.mu.Lock()
	defer e.unlock()
	e.unsubscribeInner(chanId)
}
