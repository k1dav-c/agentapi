package httpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/quartz"

	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/instanceapi"
)

const (
	// taskCardsGather is how long the cards gather changes before they are
	// sent.
	taskCardsGather = time.Second
	// taskCardsAsk is how often a hub that keeps no cards is asked again.
	taskCardsAsk = 5 * time.Minute
	// taskCardsRetry is the wait after a delivery failed, doubling up to
	// taskCardsRetryMax.
	taskCardsRetry    = 15 * time.Second
	taskCardsRetryMax = 5 * time.Minute
	// taskCardsDeliverTimeout bounds one batch's delivery, and
	// taskCardsStopTimeout the last one's as the server stops.
	taskCardsDeliverTimeout = 30 * time.Second
	taskCardsStopTimeout    = time.Second
	// maxTaskBatch bounds a batch's cards, encoded: the hub reads events of
	// up to 1 MiB. One card is less, however its reply encodes.
	maxTaskBatch = 512 << 10
	// maxWaitingCards and maxWaitingCardBytes bound what waits for a hub
	// that doesn't answer; the oldest go first.
	maxWaitingCards     = 500
	maxWaitingCardBytes = 16 << 20
	// maxLiveTasks bounds the tasks whose later changes are sent.
	maxLiveTasks = 1000
)

// taskCardStore keeps the cards the hub hasn't taken: the state database.
type taskCardStore interface {
	PutTaskCard(key string, card instanceapi.TaskCard)
	DeleteTaskCard(key string)
	TaskCards() (map[string]instanceapi.TaskCard, error)
}

// taskCardSource is what the cards read of the conversation: the emitter.
type taskCardSource interface {
	SubscribeTo(wants func(convstate.EventType) bool, since uint64, epoch string) (int, <-chan convstate.Event, []convstate.Event)
	Unsubscribe(id int)
	TaskReply(id int, startedAt time.Time) (conv.Message, convstate.StatusChangeBody, bool)
	Tasks() []instanceapi.Task
}

// waitingCard is a card the hub hasn't taken in full: its latest change, or
// that the task ended.
type waitingCard struct {
	card instanceapi.TaskCard
	// changes counts the card's changes, and taken those the hub has.
	changes, taken int
}

// taskCards sends the hub each task of the conversation as it starts and
// ends (tasks.batch), and keeps each until the hub took it ended: in the
// state database too, so the tasks done while the hub was away, or before
// this server stopped, go once both are back. Only tasks that start while
// the server runs are sent, not a resumed conversation's. Without a hub, or
// with a hub that keeps no cards, it keeps nothing. Its lock is a feature
// module's.
type taskCards struct {
	sender insightsSender
	source taskCardSource
	// store keeps the waiting cards; nil keeps them in memory only.
	store taskCardStore
	// cost, if set, gives what the session's model calls since a time cost.
	cost   func(since time.Time) *instanceapi.TaskCost
	clock  quartz.Clock
	logger *slog.Logger
	// kick says a card changed.
	kick chan struct{}

	mu      sync.Mutex
	waiting map[string]*waitingCard
	// hubOff is set once the hub answered that it keeps no cards.
	hubOff bool

	// The observer's alone. since: a task from before it is history. live
	// are the tasks that started since, by key, with what they cost once
	// they ended.
	since time.Time
	live  map[string]*instanceapi.TaskCost
}

// newTaskCards returns the cards of the tasks from since on, when the server
// started: before it restored the conversation.
func newTaskCards(sender insightsSender, source taskCardSource, store taskCardStore, cost func(time.Time) *instanceapi.TaskCost, since time.Time, clock quartz.Clock, logger *slog.Logger) *taskCards {
	return &taskCards{
		sender: sender, source: source, store: store, cost: cost, clock: clock, logger: logger,
		kick: make(chan struct{}, 1), waiting: map[string]*waitingCard{}, since: since, live: map[string]*instanceapi.TaskCost{},
	}
}

func taskKey(id int, startedAt time.Time) string {
	return strconv.Itoa(id) + "@" + strconv.FormatInt(startedAt.UnixNano(), 10)
}

// start takes back the cards that waited when the server last stopped, and
// observes and sends until ctx ends. Call it once the conversation is
// restored, before the agent takes a message.
func (t *taskCards) start(ctx context.Context) {
	t.restore()
	go t.observe(ctx)
	go t.run(ctx)
}

