package native

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/agentstate"
)

// These tests drive the transition function (transitionLocked) directly:
// no effect runs, so each test sees the phase and the effects one event
// leads to.

// stubAdapter is the least an Adapter needs; the transitions only store it.
type stubAdapter struct{ closed bool }

func (*stubAdapter) Start(context.Context, Sink) error                          { return nil }
func (*stubAdapter) StartTurn(context.Context, Input) error                     { return nil }
func (*stubAdapter) Steer(context.Context, Input) error                         { return nil }
func (*stubAdapter) Interrupt(context.Context) error                            { return nil }
func (*stubAdapter) Respond(context.Context, string, agentstate.Response) error { return nil }
func (*stubAdapter) Capabilities() agentstate.Capabilities {
	return agentstate.Capabilities{Resume: true}
}
func (*stubAdapter) Wait() error    { select {} }
func (a *stubAdapter) Close() error { a.closed = true; return nil }

// machine is a conversation whose factory counts what it created.
type machine struct {
	*Conversation
	created int
}

func newMachine(t *testing.T, policy Policy) *machine {
	t.Helper()
	m := &machine{}
	m.Conversation = NewConversation(Config{
		Policy: policy,
		Factory: func(Resume) (Adapter, error) {
			m.created++
			return &stubAdapter{}, nil
		},
	})
	return m
}

func (m *machine) on(ev lifeEvent) stepOut {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.transitionLocked(ev)
}

func (m *machine) phase() phase {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.life.phase
}

func (m *machine) attempt() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.life.attempt
}

// launchOf returns the one launch among fx.
func launchOf(t *testing.T, fx []effect) fxLaunch {
	t.Helper()
	require.Len(t, fx, 1)
	l, ok := fx[0].(fxLaunch)
	require.True(t, ok, "%T is not a launch", fx[0])
	return l
}

// timerOf returns the one timer among fx.
func timerOf(t *testing.T, fx []effect) fxTimer {
	t.Helper()
	require.Len(t, fx, 1)
	timer, ok := fx[0].(fxTimer)
	require.True(t, ok, "%T is not a timer", fx[0])
	return timer
}

// running brings m to running on its current attempt, and returns the
// adapter.
func (m *machine) running(t *testing.T) Adapter {
	t.Helper()
	out := m.on(evCreate{attempt: m.attempt()})
	require.NotNil(t, out.adapter)
	m.on(evStarted{attempt: m.attempt(), adapter: out.adapter})
	require.Equal(t, phaseRunning, m.phase())
	return out.adapter
}

func TestMachineStartLaunchesOnce(t *testing.T) {
	m := newMachine(t, Policy{})
	l := launchOf(t, m.on(evStart{ctx: context.Background()}).fx)
	assert.Equal(t, 0, l.attempt)
	assert.Equal(t, phaseStarting, m.phase())
	assert.True(t, m.life.retry, "a failed first start is made again")
	assert.Empty(t, m.on(evStart{ctx: context.Background()}).fx, "a second Start changes nothing")
}

func TestMachineCreatesTheAdapterOnlyForTheCurrentAttempt(t *testing.T) {
	m := newMachine(t, Policy{})
	m.on(evStart{ctx: context.Background()})
	assert.Nil(t, m.on(evCreate{attempt: 7}).adapter)
	assert.Zero(t, m.created, "no adapter for a stale attempt")
	out := m.on(evCreate{attempt: 0})
	require.NotNil(t, out.adapter)
	assert.Equal(t, 1, m.created)
	assert.Same(t, out.adapter, m.adapter)

	// Once the attempt runs, creating again is stale too.
	m.on(evStarted{attempt: 0, adapter: out.adapter})
	assert.Nil(t, m.on(evCreate{attempt: 0}).adapter)
	assert.Equal(t, 1, m.created)
}

