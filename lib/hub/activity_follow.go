package hub

import (
	"time"

	"github.com/coder/agentapi/lib/hub/activity"
)

// The activity (lib/hub/activity) takes the store's changes through these:
// the spans of work that end and the spend hours the summaries list, and
// the work the store's instances are at as of a request.

// recordActivity is the store's subscriber that keeps the activity: the
// spans of work that ended and the spend hours the summaries list.
func recordActivity(a *activity.Activity, c change) {
	switch c.kind {
	case changeWork:
		a.AddWork(c.who, c.start, c.end, c.at)
	case changeSpend:
		a.SetSpend(c.spend.Scope, c.who, c.spend.Hours, c.at)
	case changeInstance, changeRemoved, changeSettings:
	}
}

// followActivity has the activity take the store's changes from now on, and the
// work the instances' logs have that it didn't count.
func followActivity(a *activity.Activity, s *store) {
	now := s.clock.Now()
	s.workLogs(func(who activity.Who, start, end time.Time) { a.AddWork(who, start, end, now) })
	s.onChange(func(c change) { recordActivity(a, c) })
}

// ongoingWork is the hub's clock now and since when each instance at work
// works. A span that ends meanwhile is counted up to where it ended once:
// the activity counts each instance's work from where it stopped.
func (s *store) ongoingWork() (time.Time, map[string]time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ongoing := map[string]time.Time{}
	for id, i := range s.instances {
		if !i.work.since.IsZero() {
			ongoing[id] = i.work.since
		}
	}
	return s.clock.Now(), ongoing
}

// whoOf is who i is to the activity.
func whoOf(i *Instance) activity.Who {
	return activity.WhoOf(i.ID, i.Name, i.AgentType)
}
