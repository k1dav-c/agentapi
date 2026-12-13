package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/handoff"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/logctx"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/nativetest"
)

// newQuietNativeServer starts a native server whose queue loop never runs on
// its own (its clock is a mock), so tests can dispatch by hand.
func newQuietNativeServer(t *testing.T, configure func(*nativetest.Adapter)) (*Server, *nativetest.Factory) {
	t.Helper()
	return newQuietNativeServerConfig(t, &nativetest.Factory{Configure: configure}, nil)
}

// newQuietNativeServerConfig is newQuietNativeServer with factory, and
// change applied to the server's config.
func newQuietNativeServerConfig(t *testing.T, factory *nativetest.Factory, change func(*ServerConfig)) (*Server, *nativetest.Factory) {
	t.Helper()
	ctx := logctx.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	config := ServerConfig{
		AgentType:      instanceapi.AgentTypeClaude,
		Native:         NativeConfig{Factory: factory.New},
		ChatBasePath:   "/chat",
		AllowedHosts:   []string{"*"},
		AllowedOrigins: []string{"*"},
		Clock:          quartz.NewMock(t),
	}
	if change != nil {
		change(&config)
	}
	srv, err := NewServer(ctx, config)
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })
	require.Eventually(t, srv.native.Idle, 5*time.Second, 5*time.Millisecond)
	waitForStartupPrune(t, srv)
	return srv, factory
}

func sendUserMessage(t *testing.T, srv *Server, content string) *MessageResponse {
	t.Helper()
	resp, err := srv.createMessage(t.Context(), &MessageRequest{Body: MessageRequestBody{Type: MessageTypeUser, Content: content}})
	require.NoError(t, err)
	return resp
}

func errorMessages(e *convstate.EventEmitter) []string {
	// A subscription replays the stored errors.
	id, _, replay := e.SubscribeTo(func(t convstate.EventType) bool { return t == convstate.EventTypeError }, 0, "")
	e.Unsubscribe(id)
	var messages []string
	for _, event := range replay {
		messages = append(messages, event.Payload.(convstate.ErrorBody).Message)
	}
	return messages
}

func TestNativeQueueRetriesARefusedMessage(t *testing.T) {
	srv, factory := newQuietNativeServer(t, func(a *nativetest.Adapter) { a.TurnErr = errors.New("connection reset") })
	a := factory.Last()
	a.Sink().TurnStarted()
	require.True(t, sendUserMessage(t, srv, "fix the build").Body.Queued)
	a.Sink().TurnCompleted(native.TurnResult{})

	for range maxQueueDispatchAttempts - 1 {
		srv.dispatchNextQueuedMessage()
	}
	require.Len(t, srv.queue.Messages(), 1, "a refused message waits for the next try")
	assert.Empty(t, errorMessages(srv.emitter))
	a.TurnErr = nil
	srv.dispatchNextQueuedMessage()
	assert.Empty(t, srv.queue.Messages())
	require.Len(t, a.Turns(), 1)
	assert.Equal(t, "fix the build", a.Turns()[0].Text)
}

func TestNativeQueueDropsAMessageRefusedTooOften(t *testing.T) {
	srv, factory := newQuietNativeServer(t, func(a *nativetest.Adapter) { a.TurnErr = errors.New("connection reset") })
	a := factory.Last()
	a.Sink().TurnStarted()
	sendUserMessage(t, srv, "fix the build\nand run the tests")
	sendUserMessage(t, srv, "then deploy")
	a.Sink().TurnCompleted(native.TurnResult{})

	for range maxQueueDispatchAttempts {
		srv.dispatchNextQueuedMessage()
	}
	require.Len(t, srv.queue.Messages(), 1)
	assert.Equal(t, "then deploy", srv.queue.Messages()[0].Content)
	assert.Equal(t, []string{`Dropped queued message "fix the build and run the tests" after 5 failed attempts: connection reset`}, errorMessages(srv.emitter))
}

// A delivery that timed out after it went out may have reached the agent,
// so it isn't sent again.
func TestNativeQueueDropsAMessageThatTimedOut(t *testing.T) {
	srv, factory := newQuietNativeServer(t, func(a *nativetest.Adapter) { a.TurnErr = native.Unconfirmed(context.DeadlineExceeded) })
	a := factory.Last()
	a.Sink().TurnStarted()
	sendUserMessage(t, srv, "fix the build")
	a.Sink().TurnCompleted(native.TurnResult{})

	srv.dispatchNextQueuedMessage()
	assert.Empty(t, srv.queue.Messages())
	assert.Equal(t, []string{`Queued message "fix the build" may have reached the agent, which didn't confirm it: context deadline exceeded`}, errorMessages(srv.emitter))
}

