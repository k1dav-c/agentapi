package agentio_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agentio"
	"github.com/coder/agentapi/lib/native/nativetest"
	"github.com/coder/agentapi/lib/native/procutil"
	"github.com/coder/agentapi/lib/transcript"
)

var errTestExited = errors.New("test agent exited")

// sessionAdapter is the least adapter on a Session: requests stand in for
// the approvals or dialogs an agent waits on, busy for Pi's run without a
// turn.
type sessionAdapter struct {
	t     *testing.T
	clock *quartz.Mock
	proc  *fakeProc
	sink  *nativetest.Sink
	s     *agentio.Session

	mu       sync.Mutex
	requests map[string]bool
	busy     bool
	// closeTurn, when set, is the channel the close interrupt returns.
	closeTurn chan struct{}

	// Under mu too: what the hooks saw.
	events []string
}

func newSessionAdapter(t *testing.T) *sessionAdapter {
	a := &sessionAdapter{t: t, clock: quartz.NewMock(t), proc: newFakeProc(), sink: nativetest.NewSink(t), requests: map[string]bool{}}
	a.s = agentio.NewSession(agentio.SessionConfig{
		Name:             "Test agent",
		Short:            "test",
		Logger:           slog.New(slog.DiscardHandler),
		Clock:            a.clock,
		Start:            func(procutil.Command) (procutil.Process, error) { return a.proc, nil },
		Mu:               &a.mu,
		Exited:           errTestExited,
		InterruptTimeout: 10 * time.Second,
		SnapshotInterval: 100 * time.Millisecond,
		Hooks: agentio.SessionHooks{
			Line:           func([]byte) {},
			EndInterrupted: func() { a.record("end interrupted") },
			ExitLocked: func() {
				// Under the lock, with the exit recorded.
				assert.False(t, a.mu.TryLock(), "ExitLocked runs under the lock")
				assert.True(t, a.s.ExitedLocked())
				clear(a.requests)
				a.events = append(a.events, "exit locked")
			},
			Exited: func() { a.record("exited") },
			Busy:   func() bool { return a.busy },
			CloseTurn: func() func(context.Context) <-chan struct{} {
				assert.False(t, a.mu.TryLock(), "CloseTurn runs under the lock")
				assert.True(t, a.s.Turn.Interrupted(), "the turn is marked interrupted")
				a.events = append(a.events, "close turn")
				ended := a.closeTurn
				return func(context.Context) <-chan struct{} { return ended }
			},
		},
	})
	a.s.Host.StdinGrace, a.s.Host.TermGrace = 10*time.Millisecond, 10*time.Millisecond
	a.sink.CheckUnlocked(func() { a.mu.Lock(); _ = a.busy; a.mu.Unlock() })
	t.Cleanup(a.s.Close)
	return a
}

func (a *sessionAdapter) record(e string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, e)
}

func (a *sessionAdapter) recorded() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.events...)
}

func (a *sessionAdapter) launch() {
	a.t.Helper()
	require.NoError(a.t, a.s.Launch(procutil.Command{}, a.sink))
}

func (a *sessionAdapter) beginTurn() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.s.Turn.Begin()
}

func snapshot(id, text string) func() (transcript.RichMessage, bool) {
	return func() (transcript.RichMessage, bool) {
		return transcript.RichMessage{MessageID: id, Content: []transcript.RichContentBlock{{Type: "text", Text: text}}}, true
	}
}

func TestSessionReady(t *testing.T) {
	t.Parallel()
	a := newSessionAdapter(t)
	require.ErrorIs(t, a.s.Ready(), native.ErrNotStarted)
	a.launch()
	require.ErrorIs(t, a.s.Ready(), native.ErrNotStarted, "until Start completed")
	a.s.MarkStarted()
	require.NoError(t, a.s.Ready())
	a.proc.exit(nil)
	require.NoError(t, a.s.Wait())
	require.ErrorIs(t, a.s.Ready(), errTestExited)
}

// The exit of an agent during a turn drops the requests that wait on it
// under the lock, then runs Exited and sends the snapshots held back. The
// turn isn't ended: the conversation ends it when Wait returns.
func TestSessionExitDuringTurn(t *testing.T) {
	t.Parallel()
	a := newSessionAdapter(t)
	a.launch()
	a.s.MarkStarted()
	turn := a.beginTurn()
	a.mu.Lock()
	a.requests["d1"] = true
	a.mu.Unlock()
	require.True(t, a.s.RunOnLoop(func() {
		a.s.EmitThrottled("m1", snapshot("m1", "a"))
		a.s.EmitThrottled("m1", snapshot("m1", "ab"))
	}))
	require.Len(t, a.sink.State().Rich, 1, "the second snapshot is held back")

	a.proc.exit(nil)
	require.NoError(t, a.s.Wait())
	assert.Equal(t, []string{"exit locked", "exited"}, a.recorded())
	a.mu.Lock()
	assert.Empty(t, a.requests, "nothing can answer the requests")
	assert.True(t, a.s.Turn.Current(turn), "the conversation ends the turn")
	a.mu.Unlock()
	rich := a.sink.State().Rich
	require.Len(t, rich, 2)
	assert.Equal(t, "ab", rich[1].Content[0].Text, "the held-back snapshot went out")
	assert.ErrorIs(t, a.s.Ready(), errTestExited)
	assert.False(t, a.s.RunOnLoop(func() {}), "the loop ended")
}

