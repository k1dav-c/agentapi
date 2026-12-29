package hub

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/instanceapi"
)

// The page follows what the hub's parts keep through the browsers' stream:
// a topic's event says the topic changed, at most once per its interval,
// however often it does. The event of some topics carries what the page
// shows; that of the others only the time, and the page's cards read the
// hub's API again. Each stream follows every topic (follower); the topic's
// goroutine (run) broadcasts at once after a quiet interval, then at most
// once per interval.
//
// newLiveTopics lists the topics. A new one is an entry there, with its
// event's data in hubEvents (events.go) for the schema and a parser in the
// page's hubEventParsers (chat/src/lib/hub.ts).

// changedEvent is the data of an event that only says its topic changed:
// when the hub sent it.
type changedEvent struct {
	Time time.Time `json:"time"`
}

// topic is a kind of change the browsers' streams tell of, coalesced.
type topic struct {
	// name is its event's.
	name string
	// every is the least time between two events of it.
	every time.Duration
	// data is its event's data, as JSON.
	data func() ([]byte, error)
	// hourly topics change with the time alone (today's day, an account
	// turning stale): each hour that begins changes them.
	hourly bool
	// poke takes a change; one value stands for any number of them.
	poke chan struct{}

	mu        sync.Mutex
	followers map[*follower]struct{}
}

func newTopic(name string, every time.Duration, data func() ([]byte, error)) *topic {
	return &topic{name: name, every: every, data: data, poke: make(chan struct{}, 1), followers: map[*follower]struct{}{}}
}

// changed says the topic changed; it never blocks, so it may run under
// another lock.
func (t *topic) changed() {
	select {
	case t.poke <- struct{}{}:
	default:
	}
}

// broadcast tells every follower.
func (t *topic) broadcast() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for f := range t.followers {
		f.tell(t)
	}
}

// run broadcasts the topic's changes until ctx ends: the first at once,
// then at most one per t.every, the changes meanwhile as one.
func (t *topic) run(ctx context.Context, clock quartz.Clock) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.poke:
		}
		t.broadcast()
		timer := clock.NewTimer(t.every, "hub", "live", t.name)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// follower is a stream's view of the topics: those that changed since it
// last looked. Changes of one topic close together are one.
type follower struct {
	// wake gets a value after a topic changed; it holds one.
	wake chan struct{}

	mu  sync.Mutex
	due map[*topic]struct{}
}

func (f *follower) tell(t *topic) {
	f.mu.Lock()
	f.due[t] = struct{}{}
	f.mu.Unlock()
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// take returns the topics that changed, and forgets them.
func (f *follower) take() map[*topic]struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	due := f.due
	f.due = map[*topic]struct{}{}
	return due
}

// liveTopics are the topics of the browsers' stream, in the order of their
// first events.
type liveTopics []*topic

// newLiveTopics makes h's topics and has h's parts tell them of their
// changes.
func (h *Hub) newLiveTopics() liveTopics {
	changed := func() ([]byte, error) { return json.Marshal(changedEvent{Time: h.clock.Now()}) }
	limits := newTopic("limits", 10*time.Second, changed)
	usage := newTopic("usage", 30*time.Second, changed)
	activity := newTopic("activity", time.Minute, changed)
	for _, t := range []*topic{limits, usage, activity} {
		t.hourly = true
	}
	h.limits.Notify(limits.changed)
	h.activity.Notify(activity.changed)
	// The Activity card and the year in review read the usage history.
	h.usage.Notify(func() { usage.changed(); activity.changed() })

	// The drift itself.
	drift := newTopic("drift", 30*time.Second, h.drift.JSON)
	h.drift.Notify(drift.changed)

	// New figures, or the switch.
	insights := newTopic("insights", 30*time.Second, func() ([]byte, error) { return json.Marshal(h.insights.State(h.clock.Now())) })
	h.insights.Notify(insights.changed)

	// A task card changed, their switch, or an instance's run that may have
	// cut a task off: a running task's card says so once its instance's run
	// is over (instanceGone). Its interval is short: someone may be watching
	// a task end.
	tasks := newTopic("tasks", 2*time.Second, func() ([]byte, error) { return json.Marshal(h.tasks.State(h.clock.Now())) })
	h.tasks.Notify(tasks.changed)
	h.store.onChange(func(c change) {
		stopped := func(i Instance) bool { return i.Connection == instanceapi.ConnectionStopped }
		if c.kind == changeRemoved || c.kind == changeInstance && c.before != nil &&
			(stopped(*c.before) != stopped(c.instance) || c.before.ServerID != c.instance.ServerID) {
			tasks.changed()
		}
	})

	// The login tokens with a last day; someone just saved one.
	logins := newTopic("logins", 2*time.Second, func() ([]byte, error) { return json.Marshal(h.logins.State()) })
	h.logins.Notify(logins.changed)

	return liveTopics{limits, usage, activity, drift, insights, tasks, logins}
}

// follow returns a follower of every topic, and cancel, which ends it.
func (l liveTopics) follow() (*follower, func()) {
	f := &follower{wake: make(chan struct{}, 1), due: map[*topic]struct{}{}}
	for _, t := range l {
		t.mu.Lock()
		t.followers[f] = struct{}{}
		t.mu.Unlock()
	}
	return f, func() {
		for _, t := range l {
			t.mu.Lock()
			delete(t.followers, f)
			t.mu.Unlock()
		}
	}
}

// run runs each topic until ctx ends.
func (l liveTopics) run(ctx context.Context, wg *sync.WaitGroup, clock quartz.Clock) {
	for _, t := range l {
		wg.Go(func() { t.run(ctx, clock) })
	}
}

// hourBegan tells the hourly topics of an hour that began.
func (l liveTopics) hourBegan() {
	for _, t := range l {
		if t.hourly {
			t.changed()
		}
	}
}
