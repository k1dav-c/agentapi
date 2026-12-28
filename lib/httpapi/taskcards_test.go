package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/statedb"
)

// cardHub is a sender whose hub answers as set.
type cardHub struct {
	mu      sync.Mutex
	joined  bool
	status  int
	enabled bool
	err     error
	got     []instanceapi.TaskCard
	asked   int
}

func (h *cardHub) SendsToHub() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.joined
}

func (h *cardHub) Deliver(_ context.Context, eventType string, data any) (int, []byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked++
	if h.err != nil {
		return 0, nil, h.err
	}
	batch := data.(instanceapi.TasksBatch)
	if eventType == instanceapi.EventTasksBatch && h.status == http.StatusOK && h.enabled {
		h.got = append(h.got, batch.Tasks...)
	}
	body, _ := json.Marshal(instanceapi.TasksAnswer{Enabled: h.enabled})
	return h.status, body, nil
}

func (h *cardHub) set(f func(*cardHub)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f(h)
}

func (h *cardHub) taken() []instanceapi.TaskCard {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]instanceapi.TaskCard{}, h.got...)
}

func openStateDB(t *testing.T, path string) *statedb.DB {
	t.Helper()
	db, err := statedb.Open(path, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// cardsFixture is the cards of an emitter whose tasks the test drives.
type cardsFixture struct {
	*taskCards
	emitter *convstate.EventEmitter
	clock   *quartz.Mock
	msgs    []conv.Message
}

func newCardsFixture(t *testing.T, hub *cardHub, store taskCardStore) *cardsFixture {
	t.Helper()
	clock := quartz.NewMock(t)
	emitter := convstate.NewEventEmitter(convstate.WithClock(clock))
	cost := func(time.Time) *instanceapi.TaskCost { return &instanceapi.TaskCost{USD: 0.5, Calls: 1} }
	f := &cardsFixture{
		taskCards: newTaskCards(hub, emitter, store, cost, clock.Now(), clock, slog.New(slog.DiscardHandler)),
		emitter:   emitter, clock: clock,
	}
	return f
}

// observed starts the observer and waits until it reads the emitter.
func (f *cardsFixture) observed(t *testing.T) {
	t.Helper()
	go f.observe(t.Context())
	require.Eventually(t, func() bool { return f.emitter.Subscribers() == 1 }, 5*time.Second, time.Millisecond)
}

func (f *cardsFixture) say(id int, role conv.Role, text string) {
	f.msgs = append(f.msgs, conv.Message{Id: id, Role: role, Message: text, Time: f.clock.Now()})
	f.emitter.EmitMessages(f.msgs)
}

func (f *cardsFixture) turn(id int, prompt, reply string) {
	f.say(id, conv.RoleUser, prompt)
	f.emitter.EmitStatus(conv.StatusChanging)
	f.say(id+1, conv.RoleAgent, reply)
	f.emitter.EmitStatus(conv.StatusStable)
}

func (f *cardsFixture) waits(t *testing.T, n int, final bool) {
	t.Helper()
	require.Eventually(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, w := range f.waiting {
			if w.card.Final() != final {
				return false
			}
		}
		return len(f.waiting) == n
	}, 5*time.Second, time.Millisecond)
}

// A task goes to the hub when it starts and when it ended, and then no
// longer waits.
func TestTaskCardsSent(t *testing.T) {
	t.Parallel()
	hub := &cardHub{joined: true, status: http.StatusOK, enabled: true}
	f := newCardsFixture(t, hub, nil)
	f.observed(t)
	f.say(1, conv.RoleUser, "fix the login")
	f.emitter.EmitStatus(conv.StatusChanging)
	f.waits(t, 1, false)
	more, failed := f.flush(t.Context())
	assert.False(t, more || failed)
	require.Len(t, hub.taken(), 1)
	assert.Equal(t, instanceapi.TaskStatusRunning, hub.taken()[0].Status)
	f.flush(t.Context())
	assert.Len(t, hub.taken(), 1, "nothing new")

	f.say(2, conv.RoleAgent, "Fixed "+strings.Repeat("登", 30_000))
	f.emitter.EmitStatus(conv.StatusStable)
	f.waits(t, 1, true)
	f.flush(t.Context())
	f.waits(t, 0, true)
	done := hub.taken()[1]
	assert.Equal(t, instanceapi.TaskStatusCompleted, done.Status)
	assert.True(t, strings.HasPrefix(done.Reply, "Fixed 登"))
	assert.True(t, done.ReplyCut)
	assert.LessOrEqual(t, len(done.Reply), instanceapi.MaxTaskReply)
	require.NotNil(t, done.Cost)
	assert.InDelta(t, 0.5, done.Cost.USD, 1e-9)
}

// The tasks done while the hub was away wait, in the state database too,
// and go once it is back, also from a server that started since; the one
// that ran when it stopped goes as failed.
func TestTaskCardsResent(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "state.db")
	db := openStateDB(t, path)
	hub := &cardHub{joined: true, err: errors.New("no route to host")}
	f := newCardsFixture(t, hub, db)
	f.observed(t)
	f.turn(1, "one", "did one")
	f.clock.Advance(time.Minute)
	f.waits(t, 1, true)
	_, failed := f.flush(t.Context())
	assert.True(t, failed)
	f.waits(t, 1, true)
	f.say(3, conv.RoleUser, "two")
	f.emitter.EmitStatus(conv.StatusChanging)
	require.Eventually(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.waiting) == 2 }, 5*time.Second, time.Millisecond)
	// Another conversation doesn't take them along.
	db.Reset("e2")
	require.NoError(t, db.Close())

	db = openStateDB(t, path)
	hub.set(func(h *cardHub) { h.err, h.status, h.enabled = nil, http.StatusOK, true })
	f = newCardsFixture(t, hub, db)
	f.restore()
	f.waits(t, 2, true)
	f.flush(t.Context())
	f.waits(t, 0, true)
	got := hub.taken()
	require.Len(t, got, 2)
	assert.Equal(t, "did one", got[0].Reply)
	assert.Equal(t, instanceapi.TaskStatusFailed, got[1].Status)
	assert.Contains(t, got[1].Errors, "Tendyard stopped while the task ran")
	require.NoError(t, db.Close())
	left, err := openStateDB(t, path).TaskCards()
	require.NoError(t, err)
	assert.Empty(t, left)
}