func TestMachineFailedStartWaitsTheRestartDelay(t *testing.T) {
	m := newMachine(t, Policy{RestartDelays: []time.Duration{time.Second}})
	m.on(evStart{ctx: context.Background()})
	m.on(evCreate{attempt: 0})
	boom := errors.New("boom")
	out := m.on(evStartFailed{attempt: 0, err: boom})
	assert.ErrorIs(t, out.err, boom)
	assert.Equal(t, phaseRestartDelay, m.phase())
	assert.Nil(t, m.adapter)
	timer := timerOf(t, out.fx)
	assert.Equal(t, 1, timer.attempt, "the wait is the next attempt's")
	assert.Equal(t, time.Second, timer.delay)
	assert.Equal(t, "restart", timer.tag)

	// A stale timer, or a failure of the old attempt, changes nothing.
	assert.Empty(t, m.on(evTimer{attempt: 0}).fx)
	assert.Empty(t, m.on(evStartFailed{attempt: 0, err: boom}).fx)
	assert.Equal(t, phaseRestartDelay, m.phase())

	l := launchOf(t, m.on(evTimer{attempt: 1}).fx)
	assert.Equal(t, 1, l.attempt)
	assert.Equal(t, phaseStarting, m.phase())
	// The timer fired once: firing it again finds the attempt starting.
	assert.Empty(t, m.on(evTimer{attempt: 1}).fx)

	// The delays are used up: no agent runs until a replacement.
	m.on(evCreate{attempt: 1})
	out = m.on(evStartFailed{attempt: 1, err: boom})
	assert.Empty(t, out.fx)
	assert.Equal(t, phaseFailed, m.phase())
}

func TestMachineStartWithoutALoginWaitsForIt(t *testing.T) {
	m := newMachine(t, Policy{})
	m.on(evStart{ctx: context.Background()})
	m.on(evCreate{attempt: 0})
	login := &LoginRequiredError{Login: agentstate.LoginRequired{Agent: "Codex", Command: "codex login"}}
	out := m.on(evStartFailed{attempt: 0, err: login})
	assert.NoError(t, out.err, "a missing login isn't a failed start")
	assert.Equal(t, phaseWaitingLogin, m.phase())
	assert.NotNil(t, m.login)
	assert.Equal(t, "loginRetry", timerOf(t, out.fx).tag)

	m.on(evTimer{attempt: 1})
	assert.Equal(t, phaseStarting, m.phase())
	assert.True(t, m.life.loginCheck, "the start checks for the login")
}

func TestMachineExitOfTheRunningAgent(t *testing.T) {
	m := newMachine(t, Policy{})
	m.on(evStart{ctx: context.Background()})
	m.running(t)
	assert.False(t, m.on(evExited{attempt: 3}).taken, "a replaced adapter's exit is expected")
	assert.Equal(t, phaseRunning, m.phase())

	out := m.on(evExited{attempt: 0, startedAt: time.Now()})
	assert.True(t, out.taken)
	assert.Equal(t, phaseRestartDelay, m.phase())
	assert.Equal(t, 1, timerOf(t, out.fx).attempt)
	assert.Nil(t, m.adapter)
}

func TestMachineLaunchOfASupersededReplacementStartsNothing(t *testing.T) {
	m := newMachine(t, Policy{})
	m.on(evStart{ctx: context.Background()})
	m.running(t)
	first, err := m.BeginRelaunch()
	require.NoError(t, err)
	assert.Equal(t, phaseReplacing, m.phase())
	require.NoError(t, m.Close())

	done := make(chan error, 1)
	assert.Empty(t, m.on(evLaunch{r: first, done: done}).fx)
	assert.NoError(t, <-done)
	assert.Equal(t, phaseClosed, m.phase())
}

