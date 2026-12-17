package native

import (
	"errors"
	"fmt"
)

// The lifecycle's insides, for the tests of package native_test.

// LifecyclePhase is the lifecycle's phase.
func (c *Conversation) LifecyclePhase() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.life.phase.String()
}

// LifecycleQuiet reports whether no launch or account lookup runs.
func (c *Conversation) LifecycleQuiet() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.life.effects == 0
}

// CurrentAdapter is the adapter the conversation is on, or nil.
func (c *Conversation) CurrentAdapter() Adapter {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.adapter
}

// CheckLifecycle checks the lifecycle's invariants, which hold whenever
// the lock is free.
func (c *Conversation) CheckLifecycle() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.life
	var errs []error
	fail := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s (attempt %d): "+format, append([]any{l.phase, l.attempt}, args...)...))
	}
	if c.adapter != nil && l.phase != phaseStarting && l.phase != phaseRunning {
		fail("an adapter outside starting and running")
	}
	if l.phase == phaseRunning && c.adapter == nil {
		fail("running without an adapter")
	}
	if l.phase.waiting() != (l.wake != nil) {
		fail("a wait without its timer, or a timer without a wait")
	}
	if l.phase == phaseWaitingLogin && (c.login == nil || c.sup.active != nil) {
		fail("waiting for a login without one, or within a replacement (%v)", c.login)
	}
	if l.phase == phaseReplacing && (c.sup.active == nil || c.sup.active.launched || c.sup.active.reason.automatic()) {
		fail("replacing without the server's replacement")
	}
	if l.phase == phaseRestartDelay && !c.sup.stopping && (c.sup.active == nil || !c.sup.active.reason.automatic()) {
		fail("a restart delay outside its replacement")
	}
	if (c.turnActive || c.compacting) && l.phase != phaseRunning {
		fail("a turn or compaction without a running agent")
	}
	if l.phase == phaseClosed && !c.sup.stopping {
		fail("closed, and the supervisor goes on")
	}
	if l.effects < 0 {
		fail("%d effects", l.effects)
	}
	if c.cfg.Accounts != nil && c.ran && c.settings.Account != c.accountLocked() {
		fail("the settings say account %q, the agent is on %q", c.settings.Account, c.accountLocked())
	}
	return errors.Join(errs...)
}

// CheckCreateLocked checks, from the factory, that an adapter is created
// only for the current attempt while it starts. The conversation's lock is
// held: the factory runs in a transition.
func (c *Conversation) CheckCreateLocked() error {
	if c.life.phase != phaseStarting || c.adapter != nil {
		return fmt.Errorf("an adapter created in %s (attempt %d, adapter %v)", c.life.phase, c.life.attempt, c.adapter != nil)
	}
	return nil
}

// TraceTransitions has seen called for every transition of every
// conversation until the test ends: the event's type, the phases before
// and after.
func TraceTransitions(cleanup func(func()), seen func(c *Conversation, event, from, to string)) {
	hook := func(c *Conversation, ev lifeEvent, from, to phase) {
		seen(c, fmt.Sprintf("%T", ev)[len("native."):], from.String(), to.String())
	}
	stepHook.Store(&hook)
	cleanup(func() { stepHook.Store(nil) })
}