// restore takes back the stored cards. A task that ran when the server
// stopped is over: as the conversation ended it before then, or failed, with
// the reply so far.
func (t *taskCards) restore() {
	if t.store == nil {
		return
	}
	stored, err := t.store.TaskCards()
	if err != nil {
		t.logger.Warn("Failed to read the tasks the hub hasn't taken", "error", err)
		return
	}
	if len(stored) == 0 {
		return
	}
	if !t.sender.SendsToHub() {
		// It left its hub: they aren't another one's.
		for key := range stored {
			t.store.DeleteTaskCard(key)
		}
		return
	}
	tasks := map[string]instanceapi.Task{}
	for _, task := range t.source.Tasks() {
		tasks[taskKey(task.ID, task.StartedAt)] = task
	}
	for key, card := range stored {
		if !card.Final() {
			task, ok := tasks[key]
			if ok && task.Final() {
				card, _ = t.cardOf(task, card.Cost)
			}
			if !ok || !task.Final() || !task.EndedAt.Before(t.since) {
				// The restored conversation ends a task cut midway now,
				// as completed unless it saw an error or a limit. When it
				// was cut isn't known: its reply is the last sign of it.
				ended := card.StartedAt
				if reply, _, found := t.source.TaskReply(card.ID, card.StartedAt); found && reply.Time.After(ended) {
					ended = reply.Time
				}
				card.EndedAt = &ended
				if card.Status != instanceapi.TaskStatusLimited {
					card.Status = instanceapi.TaskStatusFailed
					card.Errors = append(slices.Clone(card.Errors), "Tendyard stopped while the task ran")
				}
			}
		}
		t.put(key, card)
	}
}

// cardOf is task's card, with the reply and the session as the conversation
// has them; false, and without them, once it no longer has the task.
func (t *taskCards) cardOf(task instanceapi.Task, cost *instanceapi.TaskCost) (instanceapi.TaskCard, bool) {
	reply, status, ok := t.source.TaskReply(task.ID, task.StartedAt)
	card := instanceapi.TaskCard{
		ID: task.ID, StartedAt: task.StartedAt, EndedAt: task.EndedAt, Status: task.Status, Prompt: task.Prompt,
		Errors: task.Errors, Cost: cost, SessionID: status.AgentSessionID, SessionName: status.SessionName,
	}
	if task.Final() {
		card.Reply, card.ReplyCut = cutReply(reply.Message)
	}
	return card, ok
}

// cutReply is at most MaxTaskReply of text, on a character's edge.
func cutReply(text string) (string, bool) {
	if len(text) <= instanceapi.MaxTaskReply {
		return text, false
	}
	n := instanceapi.MaxTaskReply
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n], true
}

// put has card wait for the hub, unless the hub takes none.
func (t *taskCards) put(key string, card instanceapi.TaskCard) {
	if !t.sender.SendsToHub() {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.hubOff {
		return
	}
	w := t.waiting[key]
	if w == nil {
		w = &waitingCard{}
		t.waiting[key] = w
	} else {
		if card.SessionID == "" {
			card.SessionID, card.SessionName = w.card.SessionID, w.card.SessionName
		}
		if reflect.DeepEqual(w.card, card) {
			return
		}
	}
	w.card = card
	w.changes++
	if t.store != nil {
		t.store.PutTaskCard(key, card)
	}
	t.trimLocked()
	select {
	case t.kick <- struct{}{}:
	default:
	}
}

// oldestLocked are the waiting cards' keys, the earliest task first.
// Caller holds t.mu.
func (t *taskCards) oldestLocked() []string {
	return slices.SortedFunc(maps.Keys(t.waiting), func(a, b string) int {
		return cmp.Or(t.waiting[a].card.StartedAt.Compare(t.waiting[b].card.StartedAt), cmp.Compare(a, b))
	})
}

// trimLocked drops the oldest cards past what may wait. Caller holds t.mu.
func (t *taskCards) trimLocked() {
	size := 0
	for _, w := range t.waiting {
		size += len(w.card.Reply)
	}
	if len(t.waiting) <= maxWaitingCards && size <= maxWaitingCardBytes {
		return
	}
	dropped := 0
	for _, key := range t.oldestLocked() {
		if len(t.waiting) <= maxWaitingCards && size <= maxWaitingCardBytes {
			break
		}
		size -= len(t.waiting[key].card.Reply)
		t.dropLocked(key)
		dropped++
	}
	t.logger.Warn("Dropped the oldest tasks the hub hasn't taken: too many wait", "tasks", dropped)
}

// dropLocked forgets the waiting card key. Caller holds t.mu.
func (t *taskCards) dropLocked(key string) {
	delete(t.waiting, key)
	if t.store != nil {
		t.store.DeleteTaskCard(key)
	}
}

// run sends the cards that wait a moment after they change, again after a
// failure, and asks a hub that keeps none from time to time, until ctx
// ends.
func (t *taskCards) run(ctx context.Context) {
	timer := t.clock.NewTimer(taskCardsAsk, "taskcards", "send")
	defer timer.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.kick:
			if failures == 0 {
				timer.Reset(taskCardsGather, "taskcards", "send")
			}
			continue
		case <-timer.C:
		}
		wait := taskCardsAsk
		switch more, err := t.flush(ctx); {
		case err:
			wait = min(taskCardsRetry<<min(failures, 10), taskCardsRetryMax)
			failures++
		case more:
			failures, wait = 0, taskCardsGather
		default:
			failures = 0
		}
		timer.Reset(wait, "taskcards", "send")
	}
}