func TestMachineRetryLogin(t *testing.T) {
	m := newMachine(t, Policy{})
	assert.ErrorIs(t, m.on(evRetryLogin{}).err, ErrNoLoginRequired)
	m.on(evStart{ctx: context.Background()})
	m.on(evCreate{attempt: 0})
	out := m.on(evStartFailed{attempt: 0, err: &LoginRequiredError{}})
	wake := timerOf(t, out.fx).wake

	// While it waits: the attempt starts now, and the timer's wait ends.
	l := launchOf(t, m.on(evRetryLogin{}).fx)
	assert.Equal(t, 1, l.attempt)
	assert.Equal(t, phaseStarting, m.phase())
	select {
	case <-wake:
	default:
		t.Fatal("the timer still waits")
	}
	// While it starts: that start is the check.
	assert.Empty(t, m.on(evRetryLogin{}).fx)

	// The agent lost its login while it ran: a new one replaces it.
	old := m.running(t)
	m.login = &agentstate.LoginRequired{Agent: "Codex"}
	l = launchOf(t, m.on(evRetryLogin{}).fx)
	assert.Equal(t, 2, l.attempt)
	assert.Same(t, old, l.old, "the launch closes the old agent first")
	assert.Equal(t, ReasonLogin, m.sup.active.reason)
}

func TestMachineRecoverOnlyWhenIdle(t *testing.T) {
	m := newMachine(t, Policy{})
	m.on(evStart{ctx: context.Background()})
	m.running(t)
	assert.Empty(t, m.on(evRecover{}).fx, "the provider is known")
	m.prov.unsafe = true
	m.turnActive = true
	assert.Empty(t, m.on(evRecover{}).fx, "a turn runs")
	m.turnActive = false
	l := launchOf(t, m.on(evRecover{}).fx)
	assert.Equal(t, 1, l.attempt)
	assert.Equal(t, ReasonRecovery, m.sup.active.reason)
}

func TestMachineAccountsOfAStaleLimitStopChangeNothing(t *testing.T) {
	m := newMachine(t, Policy{})
	m.on(evStart{ctx: context.Background()})
	m.running(t)
	stop := &agentstate.LimitStop{}
	m.hold = hold{limit: stop}
	list := []accounts.Account{{Name: "default", SignedIn: true}, {Name: "work", SignedIn: true}}
	assert.Empty(t, m.on(evAccounts{attempt: 0, stop: &agentstate.LimitStop{}, from: "default", list: list}).fx, "another stop")
	assert.Empty(t, m.on(evAccounts{attempt: 5, stop: stop, from: "default", list: list}).fx, "another attempt")
	l := launchOf(t, m.on(evAccounts{attempt: 0, stop: stop, from: "default", list: list}).fx)
	assert.Equal(t, "work", l.account, "the launch starts on the next account")
	assert.Equal(t, ReasonAccountLimit, m.sup.active.reason)
}

func TestMachineServerReplacement(t *testing.T) {
	m := newMachine(t, Policy{})
	m.on(evStart{ctx: context.Background()})
	old := m.running(t)
	out := m.on(evReplace{reason: ReasonRestart})
	require.NoError(t, out.err)
	r := out.replacement
	assert.Same(t, old, r.old, "the caller closes the retired agent")
	assert.Equal(t, phaseReplacing, m.phase())
	assert.Empty(t, out.fx, "nothing starts before Replacement.Start")
	assert.ErrorIs(t, m.on(evReplace{reason: ReasonSwitch}).err, ErrReplacing, "the server's refuse each other")

	// Whatever was to start it failed first.
	m.on(evAbandon{r: r})
	assert.Equal(t, phaseFailed, m.phase())
	assert.Nil(t, m.sup.active)

	// The next one launches once started.
	r = m.on(evReplace{reason: ReasonRestart}).replacement
	done := make(chan error, 1)
	l := launchOf(t, m.on(evLaunch{r: r, done: done}).fx)
	assert.Equal(t, r.attempt, l.attempt)
	assert.False(t, m.life.retry, "the caller gets a failed start")
	m.on(evAbandon{r: r})
	assert.Equal(t, phaseStarting, m.phase(), "a launched replacement ends with its start")

	out = m.on(evClose{})
	assert.Equal(t, phaseClosed, m.phase())
	assert.ErrorIs(t, m.on(evReplace{reason: ReasonRestart}).err, ErrStopping)
}
