package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/danielgtaylor/huma/v2"

	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/provider"
	"github.com/coder/agentapi/lib/sessions"
)

// sessionListLimit is how many sessions GET /sessions lists.
const sessionListLimit = 100

// SessionInfo is one of the agent's sessions and what it spent.
type SessionInfo struct {
	sessions.SessionSummary
	Cost sessions.SessionCost `json:"cost" doc:"What the session spent, its subagents included, at the model providers' list prices (API-equivalent cost). A call a fork copied counts in the session it copied it from."`
}

// SessionsResponse lists the agent's sessions in the working directory.
type SessionsResponse struct {
	Body struct {
		Sessions []SessionInfo `json:"sessions" nullable:"false" doc:"The agent's sessions in the working directory, the latest first."`
		// Current is empty before the agent opened a session.
		Current string `json:"current,omitempty" doc:"The id of the session the agent has open, if it opened one."`
		// TotalCost covers every session of the directory, also those past
		// the list's limit.
		TotalCost sessions.SessionCost `json:"total_cost" doc:"What all the agent's sessions in the working directory spent, each call counted once, with its hours for totals by day, week or month."`
	}
}

// CostResponse is what the session the agent has open spent.
type CostResponse struct {
	Body struct {
		// SessionID is empty before the agent opened a session.
		AgentSessionID string               `json:"agent_session_id,omitempty" doc:"The agent's own session it has open."`
		Cost           sessions.SessionCost `json:"cost" doc:"What the session spent, its subagents included (API-equivalent cost)."`
		Calls          []sessions.ModelCall `json:"calls" nullable:"false" doc:"Its model calls, the earliest first, for what each task spent: a task's calls are those made from its message on. With from, the calls after the first from only."`
		From           int                  `json:"from" doc:"The index of the first call in calls: the request's from when the calls before it are the ones the client has (digest), else 0, and calls holds them all."`
		TotalCalls     int                  `json:"total_calls" doc:"How many model calls the session made."`
		Digest         string               `json:"digest" doc:"Identifies all the calls; send it, with total_calls as from, to get only the calls made since."`
	}
}

// CostRequest asks what the session spent, all its calls or the ones a
// client doesn't have yet.
type CostRequest struct {
	From   int    `query:"from" minimum:"0" doc:"How many of the calls the client has: with their digest, only the calls after them are sent."`
	Digest string `query:"digest" doc:"The digest the client got with those calls."`
}

// ResumeSessionRequest asks to open one of the agent's sessions.
type ResumeSessionRequest struct {
	ID   string `path:"id" doc:"The session's id, from GET /sessions."`
	Body struct {
		Fork bool `json:"fork,omitempty" doc:"Open a copy of the session, under a new id, and leave the session itself as it is."`
	}
}

// sessionAPI lists the agent's sessions and what they spent, read from
// its session logs (store, nil for an agent whose logs AgentAPI doesn't
// read), with the names providers has for their providers; sessionRef is
// the session the agent has open. Opening another one replaces the
// conversation: that is the server's (resumeSession).
type sessionAPI struct {
	store      *sessions.Store
	providers  *provider.Source
	sessionRef func() string
	// scope is the sessions' spend scope (spendScope), worked out once.
	scope func() string
}

// requireSessionHistory fails for a server whose agent's sessions can't be
// listed: Claude Code's, Codex's and Pi's only.
func (a *sessionAPI) requireSessionHistory() error {
	if a.store == nil {
		return huma.Error400BadRequest("this agent's sessions can't be listed")
	}
	return nil
}

// listSessions handles GET /sessions, without s.mu: it only reads the
// agent's session logs.
func (a *sessionAPI) listSessions(_ context.Context, _ *struct{}) (*SessionsResponse, error) {
	list, err := a.store.List(sessionListLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to list the sessions: %w", err)
	}
	costs, err := a.store.Costs()
	if err != nil {
		return nil, fmt.Errorf("failed to read what the sessions spent: %w", err)
	}
	resp := &SessionsResponse{}
	resp.Body.Sessions = make([]SessionInfo, 0, len(list))
	for _, session := range list {
		resp.Body.Sessions = append(resp.Body.Sessions, SessionInfo{SessionSummary: session, Cost: a.namedCost(costs.Cost(session.ID))})
	}
	resp.Body.Current = a.sessionRef()
	resp.Body.TotalCost = a.namedCost(costs.Total)
	return resp, nil
}

