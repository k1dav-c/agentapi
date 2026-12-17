package native

import (
	"context"
	"errors"
	"time"
)

// The supervisor is the one owner of the agent's replacements: whoever
// replaces the agent (the server's restart, switch of sessions, switch of
// providers, update of the agent's CLI; the conversation's own start of an
// agent that exited, recovery after a failed switch of providers, check of
// a login that starts a new agent) begins it through the supervisor, which
// lets one run at a time, counts each once and reports it. It also says
// whether a turn may start now (Gate), from the replacement under way, the
// holds the server put on turns and the agent's own state, so that whatever
// starts a turn or replaces the agent asks one place.
//
// It lives in lib/native, beside the Conversation, because the
// conversation replaces its agent by itself under its own lock: its state
// is guarded by Conversation.mu, so a replacement is begun, and a turn
// gated, in the same step that retires the agent or reads it.

// Why no turn may start, or no replacement begin, now.
var (
	// ErrStopping: AgentAPI stops (Supervisor.Stop, Conversation.Close).
	ErrStopping = errors.New("AgentAPI is stopping")
	// ErrReplacing: a replacement of the agent is under way.
	ErrReplacing = errors.New("the agent is restarting; try again once it is ready")
	// ErrAgentBusy: the agent can't take a turn now (it works, compacts its
	// context, or isn't running).
	ErrAgentBusy = errors.New("the agent can't take a turn now")
	// ErrQueueHeld: a usage limit stop or a failed turn holds the queue.
	ErrQueueHeld = errors.New("a usage limit stop or a failed turn holds the queue")
	// ErrSuperseded: another replacement, or the conversation's Close, took
	// the place of the one that was starting.
	ErrSuperseded = errors.New("another replacement of the agent took its place")
)

// ReplaceReason says why the agent is replaced.
type ReplaceReason string

const (
	// ReasonRestart: a new agent in a new session (BeginRestart).
	ReasonRestart ReplaceReason = "restart"
	// ReasonSwitch: a new agent in another session, or a copy of one
	// (BeginSwitch).
	ReasonSwitch ReplaceReason = "switch"
	// ReasonRelaunch: a new agent on the same session (BeginRelaunch: an
	// update of the agent's CLI).
	ReasonRelaunch ReplaceReason = "relaunch"
	// ReasonProvider: a new agent on another model provider
	// (BeginProviderSwitch).
	ReasonProvider ReplaceReason = "provider"
	// ReasonAccount: a new agent on another account, on the same session
	// (BeginProviderSwitch with an account).
	ReasonAccount ReplaceReason = "account"
	// ReasonAccountLimit: the conversation starts a new agent on the next
	// account after a usage limit stopped a turn (AccountAutoSwitch).
	ReasonAccountLimit ReplaceReason = "account_limit"
	// ReasonRecovery: the conversation starts a new agent on the last
	// known provider after a failed switch (recoverProviderLocked).
	ReasonRecovery ReplaceReason = "recovery"
	// ReasonExit: the conversation starts an agent that exited, or failed
	// to start, again (startAgainLocked).
	ReasonExit ReplaceReason = "exit"
	// ReasonLogin: a check of the login replaces an agent that lost it
	// (RetryLogin).
	ReasonLogin ReplaceReason = "login"
)

// automatic reports whether the conversation makes replacements for r by
// itself. One of the server's may take the place of such a replacement
// under way (a restart while an agent that exited waits to start again);
// the server's own refuse each other.
func (r ReplaceReason) automatic() bool {
	switch r {
	case ReasonExit, ReasonRecovery, ReasonLogin, ReasonAccountLimit:
		return true
	case ReasonRestart, ReasonSwitch, ReasonRelaunch, ReasonProvider, ReasonAccount:
	}
	return false
}

// ReplacementPhase is where a replacement is.
type ReplacementPhase string

const (
	// ReplacementReplacing: the agent was retired, and a new one starts.
	ReplacementReplacing ReplacementPhase = "replacing"
	// ReplacementDone: the new agent accepts turns, or waits for a login.
	ReplacementDone ReplacementPhase = "done"
	// ReplacementFailed: no new agent runs; the next restart starts one.
	ReplacementFailed ReplacementPhase = "failed"
)

// ReplacementEvent is a change of a replacement, which Observer.Replacement
// gets: it began (replacing), then is done or failed. Generation counts
// the replacements, from 1, each once; the events of one share it.
type ReplacementEvent struct {
	Generation uint64
	Phase      ReplacementPhase
	Reason     ReplaceReason
}

// TurnSource is who would start a turn (Gate).
type TurnSource int

