package httpapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/nativetest"
	"github.com/coder/agentapi/lib/provider"
)

// blockingStarts makes every adapter after the first hold its Start until
// the test ends or release is called, so a replacement stays under way.
type blockingStarts struct {
	n       atomic.Int32
	block   chan struct{}
	release func()
}

func newBlockingStarts(t *testing.T) *blockingStarts {
	b := &blockingStarts{block: make(chan struct{})}
	var once sync.Once
	b.release = func() { once.Do(func() { close(b.block) }) }
	t.Cleanup(b.release)
	return b
}

func (b *blockingStarts) configure(a *nativetest.Adapter) {
	if b.n.Add(1) > 1 {
		a.StartBlock = b.block
	}
}

// awaitRestarting waits until the turn gate says the agent restarts.
func awaitRestarting(t *testing.T, srv *Server) {
	t.Helper()
	require.Eventually(t, func() bool {
		return errors.Is(srv.turnGateLocked(turnUser, srv.clock.Now()), errRestarting)
	}, 5*time.Second, time.Millisecond, "the turn gate sees the replacement")
	assert.ErrorIs(t, srv.turnGateLocked(turnQueued, srv.clock.Now()), errRestarting)
}

// Every replacement of the agent, whoever makes it, is one the turn gate
// sees: the server's (a restart, a switch of providers) and the
// conversation's own (an agent that exited started again, a recovery
// after a failed switch of providers, a check of the login that starts a
// new agent).
func TestReplacementsAreVisibleToTheTurnGate(t *testing.T) {
	t.Run("restart", func(t *testing.T) {
		b := newBlockingStarts(t)
		srv, _ := newQuietNativeServer(t, b.configure)
		go func() { _, _ = srv.deleteMessages(context.Background(), nil) }()
		awaitRestarting(t, srv)
	})
	t.Run("exit", func(t *testing.T) {
		srv, factory := newQuietNativeServer(t, nil)
		// The mock clock holds the wait before the agent starts again.
		factory.Last().Exit(errors.New("exit status 1"))
		awaitRestarting(t, srv)
	})
	t.Run("login", func(t *testing.T) {
		b := newBlockingStarts(t)
		srv, factory := newQuietNativeServer(t, b.configure)
		factory.Last().Sink().LoginRequired(agentstate.LoginRequired{Agent: "claude", Command: "claude /login", Message: "Log in."})
		_, err := srv.retryLogin(context.Background(), nil)
		require.NoError(t, err)
		awaitRestarting(t, srv)
	})
	t.Run("provider switch", func(t *testing.T) {
		b := newBlockingStarts(t)
		srv, _ := newProviderServer(t, func(a *nativetest.Adapter) {
			b.configure(a)
			a.Relaunch = &native.RelaunchError{Carry: true}
		})
		go func() {
			_, _ = srv.updateSettings(context.Background(), &UpdateSettingsRequest{Body: agentstate.Settings{Provider: "kimi"}})
		}()
		awaitRestarting(t, srv)
	})
	t.Run("provider recovery", func(t *testing.T) {
		b := newBlockingStarts(t)
		previous := agentstate.Settings{Provider: provider.Default, Model: "fast"}
		srv, factory := newProviderServer(t, b.configure)
		a := factory.Last()
		sendUserMessage(t, srv, "a long turn")
		a.Relaunch = &native.RelaunchError{Recovery: &previous, Cause: native.Unconfirmed(errors.New("the control answer was lost"))}
		_, err := srv.updateSettings(context.Background(), &UpdateSettingsRequest{Body: agentstate.Settings{Provider: "kimi"}})
		require.Error(t, err, "a turn runs: the conversation recovers once it ends")
		a.Sink().TurnCompleted(native.TurnResult{StopReason: native.StopReasonEndTurn})
		awaitRestarting(t, srv)
	})
}

// newProviderServer is newQuietNativeServer with an agent that can switch
// to the provider kimi.
func newProviderServer(t *testing.T, configure func(*nativetest.Adapter)) (*Server, *nativetest.Factory) {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(configPath, []byte("providers:\n  - {id: kimi, name: Kimi, base_url: https://gw.example.com/v1, api_key: sk-1, models: [Kimi-K3]}\n"), 0o600))
	return newQuietNativeServerConfig(t, &nativetest.Factory{Providers: true, Configure: func(a *nativetest.Adapter) {
		a.Caps.Settings = true
		a.Current = agentstate.Settings{Model: "fast"}
		a.Options = native.SettingOptions{Models: []native.ModelOption{{ID: "fast"}}}
		if configure != nil {
			configure(a)
		}
	}}, func(config *ServerConfig) {
		config.Native.Providers = provider.NewSource(configPath, nil)
	})
}

// An update of AgentAPI that waits for the agent restarts AgentAPI once a
// replacement of the agent under way ends and the agent is idle: the end
// of the replacement wakes it, whether or not it changes a status (the
// mock clock keeps it from polling).
func TestUpdateWaitsOutAReplacement(t *testing.T) {
	b := newBlockingStarts(t)
	srv, _ := newQuietNativeServer(t, b.configure)
	r, err := srv.native.BeginRelaunch()
	require.NoError(t, err)
	started := make(chan error, 1)
	go func() { started <- r.Start(t.Context()) }()
	run := startWaitingUpdate(t, srv)
	// The agent's statuses while it restarts don't let the update begin.
	srv.emitter.EmitStatus(conv.StatusChanging)
	srv.emitter.EmitStatus(conv.StatusStable)
	select {
	case <-run:
		t.Fatal("the update began while the agent restarted")
	case <-time.After(50 * time.Millisecond):
	}
	b.release()
	require.NoError(t, <-started)
	select {
	case began := <-run:
		assert.True(t, began)
	case <-time.After(3 * time.Second):
		t.Fatal("the update still waits once the replacement ended")
	}
}

// startWaitingUpdate starts an update of AgentAPI whose wait for the agent
// is under way, and returns whether it began to restart AgentAPI.
func startWaitingUpdate(t *testing.T, srv *Server) <-chan bool {
	t.Helper()
	ctx, cancel := context.WithCancel(srv.shutdownCtx)
	t.Cleanup(cancel)
	run := &updateRun{ctx: ctx, cancel: cancel, now: make(chan struct{}), checked: make(chan updateCheck, 1)}
	srv.updater.mu.Lock()
	srv.updater.run = run
	srv.updater.mu.Unlock()
	began := make(chan bool, 1)
	go func() { began <- srv.awaitUpdateRestart(run, "2.2.0", func() {}) }()
	require.Eventually(t, func() bool { return srv.updater.holdsQueue() }, 5*time.Second, time.Millisecond, "the update waits")
	return began
}