// A hub that keeps none, or is too old to, has the instance keep none; it
// is asked again with an empty batch.
func TestTaskCardsOff(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]int{"off": http.StatusOK, "an older hub": http.StatusNoContent} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			hub := &cardHub{joined: true, status: answer}
			f := newCardsFixture(t, hub, nil)
			f.put("1", instanceapi.TaskCard{ID: 1})
			f.flush(t.Context())
			f.waits(t, 0, true)
			f.put("2", instanceapi.TaskCard{ID: 2})
			f.waits(t, 0, true)
			hub.set(func(h *cardHub) { h.status, h.enabled = http.StatusOK, true })
			f.flush(t.Context())
			assert.Empty(t, hub.taken())
			f.put("3", instanceapi.TaskCard{ID: 3})
			f.flush(t.Context())
			assert.Len(t, hub.taken(), 1)
		})
	}
	t.Run("no hub", func(t *testing.T) {
		t.Parallel()
		hub := &cardHub{}
		f := newCardsFixture(t, hub, nil)
		f.put("1", instanceapi.TaskCard{ID: 1})
		f.flush(t.Context())
		f.waits(t, 0, true)
		assert.Zero(t, hub.asked)
	})
}

// What came before the server, and what a resumed session brings, isn't
// sent.
func TestTaskCardsHistory(t *testing.T) {
	t.Parallel()
	hub := &cardHub{joined: true, status: http.StatusOK, enabled: true}
	f := newCardsFixture(t, hub, nil)
	f.observed(t)
	f.turn(1, "here", "done here")
	f.waits(t, 1, true)
	f.flush(t.Context())
	n := len(hub.taken())
	was := f.clock.Now()
	f.clock.Advance(time.Minute)
	f.emitter.Reset()
	f.msgs = []conv.Message{{Id: 0, Role: conv.RoleUser, Message: "here", Time: was}, {Id: 1, Role: conv.RoleAgent, Message: "done here", Time: was}}
	f.emitter.EmitMessages(f.msgs)
	f.clock.Advance(time.Minute)
	f.turn(2, "new", "done new")
	f.waits(t, 1, true)
	f.flush(t.Context())
	got := hub.taken()[n:]
	require.Len(t, got, 1)
	assert.Equal(t, "new", got[0].Prompt)
}

