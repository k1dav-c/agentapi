package httpapi

import (
	"context"
	"time"

	"github.com/coder/quartz"
	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/drift"
)

// driftInterval is the least time between two changes of the summary's
// drift: a record the agent sends with every message counts each time,
// and the summary goes to every client that watches it.
const driftInterval = 30 * time.Second

// driftReporter puts the protocol drift the collector keeps in the
// summary: a new key at once, more counts of known ones at most every
// driftInterval.
type driftReporter struct {
	collector *drift.Collector
	emitter   *convstate.EventEmitter
	clock     quartz.Clock
}

// refresh puts the drift in the summary now.
func (r *driftReporter) refresh() {
	if r.collector != nil {
		r.emitter.SetDrift(r.collector.Entries())
	}
}

// start puts the drift in the summary whenever it changes, at most every
// driftInterval, until ctx ends.
func (r *driftReporter) start(ctx context.Context) {
	if r.collector == nil {
		return
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-r.collector.Changed():
			}
			r.refresh()
			timer := r.clock.NewTimer(driftInterval, "drift")
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
}

// DriftBody is the body of GET /drift.
type DriftBody struct {
	Drift []agentstate.DriftEntry `json:"drift" nullable:"false" doc:"What the agent's CLI sent, or its session logs held, that AgentAPI doesn't understand since it started, by agent, CLI version, kind and key; empty without any. It keeps the 64 keys seen last."`
}

// DriftResponse is the response of GET /drift.
type DriftResponse struct {
	Body DriftBody
}

func (s *Server) registerDriftRoutes() {
	huma.Get(s.api, "/drift", func(context.Context, *struct{}) (*DriftResponse, error) {
		entries := s.drift.collector.Entries()
		if entries == nil {
			entries = []agentstate.DriftEntry{}
		}
		return &DriftResponse{Body: DriftBody{Drift: entries}}, nil
	}, func(o *huma.Operation) {
		o.Summary = "Get the protocol drift"
		o.Description = "Returns what the agent's CLI sent, or its session logs held, that AgentAPI doesn't " +
			"understand since it started: record types, notifications and methods the adapter doesn't know, " +
			"fields of another type, records it can't decode, and session log records its parser doesn't know. " +
			"Each says the agent, the CLI's version, a short key, how often and when it was first and last seen. " +
			"It is a sign that the CLI changed its protocol. The summary's drift has the same."
	})
}
