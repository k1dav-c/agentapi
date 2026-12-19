package hub

import (
	"github.com/coder/agentapi/lib/hub/limits"
	"github.com/coder/agentapi/lib/instanceapi"
)

// followLimits has the usage limits (lib/hub/limits) take the store's
// changes from now on: each instance's summary as it comes, and the
// instances it forgets. The instances the store has now count at once.
func followLimits(l *limits.Limits, s *store) {
	now := s.clock.Now()
	for _, i := range s.list() {
		l.Observe(i.WebhookInstance, i.Connection == instanceapi.ConnectionConnected, i.Summary, now)
	}
	s.onChange(func(c change) {
		switch c.kind {
		case changeInstance:
			l.Observe(c.instance.WebhookInstance, c.instance.Connection == instanceapi.ConnectionConnected, c.instance.Summary, c.at)
		case changeRemoved:
			l.Forget(c.instance.ID)
		case changeSettings, changeWork, changeSpend:
		}
	})
}
