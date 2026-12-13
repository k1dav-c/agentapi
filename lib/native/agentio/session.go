package agentio

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/procutil"
	"github.com/coder/agentapi/lib/transcript"
)

// SessionConfig configures a Session.
type SessionConfig struct {
	// Name names the agent in log messages ("Pi"); Short in errors and
	// the Writer ("pi").
	Name  string
	Short string
	// Logger is the adapter's logger.
	Logger *slog.Logger
	// Clock is the clock of the process, the snapshots and the interrupt.
	Clock quartz.Clock
	// Start starts the agent process.
	Start procutil.StartFunc
	// Mu is the adapter's lock. It guards the Session's state too: whether
	// the agent started or exited and the turn change together with the
	// adapter's own state (its requests, its prompts).
	Mu *sync.Mutex
	// Exited is the error of an operation after the agent exited.
	Exited error
	// InterruptTimeout is how long an interrupted turn waits for the agent
	// to end it; SnapshotInterval the shortest time between two snapshots
	// of a message that streams.
	InterruptTimeout time.Duration
	SnapshotInterval time.Duration
	// Hooks are the adapter's side of the loop and of Close.
	Hooks SessionHooks
}

// SessionHooks are what a Session leaves to the adapter's protocol.
type SessionHooks struct {
	// Line handles a line of the agent's output, on the loop.
	Line func(line []byte)
	// NextWake, if set, is another time the loop has to act without
	// output (Pi's wait for agent_settled); Wake, if set, runs at every
	// wake after the snapshots and the interrupt deadline.
	NextWake func() time.Time
	Wake     func()
	// EndInterrupted ends the interrupted turn the agent didn't end within
	// the interrupt timeout, on the loop.
	EndInterrupted func()
	// ExitLocked runs under the lock once the agent's output ended, as
	// the Session marks it exited: it drops what waits on the agent's
	// answer (approvals, dialogs, commands), so nothing can answer them.
	// Exited runs on the loop after it, before the snapshots held back
	// are sent: it fails the calls waiting for responses and finishes the
	// messages of the running turn. The turn isn't reported ended: the
	// conversation ends it when Wait returns, and reports the exit.
	ExitLocked func()
	Exited     func()
	// Busy, if set, reports under the lock whether the agent works
	// without a turn (Pi's run an extension started), which Close
	// interrupts too.
	Busy func() bool
	// CloseTurn runs under the lock when Close finds the agent busy, with
	// the turn marked interrupted. It takes what it needs under the lock
	// and returns what interrupts the agent without it: that returns a
	// channel closed once the turn ended (see Host.Close), or nil.
	CloseTurn func() func(ctx context.Context) <-chan struct{}
}

// Session is the skeleton of an adapter whose agent runs one turn at a
// time over one process: Pi and Antigravity CLI. It owns the Host and the
// Writer, whether the agent started and exited (Ready), the turn
// bookkeeping (Turn), the loop with its snapshot throttle and interrupt
// deadline, the handling of the end of the agent's output, and Close,
// which interrupts a running turn first. The adapter keeps its protocol
// and plugs it in with SessionHooks.
type Session struct {
	// Host runs the agent; tests change its graces before Close.
	Host *Host
	// Writer writes the agent's stdin once Launch started it.
	Writer *Writer
	// InterruptTimeout is the config's; tests change it before Launch.
	InterruptTimeout time.Duration
	// LineHandled, if set, is called after each line is handled (tests).
	LineHandled func()

	cfg SessionConfig
	log *slog.Logger
	// ctx ends once Close is called; work the adapter starts on its own,
	// such as a quota read, stops with it.
	ctx    context.Context
	cancel context.CancelFunc

	// Under cfg.Mu.
	started bool
	exited  bool
	// Turn runs from the turn's start until it ended. Use it under the
	// adapter's lock.
	Turn TurnGate

	// Loop state, set by Launch before the loop runs; only the loop uses
	// it after.
	sink      native.Sink
	throttle  *Throttle[string]
	interrupt InterruptDeadline
}

