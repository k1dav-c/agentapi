package httpapi

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/instanceapi"
)

// SummaryResponse is the body of GET /summary.
type SummaryResponse struct {
	Body instanceapi.SummaryBody
}

// summaryAPI serves the summary a client that watches many AgentAPIs
// shows of this one; refresh brings what isn't kept up to date by events
// (the providers' health, the drift) up to date first.
type summaryAPI struct {
	emitter *convstate.EventEmitter
	refresh func()
}

func (a *summaryAPI) getSummary(_ context.Context, _ *struct{}) (*SummaryResponse, error) {
	a.refresh()
	return &SummaryResponse{Body: a.emitter.Summary()}, nil
}

func (a *summaryAPI) markSeen(_ context.Context, _ *struct{}) (*SummaryResponse, error) {
	a.refresh()
	return &SummaryResponse{Body: a.emitter.MarkSeen()}, nil
}

func (s *Server) registerSummaryRoutes() {
	a := &summaryAPI{emitter: s.emitter, refresh: func() {
		s.providers.refreshHealth()
		s.drift.refresh()
	}}
	huma.Post(s.api, "/tasks/seen", a.markSeen, func(o *huma.Operation) {
		o.Summary = "Mark the tasks seen"
		o.Description = "Records that a client showed the conversation to the user now, so the tasks that ended " +
			"until now are read: the summary's unread is false until a task ends again. Every client of this " +
			"AgentAPI shares it: the chat calls it while it shows the conversation, and summary clients get " +
			"summary_update. Returns the summary."
	})
	huma.Get(s.api, "/summary", a.getSummary, func(o *huma.Operation) {
		o.Summary = "Get a summary of the agent"
		o.Description = "Returns what a client that watches many AgentAPIs shows of one in a single response: " +
			"who it is (instance), whether the agent works or waits, why it waits for the user (attention), " +
			"a title, the latest task, what waits (requests, queued messages) and the usage limits. " +
			"GET /events?only=summary sends summary_update whenever it changes, and no other events."
	})
}
