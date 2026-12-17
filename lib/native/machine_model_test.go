package native_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/nativetest"
)

// TestLifecycleModel drives conversations with random sequences of the
// lifecycle's events against a fake factory (switches, restarts, login
// retries, timers on a mock clock, agent exits, lost logins, limit stops,
// turns), some of them at once, and checks the lifecycle's invariants after
// every step (docs/specs/native-lifecycle.md, "Invariants"). The seed is
// random unless LIFECYCLE_SEED sets it; a failure prints it.
func TestLifecycleModel(t *testing.T) {
	seed := uint64(time.Now().UnixNano())
	if s := os.Getenv("LIFECYCLE_SEED"); s != "" {
		var err error
		seed, err = strconv.ParseUint(s, 10, 64)
		require.NoError(t, err)
	}
	var mu sync.Mutex
	covered := map[string]int{}
	native.TraceTransitions(t.Cleanup, func(_ *native.Conversation, event, from, to string) {
		mu.Lock()
		defer mu.Unlock()
		covered[fmt.Sprintf("%s: %s -> %s", event, from, to)]++
	})
	for i := range uint64(6) {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			s := seed + i
			t.Cleanup(func() {
				if t.Failed() {
					t.Logf("LIFECYCLE_SEED=%d reproduces this run", s)
				}
			})
			newModel(t, s).run(t, 80)
		})
	}
	if testing.Verbose() {
		mu.Lock()
		defer mu.Unlock()
		lines := make([]string, 0, len(covered))
		for k, n := range covered {
			lines = append(lines, fmt.Sprintf("%6d %s", n, k))
		}
		sort.Strings(lines)
		t.Logf("transitions seen:\n%s", joinLines(lines))
	}
}

func joinLines(lines []string) string {
	var out string
	for _, l := range lines {
		out += l + "\n"
	}
	return out
}

// model is one conversation the test drives.
type model struct {
	rndMu    sync.Mutex
	rnd      *rand.Rand
	clock    *quartz.Mock
	c        *native.Conversation
	factory  *nativetest.Factory
	loggedIn atomic.Bool
	// failing counts the next starts that fail.
	failing atomic.Int32
	// created are the errors CheckCreateLocked found.
	created  chan error
	accounts []string
	ctx      context.Context
}

var errBoom = errors.New("boom")

func newModel(t *testing.T, seed uint64) *model {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	m := &model{
		rnd:      rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)),
		clock:    quartz.NewMock(t),
		created:  make(chan error, 1000),
		accounts: []string{accounts.Default, "spare", "work"},
		ctx:      ctx,
	}
	m.loggedIn.Store(true)
	var conv atomic.Pointer[native.Conversation]
	m.factory = &nativetest.Factory{Configure: func(a *nativetest.Adapter) {
		// The factory runs in the transition that creates the adapter.
		if err := conv.Load().CheckCreateLocked(); err != nil {
			m.created <- err
		}
		a.Ref = "session-1"
		switch {
		case !m.loggedIn.Load():
			a.StartErr = needsLogin("Claude Code", "claude auth login")
		case m.failing.Load() > 0:
			m.failing.Add(-1)
			a.StartErr = errBoom
		}
	}}
	m.c = native.NewConversation(native.Config{
		Factory:            m.factory.New,
		Clock:              m.clock,
		Logger:             slog.New(slog.DiscardHandler),
		LoginRetryInterval: 3 * time.Second,
		Accounts: newFakeAccounts(
			accounts.Account{Name: accounts.Default, SignedIn: true},
			accounts.Account{Name: "spare", SignedIn: true},
			accounts.Account{Name: "work", SignedIn: true},
		),
		Policy: native.Policy{
			RestartDelays:     []time.Duration{time.Second, 2 * time.Second},
			AccountAutoSwitch: true,
			AutoContinue:      true,
		},
	})
	conv.Store(m.c)
	t.Cleanup(func() { _ = m.c.Close() })
	m.c.Start(ctx)
	return m
}

// op is one thing the test does to the conversation; concurrent ops may run
// at the same time as each other.
type op struct {
	name       string
	weight     int
	concurrent bool
	do         func(m *model, t *testing.T)
}