// Many large replies go in batches the hub reads, and only so many wait.
func TestTaskCardsBounds(t *testing.T) {
	t.Parallel()
	hub := &cardHub{joined: true, status: http.StatusOK, enabled: true}
	f := newCardsFixture(t, hub, nil)
	reply := strings.Repeat("<", instanceapi.MaxTaskReply) // six bytes each in JSON
	for i := range 5 {
		now := f.clock.Now().Add(time.Duration(i) * time.Second)
		f.put(taskKey(i, now), instanceapi.TaskCard{ID: i, StartedAt: now, EndedAt: &now, Status: instanceapi.TaskStatusCompleted, Reply: reply})
	}
	more, _ := f.flush(t.Context())
	assert.True(t, more)
	assert.Len(t, hub.taken(), 1)
	for more {
		more, _ = f.flush(t.Context())
	}
	assert.Len(t, hub.taken(), 5)
	for i := range maxWaitingCards + 10 {
		f.put(taskKey(i, f.clock.Now().Add(time.Duration(i))), instanceapi.TaskCard{ID: i, StartedAt: f.clock.Now().Add(time.Duration(i))})
	}
	assert.Len(t, f.waiting, maxWaitingCards)
	assert.NotContains(t, f.waiting, taskKey(0, f.clock.Now()), "the oldest went")
}

// The loop sends a second after a change, and backs off while the hub is
// away.
func TestTaskCardsRun(t *testing.T) {
	t.Parallel()
	hub := &cardHub{joined: true, err: errors.New("away")}
	f := newCardsFixture(t, hub, nil)
	trap := f.clock.Trap().TimerReset("taskcards", "send")
	defer trap.Close()
	go f.run(t.Context())
	now := f.clock.Now()
	f.put("1", instanceapi.TaskCard{ID: 1, StartedAt: now, EndedAt: &now, Status: instanceapi.TaskStatusCompleted})
	next := func() time.Duration {
		call := trap.MustWait(t.Context())
		call.Release()
		return call.Duration
	}
	require.Equal(t, taskCardsGather, next())
	f.clock.Advance(taskCardsGather)
	require.Equal(t, taskCardsRetry, next())
	f.clock.Advance(taskCardsRetry)
	require.Equal(t, 2*taskCardsRetry, next())
	hub.set(func(h *cardHub) { h.err, h.status, h.enabled = nil, http.StatusOK, true })
	f.clock.Advance(2 * taskCardsRetry)
	require.Equal(t, taskCardsAsk, next())
	assert.Len(t, hub.taken(), 1)
}

