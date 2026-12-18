package native_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/nativetest"
)

// The conversation calls its adapter with its lock released (see
// native.Sink): every call of the fake adapter checks that the lock is
// free, through all the operations that reach the adapter.
func TestConversationCallsTheAdapterUnlocked(t *testing.T) {
	t.Parallel()
	var conv atomic.Pointer[native.Conversation]
	var mu sync.Mutex
	called := map[string]bool{}
	factory := &nativetest.Factory{Configure: func(a *nativetest.Adapter) {
		configurable(agentstate.Settings{Model: "fast"})(a)
		a.Caps.Compact = true
		a.OnCall = func(method string) {
			mu.Lock()
			called[method] = true
			mu.Unlock()
			if !nativetest.Returns(func() { conv.Load().Status() }) {
				t.Errorf("the conversation holds its lock while it calls %s", method)
			}
		}
	}}
	c := native.NewConversation(native.Config{Factory: factory.New})
	conv.Store(c)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)
	require.Eventually(t, func() bool { return c.Status() != conversation.StatusInitializing }, 5*time.Second, time.Millisecond)

	require.NoError(t, c.StartTurn(ctx, native.Input{Text: "one"}))
	require.NoError(t, c.Steer(ctx, native.Input{Text: "two"}))
	factory.Last().Sink().RequestOpened(approval("r1"))
	_, err := c.Respond(ctx, "r1", agentstate.Response{OptionID: "allow"})
	require.NoError(t, err)
	require.NoError(t, c.Interrupt(ctx))
	factory.Last().Sink().TurnCompleted(native.TurnResult{StopReason: native.StopReasonInterrupted})
	_, err = c.SettingOptions(ctx)
	require.NoError(t, err)
	require.NoError(t, c.ApplySettings(ctx, agentstate.Settings{Effort: "high"}))
	require.NoError(t, c.Compact(ctx))
	require.NoError(t, c.Restart(ctx))
	require.NoError(t, c.Close())
	// The exit watcher, a goroutine of its own, calls Wait.
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return called["Wait"]
	}, 5*time.Second, time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	for _, method := range []string{"Start", "Capabilities", "Settings", "Wait", "StartTurn", "Steer", "Respond", "Interrupt", "SettingOptions", "ApplySettings", "Compact", "Close"} {
		assert.True(t, called[method], "the test reaches %s", method)
	}
}

// Settings changes take turns, but one that waits for its turn ends with
// its context: a slow change of the agent doesn't hold up the next past
// its deadline.
func TestSettingsWaitHonorsTheContext(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	var once, enter sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	c, _, _ := start(t, func(a *nativetest.Adapter) {
		configurable(agentstate.Settings{Model: "fast"})(a)
		a.OnCall = func(method string) {
			if method == "ApplySettings" {
				enter.Do(func() { close(entered) })
				<-release
			}
		}
	}, native.Config{})
	first := make(chan error, 1)
	go func() { first <- c.ApplySettings(context.Background(), agentstate.Settings{Effort: "high"}) }()
	<-entered

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	second := make(chan error, 1)
	go func() { second <- c.ApplySettings(ctx, agentstate.Settings{Model: "plain"}) }()
	select {
	case err := <-second:
		assert.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(2 * time.Second):
		once.Do(func() { close(release) })
		t.Log(<-second)
		t.Fatal("the second change waited past its deadline")
	}
	once.Do(func() { close(release) })
	require.NoError(t, <-first)
}