// getCost handles GET /cost: what the session the agent has open spent,
// call by call. A client that has the first calls (from, with their
// digest) gets the ones after them only: a long session has thousands,
// and a chat reads them again while a turn runs. Without s.mu: it only
// reads the agent's session logs.
func (a *sessionAPI) getCost(_ context.Context, input *CostRequest) (*CostResponse, error) {
	resp := &CostResponse{}
	resp.Body.AgentSessionID = a.sessionRef()
	calls := []sessions.ModelCall{}
	if resp.Body.AgentSessionID != "" {
		costs, err := a.store.Costs()
		if err != nil {
			return nil, fmt.Errorf("failed to read what the session spent: %w", err)
		}
		if found := costs.Sessions[resp.Body.AgentSessionID]; found != nil {
			calls = found
		}
	}
	resp.Body.Cost = a.namedCost(sessions.CostOf(calls))
	resp.Body.TotalCalls = len(calls)
	resp.Body.Digest = sessions.CallsDigest(calls)
	resp.Body.Calls = calls
	// The client's calls are still the first ones (another session, or a
	// call counted again, changes them): it gets the rest.
	if input.From > 0 && input.From <= len(calls) && input.Digest != "" && sessions.CallsDigest(calls[:input.From]) == input.Digest {
		resp.Body.From = input.From
		resp.Body.Calls = calls[input.From:]
	}
	return resp, nil
}

// namedCost is cost with the names of its providers, as the server's
// providers have them now.
func (a *sessionAPI) namedCost(cost sessions.SessionCost) sessions.SessionCost {
	return cost.WithProviderNames(func(id string) string {
		if p, ok := a.providers.Lookup(id); ok {
			return p.Name
		}
		return ""
	})
}

