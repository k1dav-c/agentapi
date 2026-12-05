//go:build unix

package httpapi_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/httpapi"
)

type socketMessage struct {
	Type    string `json:"type"`
	Data    string `json:"data,omitempty"`
	Cols    int    `json:"cols,omitempty"`
	Rows    int    `json:"rows,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// dialTerminal opens /terminal/ws of the server at url with header.
func dialTerminal(t *testing.T, url string, header http.Header) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(url, "http")+"/terminal/ws", &websocket.DialOptions{HTTPHeader: header})
	if conn != nil {
		t.Cleanup(func() { _ = conn.CloseNow() })
	}
	return conn, resp, err
}

// socketEvents reads conn as terminalEvents reads the SSE stream: decoded
// output, "error: <message>" and "exit: <reason>". The first message is
// output, maybe empty.
func socketEvents(t *testing.T, conn *websocket.Conn) <-chan string {
	t.Helper()
	events := make(chan string, 256)
	go func() {
		defer close(events)
		first := true
		for {
			_, data, err := conn.Read(context.Background())
			if err != nil {
				return
			}
			var msg socketMessage
			if json.Unmarshal(data, &msg) != nil {
				events <- "bad message: " + string(data)
				return
			}
			if first && msg.Type != "output" && msg.Type != "exit" {
				events <- "first message: " + msg.Type
			}
			first = false
			switch msg.Type {
			case "output":
				decoded, _ := base64.StdEncoding.DecodeString(msg.Data)
				events <- string(decoded)
			case "error":
				events <- "error: " + msg.Message
			case "exit":
				events <- "exit: " + msg.Reason
			}
		}
	}()
	return events
}

func sendSocket(t *testing.T, conn *websocket.Conn, msg socketMessage) {
	t.Helper()
	data, err := json.Marshal(msg)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, conn.Write(ctx, websocket.MessageText, data))
}

func TestTerminalSocket(t *testing.T) {
	n := terminalServer(t, true)
	conn, _, err := dialTerminal(t, n.url, nil)
	require.NoError(t, err)
	events := socketEvents(t, conn)

	sendSocket(t, conn, socketMessage{Type: "resize", Cols: 120, Rows: 40})
	sendSocket(t, conn, socketMessage{Type: "input", Data: "echo \"size $(stty size)\"\r"})
	waitFor(t, events, "size 40 120")

	// Keys typed one message at a time arrive in order.
	for _, key := range strings.Split("echo ordered-12345\r", "") {
		sendSocket(t, conn, socketMessage{Type: "input", Data: key})
	}
	waitFor(t, events, "ordered-12345\r\n")

	// The SSE stream and another socket share the terminal.
	sse, stopSSE := terminalEvents(t, n.url)
	defer stopSSE()
	waitFor(t, sse, "size 40 120")
	again, _, err := dialTerminal(t, n.url, nil)
	require.NoError(t, err)
	waitFor(t, socketEvents(t, again), "size 40 120")

	sendSocket(t, conn, socketMessage{Type: "resize", Cols: 0, Rows: 40})
	waitFor(t, events, "error: cols and rows must be from 1 to 1000")
	sendSocket(t, conn, socketMessage{Type: "nope"})
	waitFor(t, events, "error: unknown message type nope")

	sendSocket(t, conn, socketMessage{Type: "input", Data: "exit\r"})
	waitFor(t, events, "exit: The shell exited.")
	waitFor(t, sse, "exit: The shell exited.")
}

func TestTerminalSocketLimits(t *testing.T) {
	n := terminalServer(t, true)
	conn, _, err := dialTerminal(t, n.url, nil)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// The first message is output, with data even when there is none.
	_, first, err := conn.Read(ctx)
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(first, &fields))
	assert.Equal(t, "output", fields["type"])
	assert.Contains(t, fields, "data")

	// A message over 64 KiB closes the socket.
	sendSocket(t, conn, socketMessage{Type: "input", Data: strings.Repeat("x", 65<<10)})
	for {
		if _, _, err = conn.Read(ctx); err != nil {
			break
		}
	}
	assert.Equal(t, websocket.StatusMessageTooBig, websocket.CloseStatus(err), err)
}

func TestNoTerminalSocket(t *testing.T) {
	n := terminalServer(t, false)
	conn, _, err := dialTerminal(t, n.url, nil)
	require.NoError(t, err)
	waitFor(t, socketEvents(t, conn), "exit: There is no terminal")
}

func TestTerminalSocketAuth(t *testing.T) {
	const token = "secret-token"
	n := startNativeServerConfig(t, nil, func(config *httpapi.ServerConfig) {
		t.Setenv("SHELL", "/bin/sh")
		config.APIToken = token
		config.Native.Terminal = true
		config.CWD = t.TempDir()
		config.AllowedOrigins = []string{"http://localhost:3000"}
	})

	// A session cookie, as the chat gets.
	req, err := http.NewRequest(http.MethodPost, n.url+"/auth/session", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Len(t, resp.Cookies(), 1)
	cookie := resp.Cookies()[0]
	withCookie := func(origin string) http.Header {
		h := http.Header{}
		h.Set("Cookie", cookie.Name+"="+cookie.Value)
		if origin != "" {
			h.Set("Origin", origin)
		}
		return h
	}

	t.Run("no credentials", func(t *testing.T) {
		_, resp, err := dialTerminal(t, n.url, nil)
		require.Error(t, err)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	})
	t.Run("a page of another site", func(t *testing.T) {
		_, resp, err := dialTerminal(t, n.url, withCookie("https://evil.example"))
		require.Error(t, err)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	})
	t.Run("a page of another site, by fetch metadata", func(t *testing.T) {
		h := withCookie(n.url)
		h.Set("Sec-Fetch-Site", "cross-site")
		_, resp, err := dialTerminal(t, n.url, h)
		require.Error(t, err)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	})
	t.Run("the cookie from the same origin", func(t *testing.T) {
		h := withCookie(n.url)
		h.Set("Sec-Fetch-Site", "same-origin")
		conn, _, err := dialTerminal(t, n.url, h)
		require.NoError(t, err)
		events := socketEvents(t, conn)
		sendSocket(t, conn, socketMessage{Type: "input", Data: "echo cookie-$((40+2))\r"})
		waitFor(t, events, "cookie-42")
	})
	t.Run("an allowed origin", func(t *testing.T) {
		conn, _, err := dialTerminal(t, n.url, withCookie("http://localhost:3000"))
		require.NoError(t, err)
		_ = conn.Close(websocket.StatusNormalClosure, "")
	})
	t.Run("a bearer token without an origin", func(t *testing.T) {
		conn, _, err := dialTerminal(t, n.url, http.Header{"Authorization": {"Bearer " + token}})
		require.NoError(t, err)
		events := socketEvents(t, conn)
		sendSocket(t, conn, socketMessage{Type: "input", Data: "echo bearer-$((40+2))\r"})
		waitFor(t, events, "bearer-42")
	})
	t.Run("a wrong token", func(t *testing.T) {
		_, resp, err := dialTerminal(t, n.url, http.Header{"Authorization": {"Bearer nope"}})
		require.Error(t, err)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	})
}
