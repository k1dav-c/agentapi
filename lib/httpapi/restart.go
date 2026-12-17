package httpapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/native"
)

type DeleteMessagesResponse struct {
	Body struct {
		Restarted bool `json:"restarted" doc:"Whether the agent process was restarted."`
	}
}

// restartTimeout bounds a restart: updating the agent CLI (up to 3
// minutes) and starting the new agent.
const restartTimeout = 5 * time.Minute

// agentCtx bounds a call that changes the agent's state (a message, an
// answer, a setting, a restart). It ends with the server, not with the
// request: a client that goes away mid-call, such as a reloaded tab, must
// not cut an answer, a restart or a CLI update short.
func (s *Server) agentCtx(timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(s.shutdownCtx, timeout)
}

// errStopping is returned for a restart asked for while AgentAPI stops.
var errStopping = native.ErrStopping

// errRestarting is returned for a restart asked for while another one is
// under way.
var errRestarting = native.ErrReplacing

// deleteMessages clears all conversation state (messages, rich messages,
// requests, timeline, errors, the queue) and restarts the agent in a new
// session.
func (s *Server) deleteMessages(_ context.Context, _ *struct{}) (*DeleteMessagesResponse, error) {
	// Serialize process replacement with message and handoff reply delivery.
	s.mu.Lock()
	defer s.mu.Unlock()
	switch err := s.restartLocked(); {
	case errors.Is(err, errRestarting), errors.Is(err, errStopping):
		return nil, huma.Error409Conflict(err.Error())
	case err != nil:
		return nil, huma.Error500InternalServerError(fmt.Sprintf("agent restart failed: %v", err))
	}

	response := &DeleteMessagesResponse{}
	response.Body.Restarted = true
	return response, nil
}

// forgetConversationLocked clears what the server keeps of the
// conversation: the emitter's state (messages, rich messages, requests,
// timeline, errors) and the queue, whose IDs go on counting. It leaves the
// conversation itself alone, so the native conversation can have it run
// while it replaces its agent. The uploads only the old conversation
// referred to are removed soon after. Caller holds s.mu.
func (s *Server) forgetConversationLocked() {
	s.emitter.Reset()
	s.queue.Clear()
	s.pruner.request()
}

// restartRefusedLocked returns why the agent can't be replaced now, or
// nil: AgentAPI stops (or restarts for an update), or another replacement
// the server began is under way (native.Supervisor.Refused). The
// conversation's Begin methods check it again as they begin. Caller holds
// s.mu.
func (s *Server) restartRefusedLocked() error {
	if s.shutdownCtx.Err() != nil {
		return errStopping
	}
	return refusal(s.sup.Refused())
}

// refusal is the supervisor's refusal of a replacement as the server
// answers it: AgentAPI restarting into a new version is AgentAPI
// stopping, as Stop closes the agent.
func refusal(err error) error {
	if errors.Is(err, errUpdateRestarts) {
		return errStopping
	}
	return err
}

// restartLocked replaces the agent with a new one, in a new session: the
// conversation starts over. Caller holds s.mu, which is released while the
// agent restarts (see runReplacementLocked).
func (s *Server) restartLocked() error {
	if err := s.restartRefusedLocked(); err != nil {
		return err
	}
	r, run, err := s.beginRestart()
	if err != nil {
		return refusal(err)
	}
	return s.runReplacementLocked(r, run, nil)
}

// beginRestart begins a new agent in a new session, which starts after the
// agent CLI was updated when the server can, and returns the replacement
// with what does its slow part. The old agent is retired before the
// conversation is cleared, so nothing it still reports lands in the new
// one, which starts empty. Caller holds s.mu.
func (s *Server) beginRestart() (*native.Replacement, func(context.Context) error, error) {
	// The supervisor reports the lifecycle as restarting once the old
	// agent is retired, before the reset.
	replacement, err := s.native.BeginRestart(s.forgetConversationLocked)
	if err != nil {
		return nil, nil, err
	}
	return replacement, func(ctx context.Context) error {
		if s.agentCLI.updatesOnRestart() {
			// The update can take minutes: the old agent stops first, so
			// it doesn't go on working meanwhile.
			replacement.CloseOld()
			// The new agent is the latest release.
			s.agentCLI.updateBeforeRestart(ctx)
		}
		// The conversation reports the new agent's status itself.
		return replacement.Start(ctx)
	}, nil
}

