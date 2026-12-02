// Package jsonrpc is the JSON-RPC 2.0 the codex and agy adapters speak
// with their agents, one message per line: the messages, and a Client
// that sends requests, notifications and responses over an
// agentio.Writer and matches the agent's responses to the requests
// waiting for them (agentio.Calls).
package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync/atomic"

	"github.com/coder/agentapi/lib/native/agentio"
)

// Error codes of JSON-RPC 2.0.
const (
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
)

// Message is a line from the agent. A line with a method is a request
// (with an id) or a notification; one without is the response to the
// request with its id. The "jsonrpc" field isn't read: codex app-server
// leaves it out.
type Message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Error is a JSON-RPC error.
type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("error %d", e.Code)
	}
	return e.Message
}

// Reply is the outcome of a request: its result or its error.
type Reply struct {
	Result json.RawMessage
	Err    *Error
}

// request is a request or, without an id, a notification.
type request struct {
	JSONRPC string `json:"jsonrpc"`
	ID      *int64 `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// response answers a request of the agent.
type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Client is the adapter's side of the connection. Its requests are
// numbered from 1.
type Client struct {
	writer *agentio.Writer
	calls  agentio.Calls[int64, Reply]
	nextID atomic.Int64
}

// NewClient returns a Client that writes to w.
func NewClient(w *agentio.Writer) *Client {
	return &Client{writer: w}
}

// Send writes a request. onResult, if set, gets its response on the loop
// that calls Resolve, before Await returns it. A request that wasn't
// written fails with the write's error; one that was sent and got no
// response fails with native.ErrUnconfirmed (see agentio.Calls), and its
// Pending is valid.
func (c *Client) Send(ctx context.Context, method string, params any, onResult func(Reply, error)) (*Pending, error) {
	id := c.nextID.Add(1)
	call, err := c.calls.Add(id, onResult)
	if err != nil {
		return nil, err
	}
	if err := c.writer.Write(ctx, request{JSONRPC: "2.0", ID: &id, Method: method, Params: params}); err != nil {
		c.calls.WriteFailed(id, err)
		return &Pending{c: c, id: id, call: call}, err
	}
	return &Pending{c: c, id: id, call: call}, nil
}

// Call sends a request and waits for its response, bounded by ctx. An
// error response is an *Error; once Close was called, the error is
// Close's.
func (c *Client) Call(ctx context.Context, method string, params any, onResult func(Reply, error)) (json.RawMessage, error) {
	p, err := c.Send(ctx, method, params, onResult)
	if err != nil {
		return nil, err
	}
	return p.Await(ctx)
}

// Notify sends a notification.
func (c *Client) Notify(ctx context.Context, method string, params any) error {
	return c.writer.Write(ctx, request{JSONRPC: "2.0", Method: method, Params: params})
}

// Respond answers the agent's request id with result, or with rpcErr.
func (c *Client) Respond(ctx context.Context, id json.RawMessage, result any, rpcErr *Error) error {
	return c.writer.Write(ctx, response{JSONRPC: "2.0", ID: id, Result: result, Error: rpcErr})
}

// RespondAsync is Respond without waiting for the write, which a failure
// of logs; for the loop.
func (c *Client) RespondAsync(id json.RawMessage, result any, rpcErr *Error, logger *slog.Logger) {
	c.writer.WriteAsync(response{JSONRPC: "2.0", ID: id, Result: result, Error: rpcErr}, logger)
}

// Resolve hands the response r to the request id, and reports whether a
// request waited for it.
func (c *Client) Resolve(id int64, r Reply) bool {
	return c.calls.Resolve(id, r, nil)
}

// Close fails the requests still waiting with err, and refuses new ones
// with it: the agent's output ended.
func (c *Client) Close(err error) {
	c.calls.Close(err)
}

// Pending is a request that was sent.
type Pending struct {
	c    *Client
	id   int64
	call *agentio.Call[Reply]
}

// Await waits for the response, bounded by ctx, and returns its result,
// or its error as an *Error.
func (p *Pending) Await(ctx context.Context) (json.RawMessage, error) {
	r, err := p.c.calls.Await(ctx, p.id, p.call)
	if err != nil {
		return nil, err
	}
	if r.Err != nil {
		return nil, r.Err
	}
	return r.Result, nil
}