const (
	// TurnUser is a message the user sends now (POST /message, a handoff
	// reply), or a replacement of the agent. Neither waits for what holds
	// the queue; whether the agent takes the message is the agent's to say.
	TurnUser TurnSource = iota
	// TurnContinuation is the message that continues a turn a usage limit
	// stopped, or tries a failed turn again, which the queue's hold waits
	// for (Conversation.ContinueIfDue checks the agent and the time).
	TurnContinuation
	// TurnQueued is the head of the queue.
	TurnQueued
)

// HoldLevel is what a hold the server puts on turns keeps from starting.
type HoldLevel int

const (
	// HoldTurns keeps every turn and every replacement of the agent from
	// starting (AgentAPI restarts into a new version).
	HoldTurns HoldLevel = iota
	// HoldQueue keeps the turns AgentAPI starts by itself (the queue, a
	// continuation) from starting (an update waits for the agent to be
	// idle).
	HoldQueue
)

// supervisorHold is a hold the server registered (AddHold).
type supervisorHold struct {
	level HoldLevel
	held  func() error
}

// replacementRecord is one replacement, from its beginning until it is
// done, failed, or another one took its place.
type replacementRecord struct {
	gen    uint64
	reason ReplaceReason
	// launched: the start of its agent began, which ends the replacement
	// by itself (done or failed) unless another one takes its place.
	launched bool
	// end is where it ended: "" while it is under way.
	end replacementEnd
}

type replacementEnd string

const (
	endDone       replacementEnd = "done"
	endFailed     replacementEnd = "failed"
	endSuperseded replacementEnd = "superseded"
	endStopped    replacementEnd = "stopped"
)

// Supervisor owns the replacements of a Conversation's agent (see above).
// Get it with Conversation.Supervisor. Its state is guarded by the
// conversation's mu, so its methods take that lock: call them without
// holding it, as any other method of the conversation.
type Supervisor struct {
	c *Conversation

	// The fields below are guarded by c.mu.
	gen      uint64
	active   *replacementRecord
	launches uint64
	stopping bool
	holds    []supervisorHold
	// changed is closed, and replaced, at every change of a replacement
	// (Changes).
	changed chan struct{}
}

func newSupervisor(c *Conversation) *Supervisor {
	return &Supervisor{c: c, changed: make(chan struct{})}
}

// Supervisor returns the supervisor of the conversation's replacements.
func (c *Conversation) Supervisor() *Supervisor { return c.sup }

// AddHold registers a hold on turns at level: held returns why turns are
// held now, nil when they aren't. Gate and the beginning of a replacement
// (HoldTurns) call it with the conversation's lock held, so it must not
// block or take a lock: read an atomic value. Register holds before the
// conversation starts.
func (s *Supervisor) AddHold(level HoldLevel, held func() error) {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	s.holds = append(s.holds, supervisorHold{level: level, held: held})
}

// heldLocked returns why a hold at level holds turns now, or nil.
func (s *Supervisor) heldLocked(level HoldLevel) error {
	for _, h := range s.holds {
		if h.level != level {
			continue
		}
		if err := h.held(); err != nil {
			return err
		}
	}
	return nil
}

// Gate says why a turn from source may not start now, or nil when it may.
// It is the one place that decides it: whatever starts a turn or replaces
// the agent asks it first. In order:
//
//   - AgentAPI stops (ErrStopping).
//   - A HoldTurns hold: AgentAPI restarts into a new version.
//   - A replacement of the agent is under way (ErrReplacing), whoever
//     began it.
//   - A HoldQueue hold (TurnContinuation, TurnQueued): an update waits for
//     the agent to be idle; a turn AgentAPI starts by itself would keep it
//     waiting.
//   - The agent can't take a turn (ErrAgentBusy), or a usage limit stop or
//     a failed turn holds the queue (ErrQueueHeld) (TurnQueued).
func (s *Supervisor) Gate(source TurnSource, now time.Time) error {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	if s.stopping {
		return ErrStopping
	}
	if err := s.heldLocked(HoldTurns); err != nil {
		return err
	}
	switch {
	case s.active != nil:
		return ErrReplacing
	case source == TurnUser:
		return nil
	}
	if err := s.heldLocked(HoldQueue); err != nil {
		return err
	}
	switch {
	case source == TurnContinuation:
		return nil
	case !s.c.readyLocked():
		return ErrAgentBusy
	case s.c.hold.holdsQueue(now):
		return ErrQueueHeld
	}
	return nil
}

// Refused says why the server can't begin a replacement now, or nil: the
// same check the conversation's Begin methods make. A replacement the
// conversation makes by itself doesn't refuse one: the server's takes its
// place.
func (s *Supervisor) Refused() error {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	return s.refusedLocked(ReasonRestart)
}

func (s *Supervisor) refusedLocked(reason ReplaceReason) error {
	if s.stopping {
		return ErrStopping
	}
	if reason.automatic() {
		return nil
	}
	if err := s.heldLocked(HoldTurns); err != nil {
		return err
	}
	if s.active != nil && !s.active.reason.automatic() {
		return ErrReplacing
	}
	return nil
}

