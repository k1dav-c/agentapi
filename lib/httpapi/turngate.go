package httpapi

import (
	"errors"
	"time"

	"github.com/coder/agentapi/lib/native"
)

// Why no turn may start now (turnGateLocked). errStopping and
// errRestarting are the others; the supervisor decides all but the
// server's own holds.
var (
	errUpdateRestarts = errors.New("AgentAPI restarts into a new version")
	errUpdateWaits    = errors.New("an update waits for the agent to be idle")
	errAgentBusy      = native.ErrAgentBusy
	errQueueHeld      = native.ErrQueueHeld
)

// turnSource is who would start a turn (native.TurnSource).
type turnSource = native.TurnSource

const (
	// turnUser is a message the user sends now (POST /message, a handoff
	// reply), or a replacement of the agent. Neither waits for an update
	// that waits for the agent; whether the agent takes the message is
	// the agent's to say (createNativeMessageLocked).
	turnUser = native.TurnUser
	// turnContinuation is the message that continues a turn a usage limit
	// stopped, or tries a failed turn again.
	turnContinuation = native.TurnContinuation
	// turnQueued is the head of the queue.
	turnQueued = native.TurnQueued
)

// turnGateLocked says why a turn from source may not start now, or nil
// when it may: AgentAPI stops, then what the agent's supervisor says
// (native.Supervisor.Gate), which sees every replacement of the agent,
// whoever made it, and the holds the update modules registered
// (updater.registerHolds, agentCLI.registerHolds): an update that restarts
// AgentAPI (errUpdateRestarts) holds every turn, one that waits for the
// agent to be idle (errUpdateWaits) the turns AgentAPI starts by itself. Whatever starts a turn or replaces the agent asks it first.
//
// Caller holds s.mu, except for turnUser, which needs no lock of the
// server's.
func (s *Server) turnGateLocked(source turnSource, now time.Time) error {
	if s.shutdownCtx.Err() != nil {
		return errStopping
	}
	return s.sup.Gate(source, now)
}

// beginUpdateRestart calls begin under s.mu once the agent is idle, or at
// once when now reports true (updateHost). Idle is the agent's own view,
// not the emitter's: an agent that exited in the middle of a turn has no
// work left, though its last status said it worked.
func (s *Server) beginUpdateRestart(now func() bool, begin func() bool) (began, current bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !now() && (s.turnGateLocked(turnUser, s.clock.Now()) != nil || s.native.Busy()) {
		return false, true
	}
	if !begin() {
		return false, false
	}
	return true, true
}

// agentGateLocked says why the conversation keeps the head of the queue
// from going out now, or nil: the agent can't take a turn
// (errAgentBusy), or a usage limit stop or a failed turn holds the queue
// (errQueueHeld). Caller holds s.mu.
func (s *Server) agentGateLocked(now time.Time) error {
	switch {
	case !s.native.Idle():
		return errAgentBusy
	case s.native.HoldsQueue(now):
		return errQueueHeld
	}
	return nil
}