// runReplacementLocked does what is left of a replacement of the agent
// that began with s.mu held (see runReplacement), without s.mu, which the
// caller has again when it returns; done, if set, completes the
// replacement once it succeeded, with s.mu held. Meanwhile the supervisor
// says the agent restarts: messages wait in the queue, which sends
// nothing, and other replacements are refused, so nothing gets in
// between; requests that don't take s.mu (GET /status, /handoff, /queue)
// answer, and Stop can cancel the restart.
func (s *Server) runReplacementLocked(r *native.Replacement, run func(context.Context) error, done func()) error {
	err := s.unlocked(func() error { return s.runReplacement(r, run) })
	if err != nil {
		return err
	}
	if done != nil {
		done()
	}
	return nil
}

// runReplacement does the slow part of r: run (r.Start when nil) stops the
// old agent, updates its CLI if the server does, and starts the new one,
// which can take minutes. The supervisor reports how it ended (the
// lifecycle: ready again, or failed). It returns errStopping when Stop cut
// it short, whether or not the new agent started in time.
func (s *Server) runReplacement(r *native.Replacement, run func(context.Context) error) error {
	ctx, cancel := s.agentCtx(restartTimeout)
	defer cancel()
	err := r.Run(ctx, run)
	if s.shutdownCtx.Err() != nil {
		return errStopping
	}
	return err
}

// unlocked runs f without s.mu, which the caller holds, and has the caller
// hold it again when f returns, or panics: its deferred Unlock must find
// s.mu locked.
func (s *Server) unlocked(f func() error) error {
	s.mu.Unlock()
	defer s.mu.Lock()
	return f()
}

// launches counts the agents launched (relaunchHost).
func (s *Server) launches() uint64 {
	return s.sup.Launches()
}

// relaunchForAgentUpdate restarts the agent on its session for an update
// of its CLI once the agent is idle, or at once when now reports true
// (relaunchHost): advance says restarting, and messages wait in the queue
// meanwhile (runReplacementLocked). It reports whether it is done, with
// the error it ended with: the restart's, errAgentReplaced,
// errRunCancelled or errStopping.
func (s *Server) relaunchForAgentUpdate(now func() bool, launches uint64, advance func(instanceapi.AgentUpdateState) bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shutdownCtx.Err() != nil {
		return true, errStopping
	}
	switch {
	case s.sup.Replacing():
		// Whoever replaces the agent now launches the new CLI: the
		// update waits for it rather than restarting the agent again.
		return false, nil
	case s.sup.Launches() != launches:
		return true, errAgentReplaced
	}
	switch err := s.restartRefusedLocked(); {
	case errors.Is(err, errStopping):
		return true, err
	case err != nil:
		return false, nil
	}
	if !now() && s.native.Busy() {
		return false, nil
	}
	if !advance(instanceapi.AgentUpdateStateRestarting) {
		return true, errRunCancelled
	}
	s.logger.Info("Restarting the agent on its session into the updated CLI")
	replacement, err := s.native.BeginRelaunch()
	if err != nil {
		// The supervisor's refusal: AgentAPI stops, or another
		// replacement began first, which the next check waits for.
		if err = refusal(err); errors.Is(err, errStopping) {
			return true, err
		}
		advance(instanceapi.AgentUpdateStateWaiting)
		return false, nil
	}
	// The update ran already: not the restart's own (beginRestart).
	if err := s.runReplacementLocked(replacement, nil, nil); err != nil {
		if errors.Is(err, errStopping) {
			return true, err
		}
		return true, fmt.Errorf("the agent failed to restart: %w", err)
	}
	return true, nil
}
