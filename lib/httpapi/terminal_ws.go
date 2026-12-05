package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"github.com/coder/agentapi/lib/shellterm"
)

const (
	// terminalSocketPath is the terminal over a WebSocket: input, resizes
	// and output on one connection. Each keystroke on GET /terminal and
	// POST /terminal/input is a request of its own, which a proxy that
	// authenticates every request (Coder's workspace apps) makes slow.
	terminalSocketPath = "/terminal/ws"
	// terminalSocketReadLimit bounds a message from the client: its keys,
	// as JSON.
	terminalSocketReadLimit = 64 << 10
	// terminalSocketPing is how often the server pings the client, so that
	// proxies don't take the socket for idle and drop it.
	terminalSocketPing = 25 * time.Second
	// terminalSocketWriteTimeout is how long a message to the client may
	// take before the server gives up on it.
	terminalSocketWriteTimeout = 15 * time.Second
)

// The messages on GET /terminal/ws. The client sends "input" (Data, the
// keys) and "resize" (Cols and Rows); the server sends "output" (Data,
// base64; the first message holds the recent output, maybe none), "error"
// (input or a resize failed) and "exit" before it closes the socket.
type (
	terminalSocketRequest struct {
		Type string `json:"type"`
		Data string `json:"data"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}
	terminalSocketOutput struct {
		Type string `json:"type"`
		Data string `json:"data"`
	}
	terminalSocketError struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	terminalSocketExit struct {
		Type   string `json:"type"`
		Reason string `json:"reason"`
	}
)

// serveTerminalSocket serves GET /terminal/ws, which carries what GET
// /terminal, POST /terminal/input and POST /terminal/resize do. The
// middleware authenticated the request, and checked the Origin of a
// browser's upgrade as it checks a POST (httpmw.CrossOriginProtection).
func (t *terminalAPI) serveTerminalSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// The cross-origin check ran already, with --allowed-origins;
		// Accept's own would refuse an allowed origin of another host.
		InsecureSkipVerify: true,
	})
	if err != nil {
		// Accept answered the request.
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(terminalSocketReadLimit)
	// The request's context ends with the handler, not with the socket.
	ctx, cancel := context.WithCancel(t.shutdownCtx)
	defer cancel()

	send := func(msg any) error {
		data, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		writeCtx, cancelWrite := context.WithTimeout(ctx, terminalSocketWriteTimeout)
		defer cancelWrite()
		return conn.Write(writeCtx, websocket.MessageText, data)
	}
	exit := func(reason string) {
		_ = send(terminalSocketExit{Type: "exit", Reason: reason})
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}

	if t.terminal == nil {
		exit(noTerminal)
		return
	}
	history, output, stop, err := t.terminal.Watch()
	if err != nil {
		exit(err.Error())
		return
	}
	defer stop()
	// The first message, also without recent output: the client knows
	// the socket works once it has one.
	if err := send(terminalSocketOutput{Type: "output", Data: base64.StdEncoding.EncodeToString(history)}); err != nil {
		return
	}

	go func() {
		defer cancel()
		t.readTerminalSocket(ctx, conn, send)
	}()
	go func() {
		ticker := time.NewTicker(terminalSocketPing)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pingCtx, cancelPing := context.WithTimeout(ctx, terminalSocketWriteTimeout)
				err := conn.Ping(pingCtx)
				cancelPing()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	for {
		select {
		case data, ok := <-output:
			if !ok {
				if t.terminal.Running() {
					// This connection fell too far behind: the client
					// connects again, for the recent output.
					_ = conn.Close(websocket.StatusTryAgainLater, "fell behind")
					return
				}
				exit("The shell exited.")
				return
			}
			if err := send(terminalSocketOutput{Type: "output", Data: base64.StdEncoding.EncodeToString(data)}); err != nil {
				return
			}
		case <-ctx.Done():
			if t.shutdownCtx.Err() != nil {
				_ = conn.Close(websocket.StatusGoingAway, "the server is stopping")
			}
			return
		}
	}
}

// readTerminalSocket types the client's input and applies its resizes, in
// order, until the socket closes. A failure is told to the client.
func (t *terminalAPI) readTerminalSocket(ctx context.Context, conn *websocket.Conn, send func(any) error) {
	for {
		kind, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var msg terminalSocketRequest
		if kind != websocket.MessageText || json.Unmarshal(data, &msg) != nil {
			_ = conn.Close(websocket.StatusUnsupportedData, "messages are JSON text")
			return
		}
		var failure string
		switch msg.Type {
		case "input":
			err := t.terminal.Write(ctx, []byte(msg.Data))
			switch {
			case err == nil, ctx.Err() != nil:
			case errors.Is(err, shellterm.ErrNotRunning):
				// The output ends with an exit message.
			case errors.Is(err, shellterm.ErrInputStalled):
				failure = "The terminal's program didn't read the input in 10 seconds; part of it may have been typed."
			default:
				failure = err.Error()
			}
		case "resize":
			if msg.Cols < 1 || msg.Cols > 1000 || msg.Rows < 1 || msg.Rows > 1000 {
				failure = "cols and rows must be from 1 to 1000"
			} else if err := t.terminal.Resize(uint16(msg.Cols), uint16(msg.Rows)); err != nil {
				failure = err.Error()
			}
		default:
			failure = "unknown message type " + msg.Type
		}
		if failure != "" {
			if err := send(terminalSocketError{Type: "error", Message: failure}); err != nil {
				return
			}
		}
	}
}