var modelOps = []op{
	{"restart", 3, true, func(m *model, _ *testing.T) { _ = m.c.Restart(m.ctx) }},
	{"switch", 2, true, func(m *model, _ *testing.T) {
		_ = m.c.Switch(m.ctx, native.Resume{Ref: "session-1"}, nil)
	}},
	{"relaunch", 2, true, func(m *model, _ *testing.T) {
		r, err := m.c.BeginRelaunch()
		if err == nil {
			_ = r.Run(m.ctx, nil)
		}
	}},
	{"abandon", 1, true, func(m *model, _ *testing.T) {
		r, err := m.c.BeginRelaunch()
		if err == nil {
			_ = r.Run(m.ctx, func(context.Context) error { return errBoom })
		}
	}},
	{"account", 4, true, func(m *model, _ *testing.T) {
		to := m.accounts[m.intn(len(m.accounts))]
		_ = m.c.ApplySettingsAndRelaunch(m.ctx, agentstate.Settings{Account: to}, relaunchPrepare(m.ctx))
	}},
	{"retryLogin", 3, true, func(m *model, _ *testing.T) { _ = m.c.RetryLogin(m.ctx) }},
	{"login", 2, false, func(m *model, _ *testing.T) { m.loggedIn.Store(!m.loggedIn.Load()) }},
	{"fail", 1, false, func(m *model, _ *testing.T) { m.failing.Add(int32(1 + m.intn(3))) }},
	{"timer", 6, false, func(m *model, _ *testing.T) {
		// Never past the shortest delay: a timer the conversation sets
		// meanwhile fires no sooner (AdvanceNext would race with it).
		if d, ok := m.clock.Peek(); ok {
			m.clock.Advance(min(d, time.Second)).MustWait(m.ctx)
		}
	}},
	{"exit", 3, false, func(m *model, _ *testing.T) {
		if a := m.current(); a != nil {
			if m.intn(2) == 0 {
				a.Exit(nil)
			} else {
				a.Exit(errBoom)
			}
		}
	}},
	{"lostLogin", 1, false, func(m *model, _ *testing.T) {
		if a := m.current(); a != nil && a.Sink() != nil {
			a.Sink().LoginRequired(agentstate.LoginRequired{Agent: "Claude Code", Message: "Logged out.", Command: "claude auth login"})
		}
	}},
	{"turn", 4, false, func(m *model, _ *testing.T) { _ = m.c.StartTurn(m.ctx, native.Input{Text: "hello"}) }},
	{"endTurn", 4, false, func(m *model, _ *testing.T) {
		a := m.current()
		if a == nil || a.Sink() == nil || !m.c.TurnActive() {
			return
		}
		switch m.intn(3) {
		case 0:
			resets := m.clock.Now().Add(time.Hour)
			a.Sink().TurnCompleted(native.TurnResult{StopReason: native.StopReasonLimited, Error: "limit", ResetsAt: &resets})
		default:
			a.Sink().TurnCompleted(native.TurnResult{StopReason: native.StopReasonEndTurn})
		}
	}},
	{"continue", 2, false, func(m *model, _ *testing.T) { _, _ = m.c.ContinueIfDue(m.ctx, m.clock.Now()) }},
}

// current is the adapter the conversation is on, if it is one of the
// factory's.
func (m *model) current() *nativetest.Adapter {
	a, _ := m.c.CurrentAdapter().(*nativetest.Adapter)
	return a
}

// pick picks an op by weight.
func (m *model) pick() op {
	total := 0
	for _, o := range modelOps {
		total += o.weight
	}
	n := m.intn(total)
	for _, o := range modelOps {
		if n < o.weight {
			return o
		}
		n -= o.weight
	}
	panic("unreachable")
}

func (m *model) run(t *testing.T, steps int) {
	var trail []string
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("steps: %v", trail)
		}
	})
	for range steps {
		o := m.pick()
		if !o.concurrent || m.intn(3) != 0 {
			trail = append(trail, o.name)
			o.do(m, t)
		} else {
			// Two at once, the second picked among the concurrent ops.
			other := m.pick()
			for !other.concurrent {
				other = m.pick()
			}
			trail = append(trail, o.name+"|"+other.name)
			var wg sync.WaitGroup
			for _, run := range []op{o, other} {
				wg.Go(func() { run.do(m, t) })
			}
			wg.Wait()
		}
		m.check(t)
		if m.intn(4) == 0 {
			m.settle(t)
		}
	}
	m.settle(t)
	require.NoError(t, m.c.Close())
	m.check(t)
	require.Eventually(t, func() bool { return m.open() == 0 }, 5*time.Second, time.Millisecond, "every adapter is closed after Close")
}

// check checks the invariants that hold whenever the conversation's lock is
// free.
func (m *model) check(t *testing.T) {
	t.Helper()
	require.NoError(t, m.c.CheckLifecycle())
	select {
	case err := <-m.created:
		require.NoError(t, err)
	default:
	}
	require.LessOrEqual(t, m.open(), 2, "a retired adapter and the current one at most")
}

// open counts the adapters not closed yet.
func (m *model) open() int {
	n := 0
	for _, a := range m.factory.Adapters() {
		if !a.Closed() {
			n++
		}
	}
	return n
}

// settle waits until no launch runs, then checks that every adapter but the
// current one is closed and the current one runs on the account the
// settings say.
func (m *model) settle(t *testing.T) {
	t.Helper()
	require.Eventually(t, m.c.LifecycleQuiet, 5*time.Second, time.Millisecond, "the lifecycle settles")
	m.check(t)
	require.Eventually(t, func() bool {
		cur := m.current()
		for _, a := range m.factory.Adapters() {
			if a != cur && !a.Closed() {
				return false
			}
		}
		return true
	}, 5*time.Second, time.Millisecond, "every created adapter is closed or the current one (%s)", m.c.LifecyclePhase())
	if cur := m.current(); cur != nil && m.c.LifecyclePhase() == "running" {
		require.NotNil(t, cur.Account)
		require.Equal(t, cur.Account.Name, m.c.Settings().Account, "the settings say the account the agent runs on")
	}
}

// intn is a random number in [0, n); concurrent ops may call it.
func (m *model) intn(n int) int {
	m.rndMu.Lock()
	defer m.rndMu.Unlock()
	return m.rnd.IntN(n)
}