// A task cut midway, which the restored conversation ends as completed, goes
// as failed with the reply so far; one that ended before the server stopped
// goes as it ended.
func TestTaskCardsCutMidway(t *testing.T) {
	t.Parallel()
	for name, cut := range map[string]bool{"cut": true, "cut after an error": true, "ended before": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "state.db")
			start := quartz.NewMock(t).Now()
			db := openStateDB(t, path)
			db.PutTaskCard(taskKey(1, start), instanceapi.TaskCard{ID: 1, StartedAt: start, Status: instanceapi.TaskStatusRunning, Prompt: "one"})
			require.NoError(t, db.Close())
			f := newCardsFixture(t, &cardHub{joined: true, status: http.StatusOK, enabled: true}, openStateDB(t, path))
			f.clock.Set(start)
			f.say(1, conv.RoleUser, "one")
			f.emitter.EmitStatus(conv.StatusChanging)
			f.clock.Advance(time.Minute)
			f.say(2, conv.RoleAgent, "so far")
			replied := f.clock.Now()
			errs := []string{"Tendyard stopped while the task ran"}
			if name == "cut after an error" {
				f.emitter.EmitError("overloaded", conv.ErrorLevelError)
				errs = append([]string{"overloaded"}, errs...)
			}
			f.clock.Advance(time.Hour)
			f.emitter.EmitStatus(conv.StatusStable)
			f.clock.Advance(time.Minute)
			f.emitter.SendingMessage()
			f.since = replied
			if !cut {
				f.since = f.clock.Now().Add(time.Second)
			}
			f.restore()
			f.waits(t, 1, true)
			got := f.waiting[taskKey(1, start)].card
			assert.Equal(t, "so far", got.Reply)
			if cut {
				assert.Equal(t, instanceapi.TaskStatusFailed, got.Status)
				assert.Equal(t, errs, got.Errors)
				assert.True(t, got.EndedAt.Equal(replied), "the last sign of it")
				return
			}
			assert.Equal(t, instanceapi.TaskStatusCompleted, got.Status)
			assert.Empty(t, got.Errors)
		})
	}
}

// A running task that the conversation loses, cleared or refused, ends; one
// it keeps through a change goes on.
func TestTaskCardsGone(t *testing.T) {
	t.Parallel()
	f := newCardsFixture(t, &cardHub{joined: true, status: http.StatusOK, enabled: true}, nil)
	f.observed(t)
	f.turn(1, "one", "did one")
	f.clock.Advance(time.Minute)
	f.waits(t, 1, true)
	f.flush(t.Context())
	f.say(3, conv.RoleUser, "two")
	f.waits(t, 1, false)
	started := f.clock.Now()
	// The first message goes: the clients read the rest anew.
	f.msgs = f.msgs[1:]
	f.emitter.EmitMessages(f.msgs)
	f.emitter.EmitStatus(conv.StatusChanging)
	f.clock.Advance(time.Minute)
	f.waits(t, 1, false)
	f.emitter.Reset()
	f.waits(t, 1, true)
	got := f.waiting[taskKey(3, started)].card
	assert.Equal(t, instanceapi.TaskStatusFailed, got.Status)
	assert.Equal(t, []string{"The task left the conversation before it ended"}, got.Errors)
}

// Another conversation that comes while a task's cost is read doesn't lend
// it a reply or a cost.
func TestTaskCardsKeepTheirReply(t *testing.T) {
	t.Parallel()
	f := newCardsFixture(t, &cardHub{joined: true, status: http.StatusOK, enabled: true}, nil)
	f.cost = func(time.Time) *instanceapi.TaskCost {
		f.emitter.Reset()
		f.msgs = nil
		f.clock.Advance(time.Second)
		f.say(1, conv.RoleUser, "other")
		f.say(2, conv.RoleAgent, "another session")
		return &instanceapi.TaskCost{USD: 9}
	}
	f.say(1, conv.RoleUser, "one")
	f.emitter.EmitStatus(conv.StatusChanging)
	f.say(2, conv.RoleAgent, "did one")
	running := f.emitter.Tasks()[0]
	f.taskUpdated(running, false)
	ended := f.clock.Now()
	running.Status, running.EndedAt = instanceapi.TaskStatusCompleted, &ended
	f.taskUpdated(running, false)
	got := f.waiting[taskKey(1, running.StartedAt)].card
	assert.Equal(t, "did one", got.Reply)
	assert.Nil(t, got.Cost)
}
