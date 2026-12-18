package hub

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/coder/agentapi/lib/hub/activity"
	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/instanceapi"
)

// The store is a state machine: a change of it records typed changes
// (change) under its lock, and hands them to its subscribers after it
// unlocks, in the order they happened. What a change sets off elsewhere,
// the activity, the dispatch's sightings, the browsers' streams and the
// push notifier, happens in a subscriber, which may call back into the
// store: the store's lock isn't held then.

// changeKind is what a change tells of.
type changeKind int

const (
	// changeInstance: an instance came (before is nil) or changed.
	changeInstance changeKind = iota + 1
	// changeRemoved: the store forgot instance.
	changeRemoved
	// changeSettings: the settings changed (settings, all of them).
	changeSettings
	// changeWork: a span of work of who, from start to end, ended.
	changeWork
	// changeSpend: a summary of who has another spend (spend), with a
	// scope; its hours may be none.
	changeSpend
)

// change is a change of the store, of the kind kind, with what that kind
// has. A subscriber must not change what it shares with the store (the
// instances' summaries and spans).
type change struct {
	kind changeKind
	// seq numbers the store's changes from 1, in order.
	seq uint64
	// at is the store's clock when it happened.
	at time.Time
	// instance is the instance as it is after the change (changeInstance),
	// or as it was (changeRemoved); before, for changeInstance, as it was
	// before, nil when it came.
	instance Instance
	before   *Instance
	// worked says the instance's work log changed, which the browsers see
	// (its work time); shown that its pin moved or its work time did in
	// whole minutes (refreshWork): either way the browsers hear of it.
	worked, shown bool
	// readAt is the URL at which the change read the instance's summary
	// (applySummary), for the dispatch; empty for a change that didn't.
	readAt   string
	settings hubSettings
	// who, start and end are changeWork's; who and spend changeSpend's.
	// subject is who as the usage history has it.
	who        activity.Who
	subject    usage.Subject
	start, end time.Time
	spend      *instanceapi.SummarySpend
}

// visible says whether the browsers would see the change: an instance that
// came or went, a change of what they show of it, or of the settings.
// Worked out after the store unlocks, since it marshals the instance twice.
func (c change) visible() bool {
	switch c.kind {
	case changeInstance:
		return c.before == nil || c.worked || c.shown || !bytes.Equal(c.before.seen(), c.instance.seen())
	case changeRemoved, changeSettings:
		return true
	case changeWork, changeSpend:
		return false
	}
	return false
}

// storeEvent is a change the browsers see, as the store's channel
// subscribers (subscribe) get it: of the kind Kind, with what that kind has.
type storeEvent struct {
	Kind     storeEventKind
	Instance Instance
	Removed  string
	Settings hubSettings
	// Data, for eventInstance, is Instance as the browser gets it
	// (Instance.sent at the change), marshalled once for every stream.
	Data json.RawMessage
}

// storeEventKind is what a storeEvent tells of.
type storeEventKind int

const (
	// eventInstance: an instance changed or came (Instance).
	eventInstance storeEventKind = iota + 1
	// eventRemoved: the store forgot an instance (Removed, its ID).
	eventRemoved
	// eventSettings: the settings changed (Settings, all of them).
	eventSettings
)

// emitLocked records c, to hand to the subscribers once the store
// unlocks. Caller holds s.mu.
func (s *store) emitLocked(c change) {
	s.seq++
	c.seq = s.seq
	if c.at.IsZero() {
		c.at = s.clock.Now()
	}
	s.queue = append(s.queue, c)
}

// unlockAndDeliver unlocks s.mu and hands the changes recorded meanwhile to
// the subscribers, in order. While one goroutine hands them over, another
// (or a subscriber that changes the store) only adds to the queue, which
// the first one empties before it stops: no change is handed over twice or
// out of turn, and none waits for the next change. Caller holds s.mu.
func (s *store) unlockAndDeliver() {
	if s.delivering {
		s.mu.Unlock()
		return
	}
	s.delivering = true
	for len(s.queue) > 0 {
		batch := s.queue
		s.queue = nil
		subscribers := s.subscribers
		s.mu.Unlock()
		for _, c := range batch {
			s.deliver(c, subscribers)
		}
		s.mu.Lock()
	}
	s.delivering = false
	s.mu.Unlock()
}

// deliver hands c to the subscribers, and those of its changes the browsers
// see to the channel subscribers.
func (s *store) deliver(c change, subscribers []func(change)) {
	for _, subscriber := range subscribers {
		subscriber(c)
	}
	if !c.visible() {
		return
	}
	var event storeEvent
	switch c.kind {
	case changeInstance:
		sent := c.instance.sent(c.at)
		s.sentWork(c.instance.ID, sent.Work.minutes())
		event = storeEvent{Kind: eventInstance, Instance: c.instance}
	case changeRemoved:
		event = storeEvent{Kind: eventRemoved, Removed: c.instance.ID}
	case changeSettings:
		event = storeEvent{Kind: eventSettings, Settings: c.settings.clone()}
	case changeWork, changeSpend:
		return
	}
	s.chMu.Lock()
	defer s.chMu.Unlock()
	if event.Kind == eventInstance && len(s.subs) > 0 {
		event.Data, _ = json.Marshal(event.Instance.sent(c.at))
	}
	for ch, since := range s.subs {
		if c.seq <= since {
			// The instances it got at first had it already.
			continue
		}
		select {
		case ch <- event:
		default:
			// It fell behind: dropped, and it reconnects.
			delete(s.subs, ch)
			close(ch)
		}
	}
}

// sentWork records the work time the browsers last heard of for the
// instance id, for refreshWork.
func (s *store) sentWork(id string, minutes workMinutes) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i, ok := s.instances[id]; ok {
		i.workSent = minutes
	}
}

// onChange adds a subscriber that gets every change of the store, in
// order, after the store unlocks. It runs on the goroutine of a change of
// the store, so it must be quick: one that waits (a lookup, a request)
// hands its work to a goroutine of its own.
func (s *store) onChange(subscriber func(change)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.subscribers = append(s.subscribers[:len(s.subscribers):len(s.subscribers)], subscriber)
}