func TestSessionCloseWhileStarting(t *testing.T) {
	t.Parallel()
	t.Run("BeforeLaunch", func(t *testing.T) {
		t.Parallel()
		a := newSessionAdapter(t)
		a.s.Close()
		require.ErrorIs(t, a.s.Launch(procutil.Command{}, a.sink), agentio.ErrClosed)
		assert.ErrorIs(t, a.s.Context().Err(), context.Canceled)
		assert.Empty(t, a.recorded(), "no turn to interrupt, no output to end")
	})
	t.Run("NoTurn", func(t *testing.T) {
		t.Parallel()
		a := newSessionAdapter(t)
		a.launch()
		a.s.Close()
		require.NoError(t, a.s.Wait())
		assert.Equal(t, []string{"exit locked", "exited"}, a.recorded(), "nothing was interrupted")
		assert.ErrorIs(t, a.s.Ready(), errTestExited)
	})
	t.Run("Busy", func(t *testing.T) {
		t.Parallel()
		// Pi reported a run an extension started before Start returned.
		a := newSessionAdapter(t)
		a.launch()
		a.mu.Lock()
		a.busy = true
		a.mu.Unlock()
		a.s.Close()
		require.NoError(t, a.s.Wait())
		assert.Equal(t, []string{"close turn", "exit locked", "exited"}, a.recorded())
	})
}

// Close interrupts a running turn and waits for it to end before it
// closes stdin; an agent that exited has nothing to interrupt.
func TestSessionCloseInterruptsTurn(t *testing.T) {
	t.Parallel()
	t.Run("Running", func(t *testing.T) {
		t.Parallel()
		a := newSessionAdapter(t)
		a.closeTurn = make(chan struct{})
		a.launch()
		a.s.MarkStarted()
		a.beginTurn()
		closed := make(chan struct{})
		go func() {
			a.s.Close()
			close(closed)
		}()
		require.Eventually(t, func() bool { return len(a.recorded()) > 0 }, 5*time.Second, time.Millisecond)
		select {
		case <-closed:
			t.Fatal("Close didn't wait for the turn to end")
		case <-time.After(20 * time.Millisecond):
		}
		close(a.closeTurn)
		<-closed
		assert.Equal(t, []string{"close turn", "exit locked", "exited"}, a.recorded())
	})
	t.Run("Exited", func(t *testing.T) {
		t.Parallel()
		a := newSessionAdapter(t)
		a.launch()
		a.beginTurn()
		a.proc.exit(nil)
		require.NoError(t, a.s.Wait())
		a.s.Close()
		assert.Equal(t, []string{"exit locked", "exited"}, a.recorded())
	})
}

// The loop wakes for the snapshots held back and for the end of an
// interrupted turn the agent didn't end, which EndInterrupted ends once.
func TestSessionInterruptWake(t *testing.T) {
	t.Parallel()
	a := newSessionAdapter(t)
	a.launch()
	a.s.MarkStarted()
	turn := a.beginTurn()
	require.True(t, a.s.RunOnLoop(func() {
		a.s.EmitThrottled("m1", snapshot("m1", "a"))
		a.s.EmitThrottled("m1", snapshot("m1", "ab"))
	}))
	a.clock.Advance(100 * time.Millisecond).MustWait(context.Background())
	require.True(t, a.s.RunOnLoop(func() {}))
	require.Len(t, a.sink.State().Rich, 2, "the held-back snapshot went out at its wake")

	require.True(t, a.s.RunOnLoop(func() {
		if a.s.CurrentTurn(turn) {
			a.s.InterruptDeadline().Start()
		}
	}))
	a.clock.Advance(9 * time.Second).MustWait(context.Background())
	require.True(t, a.s.RunOnLoop(func() {}))
	assert.Empty(t, a.recorded(), "not yet")
	a.clock.Advance(time.Second).MustWait(context.Background())
	require.True(t, a.s.RunOnLoop(func() {}))
	assert.Equal(t, []string{"end interrupted"}, a.recorded())
	_, pending := a.clock.Peek()
	assert.False(t, pending, "the deadline stopped")
}

func TestImageBlocks(t *testing.T) {
	t.Parallel()
	blocks, err := agentio.ImageBlocks(nil, func(data, mediaType string) string { return data })
	require.NoError(t, err)
	assert.Nil(t, blocks, "nil without images")
	_, err = agentio.ImageBlocks([]native.Image{{Path: t.TempDir() + "/missing.png", MediaType: "image/png"}}, func(data, mediaType string) string { return data })
	assert.Error(t, err)
}