// Replacing reports whether a replacement of the agent is under way.
func (s *Supervisor) Replacing() bool {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	return s.active != nil
}

// Generation is the generation of the latest replacement that began, 0
// before the first.
func (s *Supervisor) Generation() uint64 {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	return s.gen
}

// Launches counts the agents whose start began, the first one's, every
// replacement's and every start again (after an exit, for a login)
// included: an agent launched after something changed on disk (an
// update of its CLI) runs what is there now.
func (s *Supervisor) Launches() uint64 {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	return s.launches
}

// Changes returns a channel that is closed at the next change of a
// replacement: one began, ended, or AgentAPI stops. Take it before
// checking the state, so that no change goes unseen.
func (s *Supervisor) Changes() <-chan struct{} {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	return s.changed
}

// Stop has the supervisor begin no more replacements: AgentAPI stops. A
// replacement under way is left to end with the conversation's Close.
func (s *Supervisor) Stop() {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	if !s.stopping {
		s.stopping = true
		s.notifyLocked()
	}
}

// notifyLocked tells the Changes waiters of a change.
func (s *Supervisor) notifyLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// beginLocked begins a replacement for reason, or returns why it can't
// (refusedLocked). One the conversation makes by itself while another is
// under way goes on as that one (an agent that fails to start again is the
// same replacement); the server's takes the place of one the conversation
// makes by itself.
func (s *Supervisor) beginLocked(reason ReplaceReason) (*replacementRecord, error) {
	if err := s.refusedLocked(reason); err != nil {
		return nil, err
	}
	if s.active != nil {
		if reason.automatic() {
			return s.active, nil
		}
		s.endActiveLocked(endSuperseded)
	}
	s.gen++
	s.active = &replacementRecord{gen: s.gen, reason: reason}
	s.c.cfg.Observer.Replacement(ReplacementEvent{Generation: s.gen, Phase: ReplacementReplacing, Reason: reason})
	s.notifyLocked()
	return s.active, nil
}

// launchingLocked records that the start of an agent begins: the one of
// the replacement under way, if any, which ends by itself from now on.
func (s *Supervisor) launchingLocked() {
	s.launches++
	if s.active != nil {
		s.active.launched = true
	}
}

// endLocked ends the replacement under way, if any: done (the new agent
// accepts turns or waits for a login) or failed.
func (s *Supervisor) endLocked(phase ReplacementPhase) {
	r := s.active
	if r == nil {
		return
	}
	end := endDone
	if phase == ReplacementFailed {
		end = endFailed
	}
	s.endActiveLocked(end)
	s.c.cfg.Observer.Replacement(ReplacementEvent{Generation: r.gen, Phase: phase, Reason: r.reason})
}

// endActiveLocked ends the replacement under way with end, reporting
// nothing: the caller reports what it means.
func (s *Supervisor) endActiveLocked(end replacementEnd) {
	s.active.end = end
	s.active = nil
	s.notifyLocked()
}

// stopLocked ends the replacement under way, without a report (AgentAPI
// stops), and begins no other.
func (s *Supervisor) stopLocked() {
	if s.active != nil {
		s.endActiveLocked(endStopped)
	}
	if !s.stopping {
		s.stopping = true
		s.notifyLocked()
	}
}

// abandon ends r as failed if it is still under way and the start of its
// agent never began: whatever was to start it (a CLI update, Start) failed
// or panicked first.
func (r *Replacement) abandon() {
	c := r.c
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sup.active == r.rec && !r.rec.launched {
		if c.life.phase == phaseReplacing && c.currentLocked(r.attempt) {
			c.life.phase = phaseFailed
		}
		c.sup.endLocked(ReplacementFailed)
	}
}

// Run does the slow part of r, which the caller begun: run (Start when
// nil) stops the old agent, perhaps updates its CLI, and starts the new
// one. If run fails or panics before the new agent's start began, the
// replacement ends as failed; once the start began, it ends with the
// start, which goes on in the background if ctx ends first.
func (r *Replacement) Run(ctx context.Context, run func(context.Context) error) (err error) {
	if run == nil {
		run = r.Start
	}
	defer func() {
		if p := recover(); p != nil {
			r.abandon()
			panic(p)
		}
		if err != nil {
			r.abandon()
		}
	}()
	return run(ctx)
}

// Replace begins a replacement with begin (one of the conversation's Begin
// methods) and runs it (Replacement.Run with Start). The conversation's
// Restart and Switch are Replace with BeginRestart and BeginSwitch; a
// caller that must let go of a lock of its own between the two steps (the
// server's) calls them itself.
func (s *Supervisor) Replace(ctx context.Context, begin func() (*Replacement, error)) error {
	r, err := begin()
	if err != nil {
		return err
	}
	return r.Run(ctx, nil)
}
