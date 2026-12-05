//go:build unix

package hub_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/httpapi"
	"github.com/coder/agentapi/lib/hub"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/logctx"
	"github.com/coder/agentapi/lib/native/nativetest"
)

// The terminal's WebSocket goes through the hub's proxy, which upgrades
// it past the hub's middleware; a page of another origin can't open it.
func TestHubProxiesTerminalSocket(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithCancel(logctx.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))))
	factory := &nativetest.Factory{}
	srv, err := httpapi.NewServer(ctx, httpapi.ServerConfig{
		AgentType:      instanceapi.AgentTypeClaude,
		Native:         httpapi.NativeConfig{Factory: factory.New, Terminal: true},
		ChatBasePath:   "/chat",
		AllowedHosts:   []string{"*"},
		AllowedOrigins: []string{"*"},
		CWD:            t.TempDir(),
		APIToken:       instanceToken,
	})
	require.NoError(t, err)
	instSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		instSrv.Close()
		_ = srv.Stop(context.Background())
		cancel()
	})
	hubSrv := startHubWith(t, hub.Config{InstanceToken: instanceToken}, false)
	require.Equal(t, http.StatusOK, request(t, http.MethodPost, hubSrv.URL+"/api/instances", hubToken, map[string]string{"url": instSrv.URL}, nil))
	list := instances(t, hubSrv.URL)
	require.Len(t, list, 1)
	socketURL := "ws" + strings.TrimPrefix(hubSrv.URL, "http") + "/i/" + url.PathEscape(list[0].ID) + "/terminal/ws"

	dial := func(header http.Header) (*websocket.Conn, int, error) {
		dialCtx, cancelDial := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelDial()
		conn, resp, err := websocket.Dial(dialCtx, socketURL, &websocket.DialOptions{HTTPHeader: header})
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		if conn != nil {
			t.Cleanup(func() { _ = conn.CloseNow() })
		}
		return conn, status, err
	}

	_, status, err := dial(nil)
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, status, "not signed in to the hub")
	_, status, err = dial(http.Header{"Authorization": {"Bearer " + hubToken}, "Origin": {"https://evil.example"}, "Sec-Fetch-Site": {"cross-site"}})
	require.Error(t, err)
	assert.Equal(t, http.StatusForbidden, status, "a page of another site")
	_, status, err = dial(http.Header{"Authorization": {"Bearer " + hubToken}, "Origin": {"http://127.0.0.1:1"}})
	require.Error(t, err)
	assert.Equal(t, http.StatusForbidden, status, "a page of another port")

	// The hub's own page: the instance gets the hub's call, without the
	// page's origin, and with its token.
	conn, _, err := dial(http.Header{"Authorization": {"Bearer " + hubToken}, "Origin": {hubSrv.URL}, "Sec-Fetch-Site": {"same-origin"}})
	require.NoError(t, err)
	msg, err := json.Marshal(map[string]string{"type": "input", "data": "echo via-$((40+2))-hub\r"})
	require.NoError(t, err)
	require.NoError(t, conn.Write(context.Background(), websocket.MessageText, msg))
	var got strings.Builder
	readCtx, cancelRead := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelRead()
	for !strings.Contains(got.String(), "via-42-hub") {
		_, data, err := conn.Read(readCtx)
		require.NoError(t, err, got.String())
		var out struct {
			Type string `json:"type"`
			Data string `json:"data"`
		}
		require.NoError(t, json.Unmarshal(data, &out))
		decoded, _ := base64.StdEncoding.DecodeString(out.Data)
		got.Write(decoded)
	}
}