// NewSession returns a Session for cfg.
func NewSession(cfg SessionConfig) *Session {
	s := &Session{
		Writer:           NewWriter(cfg.Short),
		InterruptTimeout: cfg.InterruptTimeout,
		cfg:              cfg,
		log:              cfg.Logger,
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.Host = NewHost(HostConfig{
		Name:   cfg.Name,
		Logger: cfg.Logger,
		Clock:  cfg.Clock,
		Start:  cfg.Start,
		Writer: s.Writer,
	})
	return s
}

// Launch starts the agent for cmd and runs the loop on its output, which
// reports to sink. See Host.Launch.
func (s *Session) Launch(cmd procutil.Command, sink native.Sink) error {
	// Before the loop runs, which owns them from then on.
	s.sink = sink
	s.throttle = NewThrottle[string](s.cfg.Clock, s.cfg.SnapshotInterval)
	s.interrupt = NewInterruptDeadline(s.cfg.Clock, s.InterruptTimeout)
	_, err := s.Host.Launch(cmd, Loop{Line: s.line, NextWake: s.nextWake, Wake: s.wake, Ended: s.ended})
	return err
}

// StartError stops the agent, which didn't open its session, and says
// why. When it exited, its exit error and stderr say why.
func (s *Session) StartError(err error) error {
	return s.Host.StartError(fmt.Errorf("%s didn't open its session: %w", s.cfg.Short, err))
}

// MarkStarted records that Start completed: Ready lets operations through.
func (s *Session) MarkStarted() {
	s.cfg.Mu.Lock()
	s.started = true
	s.cfg.Mu.Unlock()
}

// Ready returns an error until Start has completed, and after the agent
// exited.
func (s *Session) Ready() error {
	s.cfg.Mu.Lock()
	defer s.cfg.Mu.Unlock()
	if s.exited {
		return s.cfg.Exited
	}
	if !s.started {
		return native.ErrNotStarted
	}
	return nil
}

// StartedLocked reports whether Start completed; ExitedLocked whether the
// agent's output ended. The caller holds the lock.
func (s *Session) StartedLocked() bool { return s.started }

// ExitedLocked: see StartedLocked.
func (s *Session) ExitedLocked() bool { return s.exited }

// TurnActive reports whether a turn runs.
func (s *Session) TurnActive() bool {
	s.cfg.Mu.Lock()
	defer s.cfg.Mu.Unlock()
	return s.Turn.Active()
}

// CurrentTurn reports whether turn is the one running.
func (s *Session) CurrentTurn(turn int) bool {
	s.cfg.Mu.Lock()
	defer s.cfg.Mu.Unlock()
	return s.Turn.Current(turn)
}

// Context ends once Close is called.
func (s *Session) Context() context.Context {
	return s.ctx
}

// Post runs fn on the loop, unless the loop has stopped.
func (s *Session) Post(fn func()) {
	_ = s.Host.Post(context.Background(), fn)
}

// RunOnLoop runs fn on the loop and waits for it. It returns false if the
// loop stopped without running it.
func (s *Session) RunOnLoop(fn func()) bool {
	return s.Host.RunOnLoop(fn)
}

// Sink is the sink Launch got. Loop only.
func (s *Session) Sink() native.Sink {
	return s.sink
}

// InterruptDeadline is the wait for the agent to end an interrupted turn.
// Loop only.
func (s *Session) InterruptDeadline() *InterruptDeadline {
	return &s.interrupt
}

// Throttle holds back the snapshots of messages that stream. Loop only.
func (s *Session) Throttle() *Throttle[string] {
	return s.throttle
}

// EmitThrottled sends message id, which is still changing, at most once
// per interval; its latest state is sent when the interval ends (see
// wake). build makes the message when it is sent, so a fast stream isn't
// copied for every change; it returns false while there is nothing to
// show. Loop only.
func (s *Session) EmitThrottled(id string, build func() (transcript.RichMessage, bool)) {
	if msg, ok := s.throttle.Changed(id, build); ok {
		s.sink.RichMessage(msg)
	}
}

// FlushThrottled sends the states that waited for the end of their
// interval: those whose interval is over, or all of them with force. Loop
// only.
func (s *Session) FlushThrottled(force bool) {
	for _, msg := range s.throttle.Flush(force) {
		s.sink.RichMessage(msg)
	}
}

// EmitFinal sends the final state of a message, dropping any snapshot
// still waiting. Loop only.
func (s *Session) EmitFinal(msg transcript.RichMessage) {
	s.throttle.Forget(msg.MessageID)
	s.sink.RichMessage(msg)
}

// Wait returns when the agent has exited and the loop handled its output
// (see Host).
func (s *Session) Wait() error {
	return s.Host.Wait()
}

// Close stops the agent: it interrupts a running turn, so the session log
// doesn't end in a tool call without result, closes stdin, which ends the
// agent, then sends SIGTERM and SIGKILL to the process group if it doesn't
// exit (see Host.Close). It ends Context first.
func (s *Session) Close() {
	s.cancel()
	s.Host.Close(s.interruptForClose)
}

// interruptForClose interrupts the agent if it is busy and returns a
// channel closed once the turn ended, or nil.
func (s *Session) interruptForClose(ctx context.Context) <-chan struct{} {
	s.cfg.Mu.Lock()
	busy := (s.Turn.Active() || s.cfg.Hooks.Busy != nil && s.cfg.Hooks.Busy()) && !s.exited
	var interrupt func(context.Context) <-chan struct{}
	if busy {
		s.Turn.MarkInterrupted()
		interrupt = s.cfg.Hooks.CloseTurn()
	}
	s.cfg.Mu.Unlock()
	if interrupt == nil {
		return nil
	}
	return interrupt(ctx)
}

// line handles a line of the agent's output on the loop.
func (s *Session) line(line []byte) {
	s.cfg.Hooks.Line(line)
	if s.LineHandled != nil {
		s.LineHandled()
	}
}

// nextWake returns when the loop has to act without output: to send a
// snapshot the throttle held back, to end an interrupted turn the agent
// didn't end, or what the adapter's NextWake says.
func (s *Session) nextWake() time.Time {
	var extra time.Time
	if s.cfg.Hooks.NextWake != nil {
		extra = s.cfg.Hooks.NextWake()
	}
	return Earliest(s.throttle.Next(), s.interrupt.Next(), extra)
}

// wake sends the snapshots the throttle held back, ends an interrupted
// turn the agent didn't end in time, then runs the adapter's Wake.
func (s *Session) wake() {
	s.FlushThrottled(false)
	if s.interrupt.Due() {
		s.interrupt.Stop()
		s.log.Warn(s.cfg.Name + " didn't end the interrupted turn; ending it here")
		s.cfg.Hooks.EndInterrupted()
	}
	if s.cfg.Hooks.Wake != nil {
		s.cfg.Hooks.Wake()
	}
}

// ended handles the end of the agent's output (see SessionHooks.ExitLocked)
// and sends the snapshots held back.
func (s *Session) ended() {
	s.cfg.Mu.Lock()
	s.exited = true
	if s.cfg.Hooks.ExitLocked != nil {
		s.cfg.Hooks.ExitLocked()
	}
	s.cfg.Mu.Unlock()
	if s.cfg.Hooks.Exited != nil {
		s.cfg.Hooks.Exited()
	}
	s.FlushThrottled(true)
	s.log.Info(s.cfg.Name + " closed its output")
}