// Stop cuts short a queued message on its way to the agent. The agent may
// have taken it, so it leaves the queue: kept, it would be stored and, with
// --state-db, sent again once AgentAPI restarted.
func TestNativeQueueDropsAMessageStopCutShort(t *testing.T) {
	srv, factory := newQuietNativeServer(t, nil)
	a := factory.Last()
	a.Sink().TurnStarted()
	sendUserMessage(t, srv, "fix the build")
	a.Sink().TurnCompleted(native.TurnResult{})
	sending := make(chan struct{})
	a.OnStartTurn = func(ctx context.Context) {
		close(sending)
		<-ctx.Done()
	}
	// What an adapter returns for a request it wrote when its call is
	// cancelled.
	a.TurnErr = native.Unconfirmed(context.Canceled)

	dispatched := make(chan struct{})
	go func() {
		defer close(dispatched)
		srv.dispatchNextQueuedMessage()
	}()
	<-sending
	require.NoError(t, srv.Stop(context.Background()))
	<-dispatched
	assert.Empty(t, srv.queue.Messages())
	assert.Equal(t, []string{`Queued message "fix the build" may have reached the agent, which didn't confirm it: context canceled`}, errorMessages(srv.emitter))
}

// Only a message that went out unconfirmed isn't sent again: a call that
// ended before it went out (its write waited behind another) left nothing
// with the agent.
func TestQueueResendsWhatNeverWentOut(t *testing.T) {
	assert.NotEmpty(t, notResent(native.Unconfirmed(context.Canceled)))
	assert.NotEmpty(t, notResent(native.Unconfirmed(errors.New("codex app-server exited"))))
	assert.Empty(t, notResent(context.Canceled))
	assert.Empty(t, notResent(context.DeadlineExceeded))
	assert.Empty(t, notResent(errors.New("connection reset")))
}

// A tick that got s.mu after Stop began sends nothing: the queue is stored
// to go out after the restart.
func TestNativeQueueSendsNothingOnceStopBegan(t *testing.T) {
	srv, factory := newQuietNativeServer(t, nil)
	a := factory.Last()
	a.Sink().TurnStarted()
	sendUserMessage(t, srv, "fix the build")
	a.Sink().TurnCompleted(native.TurnResult{})
	srv.shutdown()
	srv.dispatchNextQueuedMessage()
	assert.Empty(t, a.Turns())
	assert.Len(t, srv.queue.Messages(), 1)
}

// The queue's tick sends a continuation scheduled for a usage limit's
// reset once it is due, before the queued messages, and not while the
// agent restarts.
func TestNativeTickContinuesWhenDue(t *testing.T) {
	srv, factory := newQuietNativeServer(t, nil)
	a := factory.Last()
	sendUserMessage(t, srv, "first")
	sendUserMessage(t, srv, "second")
	resets := srv.clock.Now()
	a.Sink().TurnCompleted(native.TurnResult{StopReason: native.StopReasonLimited, Error: "You've hit your limit", ResetsAt: &resets})
	require.NoError(t, srv.native.ScheduleContinue(&resets))

	r, err := srv.native.BeginRelaunch()
	require.NoError(t, err)
	srv.beforeQueue()
	require.Len(t, a.Turns(), 1, "not while the agent restarts")
	require.NoError(t, r.Start(t.Context()))
	a = factory.Last()
	srv.beforeQueue()
	srv.dispatchNextQueuedMessage()
	require.Len(t, a.Turns(), 1)
	assert.Equal(t, native.ContinuePrompt, a.Turns()[0].Text)
	assert.Len(t, srv.queue.Messages(), 1, "the queued message goes after it")
}

