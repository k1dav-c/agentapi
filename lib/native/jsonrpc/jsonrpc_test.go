package jsonrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/native/agentio"
)

const (
	wait = 5 * time.Second
	tick = time.Millisecond
)

// lines is the agent's stdin.
type lines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lines) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Split(strings.TrimSuffix(l.buf.String(), "\n"), "\n")
}

func newClient(t *testing.T) (*Client, *lines) {
	t.Helper()
	w := agentio.NewWriter("test")
	in := &lines{}
	w.Attach(in)
	return NewClient(w), in
}

func TestCall(t *testing.T) {
	t.Parallel()
	c, in := newClient(t)
	var onResult Reply
	done := make(chan error, 1)
	var result json.RawMessage
	go func() {
		var err error
		result, err = c.Call(context.Background(), "initialize", map[string]int{"v": 1}, func(r Reply, _ error) { onResult = r })
		done <- err
	}()
	require.Eventually(t, func() bool { return in.all()[0] != "" }, wait, tick)
	assert.Equal(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"v":1}}`, in.all()[0])
	assert.True(t, c.Resolve(1, Reply{Result: json.RawMessage(`{"ok":true}`)}))
	require.NoError(t, <-done)
	assert.JSONEq(t, `{"ok":true}`, string(result))
	assert.JSONEq(t, `{"ok":true}`, string(onResult.Result))
	assert.False(t, c.Resolve(1, Reply{}), "answered already")
}

func TestCallError(t *testing.T) {
	t.Parallel()
	c, in := newClient(t)
	done := make(chan error, 1)
	go func() {
		_, err := c.Call(context.Background(), "session/new", nil, nil)
		done <- err
	}()
	require.Eventually(t, func() bool { return in.all()[0] != "" }, wait, tick)
	assert.Equal(t, `{"jsonrpc":"2.0","id":1,"method":"session/new"}`, in.all()[0])
	c.Resolve(1, Reply{Err: &Error{Code: -32000}})
	err := <-done
	var rpcErr *Error
	require.ErrorAs(t, err, &rpcErr)
	assert.Equal(t, "error -32000", err.Error())
}

func TestClose(t *testing.T) {
	t.Parallel()
	c, _ := newClient(t)
	gone := errors.New("gone")
	done := make(chan error, 1)
	go func() {
		_, err := c.Call(context.Background(), "session/prompt", nil, nil)
		done <- err
	}()
	c.Close(gone)
	assert.ErrorIs(t, <-done, gone)
	_, err := c.Send(context.Background(), "session/prompt", nil, nil)
	assert.ErrorIs(t, err, gone)
}

func TestNotifyAndRespond(t *testing.T) {
	t.Parallel()
	c, in := newClient(t)
	require.NoError(t, c.Notify(context.Background(), "session/cancel", map[string]string{"sessionId": "s"}))
	require.NoError(t, c.Respond(context.Background(), json.RawMessage(`"7"`), map[string]string{"outcome": "cancelled"}, nil))
	require.NoError(t, c.Respond(context.Background(), json.RawMessage(`8`), nil, &Error{Code: CodeMethodNotFound, Message: "method not found: x"}))
	assert.Equal(t, []string{
		`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s"}}`,
		`{"jsonrpc":"2.0","id":"7","result":{"outcome":"cancelled"}}`,
		`{"jsonrpc":"2.0","id":8,"error":{"code":-32601,"message":"method not found: x"}}`,
	}, in.all())
}
