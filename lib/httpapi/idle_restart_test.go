package httpapi

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A run that waits for the agent checks again now and then, for what
// changes without an event; DELETE (cancel) and the server's stop end it.
func TestAwaitIdle(t *testing.T) {
	srv, _ := newQuietNativeServer(t, nil)
	clock := srv.clock.(*quartz.Mock)
	trap := clock.Trap().NewTicker("idleRestart", "wait")
	defer trap.Close()

	run := newIdleRun(srv.shutdownCtx, false)
	var ready, waited atomic.Bool
	done := make(chan error, 1)
	go func() {
		done <- srv.updater.idle.await(run, func() bool { waited.Store(true); return true }, func() (bool, error) { return ready.Load(), nil })
	}()
	trap.MustWait(t.Context()).Release()
	require.Eventually(t, waited.Load, 5*time.Second, time.Millisecond)
	ready.Store(true)
	// The other tickers of the mock clock fire on the way.
	var err error
	require.Eventually(t, func() bool {
		select {
		case err = <-done:
			return true
		default:
			_, w := clock.AdvanceNext()
			w.MustWait(t.Context())
			return false
		}
	}, 5*time.Second, time.Millisecond, "the poll checks again")
	assert.NoError(t, err)

	run = newIdleRun(srv.shutdownCtx, false)
	go func() {
		done <- srv.updater.idle.await(run, func() bool { return true }, func() (bool, error) { return false, nil })
	}()
	trap.MustWait(t.Context()).Release()
	run.cancel()
	assert.ErrorIs(t, <-done, errRunCancelled)
}