func TestNativeHandoffReplyAnswersTheOfferedRequest(t *testing.T) {
	srv, factory := newQuietNativeServer(t, nil)
	a := factory.Last()
	sendUserMessage(t, srv, "do it")
	sink := a.Sink()
	sink.RequestOpened(agentstate.Request{
		ID: "r1", Kind: agentstate.RequestKindApproval, Title: "Run ls",
		Options: []agentstate.RequestOption{{ID: "allow", Label: "Allow", Kind: agentstate.OptionKindAllow}},
	})
	sink.RequestOpened(agentstate.Request{
		ID: "r2", Kind: agentstate.RequestKindApproval, Title: "Run rm",
		Options: []agentstate.RequestOption{{ID: "allow", Label: "Allow", Kind: agentstate.OptionKindAllow}},
	})
	srv.mu.Lock()
	defer srv.mu.Unlock()
	pending, offered := srv.pendingHandoff()
	require.NotNil(t, pending)
	require.Equal(t, "r1", offered.ID)

	// The agent stops waiting for the offered request before the reply
	// arrives. The reply must not approve the next request instead, and
	// nothing was sent.
	sink.RequestClosed("r1")
	result := srv.answerHandoff(pending, offered, "reply-1", "1")
	assert.Equal(t, "superseded", result.Outcome)
	assert.Empty(t, a.Responses())

	// A reply the request doesn't take is invalid, and as nothing was sent
	// a corrected one may follow. (The reply answers the question, but an
	// approval takes one of its options.)
	sink.RequestOpened(agentstate.Request{
		ID: "r3", Kind: agentstate.RequestKindApproval, Title: "Run make",
		Questions: []agentstate.Question{{ID: "why", Question: "Why?", Options: []agentstate.QuestionOption{{Label: "To build"}}}},
	})
	r3, ok := srv.native.Request("r3")
	require.True(t, ok)
	result = srv.answerHandoff(&handoff.Request{ID: "handoff-r3"}, r3, "reply-2", "1")
	assert.Equal(t, "invalid", result.Outcome)
	_, recorded := srv.handoff.receipt("handoff-r3")
	assert.False(t, recorded)
	assert.Empty(t, a.Responses())
}

// holdForUpdate puts the server's update in state, as runUpdate does.
func holdForUpdate(srv *Server, state instanceapi.UpdateState) {
	srv.updater.mu.Lock()
	defer srv.updater.mu.Unlock()
	srv.updater.status.State = state
	srv.updater.publishLocked()
}

// While an update waits for the agent, the queue's tick starts no turn: a
// due continuation waits for the new program like the queued messages.
func TestNativeTickHoldsWhileAnUpdateWaits(t *testing.T) {
	srv, factory := newQuietNativeServer(t, nil)
	a := factory.Last()
	sendUserMessage(t, srv, "first")
	sendUserMessage(t, srv, "second")
	resets := srv.clock.Now()
	a.Sink().TurnCompleted(native.TurnResult{StopReason: native.StopReasonLimited, Error: "You've hit your limit", ResetsAt: &resets})
	require.NoError(t, srv.native.ScheduleContinue(&resets))

	holdForUpdate(srv, instanceapi.UpdateStateWaiting)
	srv.beforeQueue()
	srv.dispatchNextQueuedMessage()
	assert.Len(t, a.Turns(), 1, "the continuation waits for the new program")
	assert.NotNil(t, srv.native.LimitStop())

	holdForUpdate(srv, instanceapi.UpdateStateIdle)
	srv.beforeQueue()
	require.Len(t, a.Turns(), 2, "the update was cancelled")
	assert.Equal(t, native.ContinuePrompt, a.Turns()[1].Text)
}

// A message the user sends past a held queue that the agent refuses
// leaves the queue held: the queued messages still wait for the limit.
func TestNativeRefusedMessageKeepsTheQueueHeld(t *testing.T) {
	srv, factory := newQuietNativeServer(t, nil)
	a := factory.Last()
	sendUserMessage(t, srv, "first")
	sendUserMessage(t, srv, "second")
	a.Sink().TurnCompleted(native.TurnResult{StopReason: native.StopReasonLimited, Error: "You're out of usage credits"})

	a.TurnErr = errors.New("connection reset")
	_, err := srv.createMessage(t.Context(), &MessageRequest{Body: MessageRequestBody{Type: MessageTypeUser, Content: "go on"}})
	require.Error(t, err)
	a.TurnErr = nil
	assert.NotNil(t, srv.native.LimitStop())
	srv.beforeQueue()
	srv.dispatchNextQueuedMessage()
	assert.Len(t, a.Turns(), 1, "the queued message still waits")
	assert.Len(t, srv.queue.Messages(), 1)
}