// batchLocked is the next batch, the earliest tasks first, with each card's
// changes in it. Caller holds t.mu.
func (t *taskCards) batchLocked() (cards []instanceapi.TaskCard, changes map[string]int, more bool) {
	cards, changes = []instanceapi.TaskCard{}, map[string]int{}
	size := 0
	for _, key := range t.oldestLocked() {
		w := t.waiting[key]
		if w.taken == w.changes {
			continue
		}
		data, err := json.Marshal(w.card)
		if err != nil {
			continue
		}
		if len(cards) == instanceapi.MaxTaskCards || (len(cards) > 0 && size+len(data) > maxTaskBatch) {
			return cards, changes, true
		}
		size += len(data)
		cards, changes[key] = append(cards, w.card), w.changes
	}
	return cards, changes, false
}

// flush sends a batch of what the hub hasn't taken; more says cards are
// left, failed that it has to be tried again. A hub that keeps no cards
// gets an empty batch, whose answer says whether it does now.
func (t *taskCards) flush(ctx context.Context) (more, failed bool) {
	if !t.sender.SendsToHub() {
		// Nobody to take them, now or, as far as this server knows, later.
		t.mu.Lock()
		defer t.mu.Unlock()
		t.dropAllLocked()
		return false, false
	}
	t.mu.Lock()
	cards, changes, more := t.batchLocked()
	asking := t.hubOff
	t.mu.Unlock()
	if len(cards) == 0 && !asking {
		return false, false
	}
	ctx, cancel := context.WithTimeout(ctx, taskCardsDeliverTimeout)
	defer cancel()
	status, body, err := t.sender.Deliver(ctx, instanceapi.EventTasksBatch, instanceapi.TasksBatch{Tasks: cards})
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case err == nil && status == http.StatusOK:
		var answer instanceapi.TasksAnswer
		if json.Unmarshal(body, &answer) != nil {
			return more, true
		}
		if t.hubOff == answer.Enabled {
			t.logger.Info("The hub's task cards changed", "enabled", answer.Enabled)
		}
		t.hubOff = !answer.Enabled
		if t.hubOff {
			t.dropAllLocked()
			return false, false
		}
		for key, n := range changes {
			w := t.waiting[key]
			if w == nil {
				continue
			}
			w.taken = n
			if w.taken == w.changes && w.card.Final() {
				t.dropLocked(key)
			}
		}
		return more, false
	case err == nil && status >= 200 && status < 300:
		// A hub before 6.6 takes any event as a sign of life and answers
		// 204: it keeps no cards.
		t.hubOff = true
		t.dropAllLocked()
		return false, false
	case err == nil && (status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge):
		// It won't take them later either.
		t.logger.Warn("The hub refused the tasks; dropped them", "tasks", len(cards), "status", status, "answer", string(body))
		for key := range changes {
			t.dropLocked(key)
		}
		return more, false
	}
	// No answer, or a key or clock to be put right: tried again.
	t.logger.Debug("Couldn't send the tasks to the hub; trying again", "tasks", len(cards), "status", status, "error", err)
	return more, true
}

