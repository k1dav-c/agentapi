package hub

import (
	"context"
	"sync"
	"time"

	"github.com/coder/quartz"
)

// The Usage page's cards read what they show from the hub's API (the
// limits, the usage history, the activity) and follow its changes through
// the browsers' stream: a topic's event says the topic changed, at most
// once per its interval, however often it does, and the cards read it again.
// The drift event carries the drift itself. Each browser's stream gets a
// topic's events through subscribe; the topic's goroutine (run) broadcasts
// at once after a quiet interval, then at most once per interval.

const (
	// limitsEvery, usageEvery, activityEvery and driftEvery are the least
	// time between two events of each topic.
	limitsEvery   = 10 * time.Second
	usageEvery    = 30 * time.Second
	activityEvery = time.Minute
	driftEvery    = 30 * time.Second
	insightsEvery = 30 * time.Second
	// tasksEvery is short: someone may be watching a task end.
	tasksEvery = 2 * time.Second
	// loginsEvery is too: someone just saved a token.
	loginsEvery = 2 * time.Second
)

// changedEvent is the data of a topic's event: when the hub sent it.
type changedEvent struct {
	Time time.Time `json:"time"`
}

// topic is a kind of change the browsers' streams tell of, coalesced.
type topic struct {
	every time.Duration
	// poke takes a change; one value stands for any number of them.
	poke chan struct{}

	mu   sync.Mutex
	subs map[chan struct{}]struct{}
}

func newTopic(every time.Duration) *topic {
	return &topic{every: every, poke: make(chan struct{}, 1), subs: map[chan struct{}]struct{}{}}
}

// changed says the topic changed; it never blocks, so it may run under
// another lock.
func (t *topic) changed() {
	select {
	case t.poke <- struct{}{}:
	default:
	}
}

// subscribe returns a channel that gets a value after the topic changed,
// and cancel, which ends the subscription. Changes close together come as
// one: the channel holds one value.
func (t *topic) subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	t.mu.Lock()
	t.subs[ch] = struct{}{}
	t.mu.Unlock()
	return ch, func() {
		t.mu.Lock()
		delete(t.subs, ch)
		t.mu.Unlock()
	}
}

// broadcast tells every subscriber.
func (t *topic) broadcast() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for ch := range t.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// run broadcasts the topic's changes until ctx ends: the first at once,
// then at most one per t.every, the changes meanwhile as one.
func (t *topic) run(ctx context.Context, clock quartz.Clock, name string) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.poke:
		}
		t.broadcast()
		timer := clock.NewTimer(t.every, "hub", "live", name)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// liveTopics are the topics of the browsers' stream.
type liveTopics struct {
	limits, usage, activity, drift *topic
	// insights says the insights changed: new figures, or the switch.
	insights *topic
	// tasks says a task card changed, their switch, or an instance's run
	// that may have cut a task off.
	tasks *topic
	// logins says a login token changed.
	logins *topic
}

func newLiveTopics() liveTopics {
	return liveTopics{limits: newTopic(limitsEvery), usage: newTopic(usageEvery), activity: newTopic(activityEvery), drift: newTopic(driftEvery), insights: newTopic(insightsEvery), tasks: newTopic(tasksEvery), logins: newTopic(loginsEvery)}
}

// run runs each topic until ctx ends.
func (l liveTopics) run(ctx context.Context, wg *sync.WaitGroup, clock quartz.Clock) {
	for name, t := range map[string]*topic{"limits": l.limits, "usage": l.usage, "activity": l.activity, "drift": l.drift, "insights": l.insights, "tasks": l.tasks, "logins": l.logins} {
		wg.Go(func() { t.run(ctx, clock, name) })
	}
}

// timeChanged tells the topics whose answers change with the time alone
// (today's day, an account turning stale) of an hour that began.
func (l liveTopics) timeChanged() {
	l.limits.changed()
	l.usage.changed()
	l.activity.changed()
}
