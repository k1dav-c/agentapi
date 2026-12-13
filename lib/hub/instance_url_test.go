package hub_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// counting is a server that counts the requests it gets.
func counting(t *testing.T) (*httptest.Server, *atomic.Int32) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// addInstance adds the instance at url by hand, and returns the answer's
// status and error message.
func addInstance(t *testing.T, hubURL, url string) (int, string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"url": url})
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, hubURL+"/api/instances", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+hubToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var refused jsonapi.ErrorBody
	_ = json.NewDecoder(resp.Body).Decode(&refused)
	return resp.StatusCode, refused.Message
}

// An event can't make the hub reach an address it doesn't reach an
// instance at: not a cloud's metadata, not a URL whose query or fragment
// would swallow the path the hub adds, not one with credentials. One on
// the hub's own machine without --allow-loopback-instances is kept, and
// shows the error that says to set it, without a request; a signed-in
// user can't add one either.
func TestHubRefusesInstanceAddresses(t *testing.T) {
	target, calls := counting(t)
	port := target.URL[strings.LastIndex(target.URL, ":"):]
	var logs lockedBuffer
	hubSrv := serveHub(t, hub.Config{InstanceToken: instanceToken, Logger: slog.New(slog.NewTextHandler(&logs, nil))}, true)
	started := func(id, delivery, url string) map[string]any {
		return map[string]any{
			"id": delivery, "type": "instance.started", "created_at": time.Now(),
			"instance": map[string]any{"id": id, "server_id": "s1", "url": url, "agent_type": "claude"},
		}
	}
	for i, url := range []string{
		"http://169.254.169.254/latest/meta-data/#",
		"http://[::ffff:169.254.169.254]" + port,
		"http://[fe80::1]" + port,
		"http://0.0.0.0" + port,
		"http://192.168.1.20:3284/#",
		"http://192.168.1.20:3284/?x=1",
		"http://user:pw@192.168.1.20:3284",
		"ftp://192.168.1.20/",
	} {
		assert.Equal(t, http.StatusBadRequest, postEvent(t, hubSrv.URL, started("evil", "e"+string(rune('a'+i)), url), hubSecret, time.Now()), url)
	}
	assert.Empty(t, instances(t, hubSrv.URL))
	assert.Contains(t, logs.String(), "Refused an instance event with a URL the hub doesn't reach")
	// The same goes for a host and port in place of a URL.
	hostPort := map[string]any{
		"id": "hp", "type": "instance.started", "created_at": time.Now(),
		"instance": map[string]any{"id": "evil", "server_id": "s1", "hostname": "169.254.169.254", "port": 80},
	}
	assert.Equal(t, http.StatusBadRequest, postEvent(t, hubSrv.URL, hostPort, hubSecret, time.Now()))

	for i, url := range []string{target.URL, "http://localhost" + port} {
		id := "local-" + string(rune('a'+i))
		require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, started(id, "l"+id, url), hubSecret, time.Now()), url)
		require.Eventually(t, func() bool {
			for _, instance := range instances(t, hubSrv.URL) {
				if instance.ID == id {
					return instance.Connection == instanceapi.ConnectionUnreachable && strings.Contains(instance.Error, "--allow-loopback-instances")
				}
			}
			return false
		}, 5*time.Second, 10*time.Millisecond, "at once, with the flag to set")
	}
	assert.Equal(t, http.StatusServiceUnavailable, request(t, http.MethodGet, hubSrv.URL+"/i/local-a/status", hubToken, nil, nil))

	status, message := addInstance(t, hubSrv.URL, target.URL)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, message, "--allow-loopback-instances")
	assert.Equal(t, http.StatusBadRequest, request(t, http.MethodPost, hubSrv.URL+"/api/instances", hubToken, map[string]string{"url": "http://169.254.169.254"}, nil))
	assert.Equal(t, http.StatusBadRequest, request(t, http.MethodPost, hubSrv.URL+"/api/instances", hubToken, map[string]string{"url": "http://192.168.1.20:3284/#"}, nil))
	assert.Zero(t, calls.Load(), "no request reached the refused address")
}

// With --allow-loopback-instances the hub reaches an instance on its
// machine; a redirect it answers isn't followed, and the instance's token
// goes nowhere else.
func TestHubFollowsNoInstanceRedirect(t *testing.T) {
	elsewhere, calls := counting(t)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	hubSrv := startHubWith(t, hub.Config{InstanceToken: instanceToken}, true)
	status, message := addInstance(t, hubSrv.URL, redirect.URL)
	assert.Equal(t, http.StatusBadGateway, status)
	assert.Contains(t, message, "307")

	started := map[string]any{
		"id": "r1", "type": "instance.started", "created_at": time.Now(),
		"instance": map[string]any{"id": "moved", "server_id": "s1", "url": redirect.URL, "agent_type": "claude"},
	}
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, started, hubSecret, time.Now()))
	require.Eventually(t, func() bool {
		list := instances(t, hubSrv.URL)
		return len(list) == 1 && strings.Contains(list[0].Error, "307")
	}, 15*time.Second, 20*time.Millisecond)
	assert.Zero(t, calls.Load(), "the redirect isn't followed")
}

// A hub that kept an instance on its own machine and starts again without
// --allow-loopback-instances (an upgrade from before 5.18) says so in its
// log, besides the instance's row.
func TestHubLogsLoopbackInstancesItKept(t *testing.T) {
	target, _ := counting(t)
	statePath := filepath.Join(t.TempDir(), "instances.json")
	before := startHubWith(t, hub.Config{StatePath: statePath}, false)
	started := map[string]any{
		"id": "k1", "type": "instance.started", "created_at": time.Now(),
		"instance": map[string]any{"id": "kept", "server_id": "s1", "url": target.URL, "agent_type": "claude"},
	}
	require.Equal(t, http.StatusNoContent, postEvent(t, before.URL, started, hubSecret, time.Now()))
	killHub(t, before.URL)

	var logs lockedBuffer
	after := serveHub(t, hub.Config{StatePath: statePath, Logger: slog.New(slog.NewTextHandler(&logs, nil))}, true)
	require.Eventually(t, func() bool {
		list := instances(t, after.URL)
		return len(list) == 1 && list[0].Connection == instanceapi.ConnectionUnreachable
	}, 5*time.Second, 10*time.Millisecond)
	assert.Contains(t, logs.String(), "doesn't reach instances on its own machine (loopback) without --allow-loopback-instances")
	assert.Contains(t, logs.String(), "kept ("+target.URL+")")
}
