package hub

import (
	"github.com/coder/agentapi/lib/hub/fleetdrift"
)

// followDrift has the drift record take what the instances' summaries
// report of their protocol drift, from the store's instances now and their
// changes.
func followDrift(d *fleetdrift.Drift, s *store) {
	now := s.clock.Now()
	for _, i := range s.list() {
		if i.Summary != nil {
			d.Observe(i.ID, i.ServerID, i.Summary.Drift, now)
		}
	}
	s.onChange(func(c change) {
		switch c.kind {
		case changeInstance:
			if c.instance.Summary != nil {
				d.Observe(c.instance.ID, c.instance.ServerID, c.instance.Summary.Drift, c.at)
			}
		case changeRemoved:
			d.Forget(c.instance.ID)
		case changeSettings, changeWork, changeSpend:
		}
	})
}