func (t *taskCards) dropAllLocked() {
	for key := range t.waiting {
		t.dropLocked(key)
	}
}

// flushOnStop sends what the hub hasn't taken as the server stops, for at
// most taskCardsStopTimeout; what doesn't get through waits in the state
// database.
func (t *taskCards) flushOnStop(ctx context.Context) {
	t.mu.Lock()
	cards, _, _ := t.batchLocked()
	t.mu.Unlock()
	if len(cards) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, taskCardsStopTimeout)
	defer cancel()
	t.flush(ctx)
}

func taskCardsObserved(e convstate.EventType) bool {
	return e == convstate.EventTypeTaskUpdate || e == convstate.EventTypeSessionSync
}

// observe reads the emitter like an /events client, as the webhook's
// observer does, until ctx ends.
func (t *taskCards) observe(ctx context.Context) {
	var epoch string
	var seq uint64
	for ctx.Err() == nil {
		id, events, replay := t.source.SubscribeTo(taskCardsObserved, seq, epoch)
		last := seq
		for _, event := range replay {
			if sync, ok := event.Payload.(convstate.SessionSyncBody); ok {
				epoch, seq = sync.Epoch, max(seq, sync.Seq)
				continue
			}
			if n := event.Seq(); n != 0 && n <= last {
				continue
			}
			if p, ok := event.Payload.(convstate.TaskUpdateBody); ok {
				t.taskUpdated(p.Task, true)
			}
		}
		t.endGone()
	read:
		for {
			select {
			case <-ctx.Done():
				t.source.Unsubscribe(id)
				return
			case event, ok := <-events:
				if !ok {
					break read
				}
				seq = max(seq, event.Seq())
				switch p := event.Payload.(type) {
				case convstate.SessionSyncBody:
					// Another conversation, or this one changed: its tasks
					// so far are history, but for those sent that it
					// still has.
					epoch = p.Epoch
					t.since = t.clock.Now()
					t.endGone()
				case convstate.TaskUpdateBody:
					t.taskUpdated(p.Task, false)
				}
			}
		}
	}
}

// endGone ends the running tasks that the conversation no longer has: it was
// cleared, another was opened, or the agent refused the message. Nothing
// else tells of their end.
func (t *taskCards) endGone() {
	has := map[string]bool{}
	for _, task := range t.source.Tasks() {
		has[taskKey(task.ID, task.StartedAt)] = true
	}
	maps.DeleteFunc(t.live, func(key string, _ *instanceapi.TaskCost) bool { return !has[key] })
	gone := map[string]instanceapi.TaskCard{}
	t.mu.Lock()
	for key, w := range t.waiting {
		if !has[key] && !w.card.Final() {
			gone[key] = w.card
		}
	}
	t.mu.Unlock()
	now := t.clock.Now()
	for key, card := range gone {
		card.Status, card.EndedAt = instanceapi.TaskStatusFailed, &now
		card.Errors = append(slices.Clone(card.Errors), "The task left the conversation before it ended")
		t.put(key, card)
	}
}

// taskUpdated sends a task that started since the conversation did, and its
// end. A live event tells of each start, so a task it first tells of ended
// is history; a replay may have both in one.
func (t *taskCards) taskUpdated(task instanceapi.Task, replayed bool) {
	key := taskKey(task.ID, task.StartedAt)
	cost, known := t.live[key]
	if !known {
		if task.Final() && (!replayed || task.StartedAt.Before(t.since)) {
			return
		}
		if len(t.live) >= maxLiveTasks {
			clear(t.live)
		}
		t.live[key] = nil
	}
	if !task.Final() && known {
		// A message added, or a reply so far: the end has them.
		return
	}
	// The reply before the cost, which takes a while to read: another
	// conversation may have come since, and its cost isn't this task's.
	card, _ := t.cardOf(task, cost)
	if task.Final() && cost == nil && t.cost != nil {
		cost = t.cost(task.StartedAt)
		if _, _, ok := t.source.TaskReply(task.ID, task.StartedAt); ok {
			card.Cost, t.live[key] = cost, cost
		}
	}
	t.put(key, card)
}
