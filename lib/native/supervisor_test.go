package native_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/nativetest"
)

func replacing(gen uint64, reason native.ReplaceReason) native.ReplacementEvent {
	return native.ReplacementEvent{Generation: gen, Phase: native.ReplacementReplacing, Reason: reason}
}

func replaced(gen uint64, phase native.ReplacementPhase, reason native.ReplaceReason) native.ReplacementEvent {
	return native.ReplacementEvent{Generation: gen, Phase: phase, Reason: reason}
}

// An agent that exited and failed to start once more is one replacement,
// under way from the exit until an agent runs again.
func TestSupervisorCountsAStartAgainOnce(t *testing.T) {
	var failNext atomic.Bool
	c, factory, rec := start(t, func(a *nativetest.Adapter) {
		if failNext.CompareAndSwap(true, false) {
			a.StartErr = errors.New("boom")
		}
	}, native.Config{Policy: native.Policy{RestartDelays: []time.Duration{20 * time.Millisecond, 20 * time.Millisecond}}})
	sup := c.Supervisor()
	launches := sup.Launches()
	assert.False(t, sup.Replacing())

	failNext.Store(true)
	factory.Last().Exit(errors.New("exit status 1"))
	require.Eventually(t, func() bool { return len(rec.get().replacements) > 0 }, 5*time.Second, time.Millisecond)
	require.Eventually(t, func() bool { return !sup.Replacing() }, 5*time.Second, time.Millisecond)
	assert.True(t, c.Idle())
	assert.Equal(t, uint64(1), sup.Generation())
	assert.Equal(t, launches+2, sup.Launches(), "the failed start and the one that worked")
	assert.Equal(t, []native.ReplacementEvent{
		replacing(1, native.ReasonExit), replaced(1, native.ReplacementDone, native.ReasonExit),
	}, rec.get().replacements)
}

// Once the conversation gives up starting the agent, the replacement
// failed.
func TestSupervisorReportsAGiveUp(t *testing.T) {
	c, factory, rec := start(t, nil, native.Config{Policy: native.Policy{RestartDelays: []time.Duration{}}})
	factory.Last().Exit(errors.New("exit status 1"))
	require.Eventually(t, func() bool { return len(rec.get().replacements) == 2 }, 5*time.Second, time.Millisecond)
	assert.False(t, c.Supervisor().Replacing())
	assert.Equal(t, []native.ReplacementEvent{
		replacing(1, native.ReasonExit), replaced(1, native.ReplacementFailed, native.ReasonExit),
	}, rec.get().replacements)
}

// The server's replacements refuse each other, but take the place of one
// the conversation makes by itself.
func TestSupervisorSerializesReplacements(t *testing.T) {
	c, factory, rec := start(t, nil, native.Config{Policy: native.Policy{RestartDelays: []time.Duration{time.Hour}}})
	sup := c.Supervisor()
	factory.Last().Exit(errors.New("exit status 1"))
	require.Eventually(t, sup.Replacing, 5*time.Second, time.Millisecond, "the wait before the agent starts again is part of it")
	require.NoError(t, sup.Refused(), "an agent that waits to start again can be restarted")

	r, err := c.BeginRestart(nil)
	require.NoError(t, err)
	assert.ErrorIs(t, sup.Refused(), native.ErrReplacing)
	_, err = c.BeginRelaunch()
	assert.ErrorIs(t, err, native.ErrReplacing)
	require.NoError(t, r.Start(context.Background()))
	assert.False(t, sup.Replacing())
	assert.Len(t, factory.Adapters(), 2, "the wait was cut short")
	assert.Equal(t, []native.ReplacementEvent{
		replacing(1, native.ReasonExit),
		replacing(2, native.ReasonRestart), replaced(2, native.ReplacementDone, native.ReasonRestart),
	}, rec.get().replacements)
}

// A replacement whose slow part fails before the new agent's start began
// failed; a panic too.
func TestSupervisorRunFailsBeforeTheStart(t *testing.T) {
	c, _, rec := start(t, nil, native.Config{})
	sup := c.Supervisor()
	boom := errors.New("boom")
	r, err := c.BeginRelaunch()
	require.NoError(t, err)
	assert.ErrorIs(t, r.Run(context.Background(), func(context.Context) error { return boom }), boom)
	assert.False(t, sup.Replacing())

	r, err = c.BeginRelaunch()
	require.NoError(t, err)
	func() {
		defer func() { assert.Equal(t, "boom", recover()) }()
		_ = r.Run(context.Background(), func(context.Context) error { panic("boom") })
	}()
	assert.False(t, sup.Replacing())
	assert.Equal(t, []native.ReplacementEvent{
		replacing(1, native.ReasonRelaunch), replaced(1, native.ReplacementFailed, native.ReasonRelaunch),
		replacing(2, native.ReasonRelaunch), replaced(2, native.ReplacementFailed, native.ReasonRelaunch),
	}, rec.get().replacements)
	require.NoError(t, c.Restart(context.Background()), "the next restart starts an agent")
}

// The gate decides in order: AgentAPI stops, a hold on turns, a
// replacement, a hold on the queue, then the agent.
func TestSupervisorGate(t *testing.T) {
	c, _, _ := start(t, nil, native.Config{})
	sup := c.Supervisor()
	var turns, queue atomic.Bool
	errTurns, errQueue := errors.New("turns held"), errors.New("queue held")
	sup.AddHold(native.HoldTurns, func() error {
		if turns.Load() {
			return errTurns
		}
		return nil
	})
	sup.AddHold(native.HoldQueue, func() error {
		if queue.Load() {
			return errQueue
		}
		return nil
	})
	now := time.Now()
	for _, source := range []native.TurnSource{native.TurnUser, native.TurnContinuation, native.TurnQueued} {
		assert.NoError(t, sup.Gate(source, now))
	}

	queue.Store(true)
	assert.NoError(t, sup.Gate(native.TurnUser, now))
	assert.ErrorIs(t, sup.Gate(native.TurnContinuation, now), errQueue)
	assert.ErrorIs(t, sup.Gate(native.TurnQueued, now), errQueue)
	assert.NoError(t, sup.Refused())

	r, err := c.BeginRelaunch()
	require.NoError(t, err)
	assert.ErrorIs(t, sup.Gate(native.TurnUser, now), native.ErrReplacing)
	turns.Store(true)
	assert.ErrorIs(t, sup.Gate(native.TurnUser, now), errTurns)
	assert.ErrorIs(t, sup.Refused(), errTurns)
	turns.Store(false)
	queue.Store(false)
	require.NoError(t, r.Start(context.Background()))

	require.NoError(t, c.StartTurn(context.Background(), native.Input{Text: "one"}))
	assert.NoError(t, sup.Gate(native.TurnUser, now))
	assert.ErrorIs(t, sup.Gate(native.TurnQueued, now), native.ErrAgentBusy)

	changes := sup.Changes()
	sup.Stop()
	<-changes
	assert.ErrorIs(t, sup.Gate(native.TurnUser, now), native.ErrStopping)
	_, err = c.BeginRestart(nil)
	assert.ErrorIs(t, err, native.ErrStopping)
}