// resumeSession replaces the agent with one that opens another of its
// sessions, or a copy of one, and the conversation with that session's.
// The session's log is read, and its images stored, before s.mu is taken:
// a long session takes a while.
func (s *Server) resumeSession(_ context.Context, input *ResumeSessionRequest) (*InterruptResponse, error) {
	if !sessions.ValidID(input.ID) {
		// It names the session's log: another file's name never reaches
		// the file system.
		return nil, huma.Error400BadRequest(sessions.ErrInvalidID.Error())
	}
	if input.ID == s.native.SessionRef() && !input.Body.Fork {
		return okResponse(), nil
	}
	history, err := s.sessions.ReadHistory(input.ID)
	if errors.Is(err, sessions.ErrSessionNotFound) {
		return nil, huma.Error404NotFound("the agent has no such session in this directory")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the session: %w", err)
	}
	for i := range history.Rich {
		s.storeRichImages(&history.Rich[i])
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.restartRefusedLocked(); err != nil {
		return nil, huma.Error409Conflict(err.Error())
	}
	// The check that no turn runs and the retirement of the agent are one
	// step, before anything is cleared: a refused switch leaves the
	// conversation as it was.
	replacement, err := s.native.BeginSwitch(native.Resume{Ref: input.ID, Fork: input.Body.Fork}, history.Messages, func() {
		// The conversation, its queue and its requests are the old
		// session's.
		s.forgetConversationLocked()
	})
	switch {
	case errors.Is(err, native.ErrTurnActive):
		return nil, huma.Error409Conflict("the agent is working on a turn or compacting its context; interrupt it or wait until it is done")
	case errors.Is(refusal(err), errStopping), errors.Is(err, errRestarting):
		return nil, huma.Error409Conflict(refusal(err).Error())
	case err != nil:
		return nil, fmt.Errorf("failed to open the session: %w", err)
	}
	// BeginSwitch emitted the session's messages, and with them its tasks:
	// each rich message now goes to the task it belongs to. Loaded before
	// them, as until 5.17, none had a task, and the chat showed the prompts
	// alone.
	s.emitter.LoadRichMessages(history.Rich)
	switch err := s.runReplacementLocked(replacement, nil, func() {
		if !input.Body.Fork {
			// A copy is named by the agent, if at all.
			s.emitter.SetSessionName(history.Title)
		}
	}); {
	case errors.Is(err, errStopping):
		return nil, huma.Error409Conflict(err.Error())
	case err != nil:
		return nil, huma.Error500InternalServerError(fmt.Sprintf("failed to open the session: %v", err))
	}
	return okResponse(), nil
}

// SessionRef is the agent's session the conversation is in, which
// resumes it; empty before the agent opened one.
func (s *Server) SessionRef() string {
	return s.native.SessionRef()
}

// resumeCarriedSession is the conversation of the session ref, which the
// agent resumes: the session it had open before a restart in place
// without a state database (ServerConfig.ResumeSession). Its messages are
// read from the session's log, as resumeSession reads them, and reported
// through emitter. A session whose log history (nil for an agent without
// session logs) can't read isn't resumed: the agent starts a new session,
// with a warning, rather than one that fails to start again and again.
func resumeCarriedSession(ref string, history *sessions.Store, emitter *convstate.EventEmitter, uploads *uploadStore, logger *slog.Logger) restoredState {
	if history == nil {
		logger.Warn("The agent's session can't be resumed after the restart in place: its sessions can't be read; it starts a new one", "session", ref)
		return restoredState{}
	}
	read, err := history.ReadHistory(ref)
	if err != nil {
		logger.Warn("The agent's session can't be resumed after the restart in place; it starts a new one", "session", ref, "error", err)
		emitter.EmitError(fmt.Sprintf("AgentAPI restarted and couldn't resume the agent's session %s (%v); the agent starts a new session.", ref, err), conv.ErrorLevelWarning)
		return restoredState{}
	}
	for i := range read.Rich {
		uploads.storeRichImages(&read.Rich[i], logger)
	}
	emitter.SetSessionRef(ref)
	emitter.SetSessionName(read.Title)
	emitter.EmitMessages(read.Messages)
	emitter.LoadRichMessages(read.Rich)
	logger.Info("Resuming the agent's session after the restart in place", "session", ref, "messages", len(read.Messages))
	return restoredState{messages: read.Messages, resumeRef: ref}
}

func (s *Server) registerSessionRoutes() {
	a := &sessionAPI{store: s.sessions, providers: s.providers.source, sessionRef: s.native.SessionRef}
	a.scope = sync.OnceValue(func() string { return spendScope(a.store) })
	huma.Get(s.api, "/sessions", guard(a.requireSessionHistory, a.listSessions), func(o *huma.Operation) {
		o.Tags = []string{"Sessions"}
		o.Summary = "List the agent's sessions"
		o.Description = "Lists the sessions the agent had in the working directory, read from its session logs (Claude Code's projects directory, Codex's sessions, Pi's session directory), the latest first, with the one it has open. Sessions in which the user sent nothing are left out. Claude Code, Codex and Pi only."
		o.Errors = []int{400}
	})
	huma.Get(s.api, "/cost", guard(a.requireSessionHistory, a.getCost), func(o *huma.Operation) {
		o.Tags = []string{"Sessions"}
		o.Summary = "What the session spent"
		o.Description = "Returns what the session the agent has open spent, its subagents included, and its model calls one by one, read from the agent's logs: the tokens of each call priced at the model providers' list prices (the API-equivalent cost, which a subscription doesn't charge), or at Pi's own prices for Pi. A model without a known price counts its tokens and no cost; --prices adds prices. For Claude Code, the tokens it counted but didn't log call by call (compacting the context) come as unitemized calls, priced as any call. Claude Code, Codex and Pi only."
		o.Errors = []int{400}
	})
	huma.Get(s.api, "/spend/history", guard(a.requireSessionHistory, a.spendHistory), func(o *huma.Operation) {
		o.Tags = []string{"Sessions"}
		o.Summary = "What the sessions spent each day"
		o.Description = "Returns what the agent's sessions in the working directory spent each UTC day with calls, as far back as their logs go (Claude Code prunes its logs after 30 days by default) and `days` asks, by AgentAPI model provider and model: the API-equivalent cost at list prices and the tokens, as the summary's spend counts them, with the same `scope`. With `before`, only the calls made in the hours before it: a hub reads the days before the first hour it recorded from the summary. Claude Code, Codex and Pi only."
		o.Errors = []int{400}
	})
	huma.Post(s.api, "/sessions/{id}/resume", guard(a.requireSessionHistory, s.resumeSession), func(o *huma.Operation) {
		o.Tags = []string{"Sessions"}
		o.Summary = "Open another session"
		o.Description = "Restarts the agent on one of its sessions from GET /sessions, or with `fork` on a copy of it under a new id, and replaces the conversation with that session's, read from its log. The queue and the open requests are cleared, as on a restart. Claude Code, Codex and Pi only; returns 404 for a session the agent has no log of here, and 409 while the agent works on a turn or compacts its context (nothing changes then) or another restart is under way."
		o.Errors = []int{400, 404, 409}
	})
}
