package hub_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/drift"
	"github.com/coder/agentapi/lib/httpapi"
	"github.com/coder/agentapi/lib/hub"
	"github.com/coder/agentapi/lib/hub/fleetdrift"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/logctx"
	"github.com/coder/agentapi/lib/native/nativetest"
	"github.com/coder/agentapi/lib/webhook"
)

const (
	hubToken = "hub-token"
	// ownKey has postEvent sign with the key of the event's machine.
	ownKey        = "(the machine's own key)"
	instanceToken = "instance-token"
)

// hubs are the hubs the tests run, by URL, for flushHub.
var hubs sync.Map

// startHubWith runs a hub of config and serves it until the test ends,
// when it closes the hub; flushHub writes its files. It signs in with
// hubToken (or none, with NoToken) unless config says otherwise. With run, it follows its instances' summaries (Run); without,
// it follows none, so nothing changes but what the test does.
func startHubWith(t *testing.T, config hub.Config, run bool) *httptest.Server {
	t.Helper()
	if config.Token == "" && !config.NoToken {
		config.Token = hubToken
	}
	// The fake instances listen on loopback; TestHubRefusesInstanceAddresses
	// starts hubs without it (serveHub).
	config.AllowLoopbackInstances = true
	return serveHub(t, config, run)
}

// serveHub is startHubWith with config as it is.
func serveHub(t *testing.T, config hub.Config, run bool) *httptest.Server {
	t.Helper()
	if config.Token == "" && !config.NoToken {
		config.Token = hubToken
	}
	h, err := hub.New(config)
	require.NoError(t, err)
	srv := httptest.NewServer(h.Handler())
	stop := func() {}
	if run {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			h.Run(ctx)
			close(done)
		}()
		stop = func() {
			cancel()
			<-done
		}
	}
	var once sync.Once
	closeHub := func() {
		once.Do(func() {
			srv.Close()
			stop()
			_ = h.Close()
		})
	}
	hubs.Store(srv.URL, &testHub{hub: h, close: closeHub})
	t.Cleanup(closeHub)
	return srv
}

// killHub has the hub at hubURL write its database, then closes it as a
// hub that is killed leaves it, for a test that starts another hub on it
// while the first one's goroutines go on.
func killHub(t *testing.T, hubURL string) {
	t.Helper()
	flushHub(t, hubURL)
	h, ok := hubs.Load(hubURL)
	require.True(t, ok)
	require.NoError(t, h.(*testHub).hub.Kill())
}

// testHub is a hub startHubWith started, and what stops it.
type testHub struct {
	hub   *hub.Hub
	close func()
}

// stopHub stops the hub at hubURL as agentapi hub serve does when it
// stops, for a test that starts another on its database.
func stopHub(t *testing.T, hubURL string) {
	t.Helper()
	h, ok := hubs.Load(hubURL)
	require.True(t, ok)
	h.(*testHub).close()
}

// following is the config of a hub that keeps its instances in statePath
// (none when empty), reaches them with instanceToken, and calls one
// unreachable soon after it fails.
func following(statePath string) hub.Config {
	return hub.Config{InstanceToken: instanceToken, StatePath: statePath, ConnectGrace: 200 * time.Millisecond}
}

// flushHub has the hub at hubURL write its database now: it writes a
// change within a second.
func flushHub(t *testing.T, hubURL string) {
	t.Helper()
	h, ok := hubs.Load(hubURL)
	require.True(t, ok)
	require.NoError(t, h.(*testHub).hub.Flush())
}

// startInstance runs an AgentAPI with a fake native agent that needs
// instanceToken.
func startInstance(t *testing.T) (*httptest.Server, *httpapi.Server) {
	t.Helper()
	return startInstanceOn(t, nil, "")
}

// startInstanceOn runs it on listener (nil is a new one) with the
// instance ID id (empty is <hostname>:<port>).
func startInstanceOn(t *testing.T, listener net.Listener, id string) (*httptest.Server, *httpapi.Server) {
	t.Helper()
	return startInstanceConfig(t, listener, id, nil)
}

// startInstanceConfig is startInstanceOn with change applied to the
// server's config.
func startInstanceConfig(t *testing.T, listener net.Listener, id string, change func(*httpapi.ServerConfig)) (*httptest.Server, *httpapi.Server) {
	t.Helper()
	ctx, cancel := context.WithCancel(logctx.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))))
	factory := &nativetest.Factory{}
	config := httpapi.ServerConfig{
		AgentType:      instanceapi.AgentTypeClaude,
		Native:         httpapi.NativeConfig{Factory: factory.New},
		ChatBasePath:   "/chat",
		AllowedHosts:   []string{"*"},
		AllowedOrigins: []string{"*"},
		CWD:            "/work/api",
		APIToken:       instanceToken,
		Webhook:        webhook.Config{InstanceID: id},
	}
	if change != nil {
		change(&config)
	}
	srv, err := httpapi.NewServer(ctx, config)
	require.NoError(t, err)
	ts := httptest.NewUnstartedServer(srv.Handler())
	if listener != nil {
		_ = ts.Listener.Close()
		ts.Listener = listener
	}
	ts.Start()
	t.Cleanup(func() {
		ts.Close()
		_ = srv.Stop(context.Background())
		cancel()
	})
	return ts, srv
}

func request(t *testing.T, method, url, bearer string, body any, out any) int {
	t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, url, reader)
	require.NoError(t, err)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	if out != nil && resp.StatusCode < 300 {
		require.NoError(t, json.NewDecoder(resp.Body).Decode(out))
	}
	return resp.StatusCode
}

func instances(t *testing.T, hubURL string) []hub.Instance {
	t.Helper()
	var body struct {
		Instances []hub.Instance `json:"instances"`
	}
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubURL+"/api/instances", hubToken, nil, &body))
	return body.Instances
}

// The hub has each instance's agent CLI from its summary, and the page
// updates it through the hub's proxy.
func TestHubAgentCLI(t *testing.T) {
	var version atomic.Value
	version.Store("2.1.300")
	instSrv, _ := startInstanceConfig(t, nil, "", func(config *httpapi.ServerConfig) {
		config.Update.Allowed = true
		config.Native.AgentCLI = httpapi.AgentCLIConfig{
			Version: func(context.Context) string { return version.Load().(string) },
			Update: func(context.Context) error {
				version.Store("2.1.302")
				return nil
			},
		}
	})
	hubSrv := startHubWith(t, following(filepath.Join(t.TempDir(), "instances.json")), true)
	joined := joinInstance(t, hubSrv.URL, instSrv.URL)
	agentCLI := func() *instanceapi.AgentCLI {
		for _, instance := range instances(t, hubSrv.URL) {
			if instance.ID == joined.ID && instance.Summary != nil {
				return instance.Summary.AgentCLI
			}
		}
		return nil
	}
	require.Eventually(t, func() bool {
		cli := agentCLI()
		return cli != nil && cli.Version == "2.1.300"
	}, 10*time.Second, 20*time.Millisecond)
	assert.True(t, agentCLI().Updatable)

	var answered instanceapi.AgentCLI
	require.Equal(t, http.StatusAccepted, request(t, http.MethodPost, hubSrv.URL+"/i/"+joined.ID+"/agent/update", hubToken, map[string]string{"when": "idle"}, &answered))
	require.NotNil(t, answered.Update)
	assert.Equal(t, "2.1.300", answered.Update.From)
	require.Eventually(t, func() bool {
		cli := agentCLI()
		return cli != nil && cli.Update != nil && cli.Update.State == instanceapi.AgentUpdateStateDone
	}, 10*time.Second, 20*time.Millisecond)
	assert.Equal(t, "2.1.302", agentCLI().Version)
	assert.Equal(t, "2.1.302", agentCLI().Update.To)
	assert.Equal(t, http.StatusConflict, request(t, http.MethodDelete, hubSrv.URL+"/i/"+joined.ID+"/agent/update", hubToken, nil, nil), "the instance's answer")
}

// The hub keeps each instance's protocol drift from its summary, as the
// page's Maintenance card reads it.
func TestHubDrift(t *testing.T) {
	collector := drift.New(nil)
	instSrv, _ := startInstanceConfig(t, nil, "", func(config *httpapi.ServerConfig) {
		config.Native.Drift = collector
	})
	statePath := filepath.Join(t.TempDir(), "instances.json")
	hubSrv := startHubWith(t, following(statePath), true)
	joined := joinInstance(t, hubSrv.URL, instSrv.URL)
	driftOf := func() []agentstate.DriftEntry {
		for _, instance := range instances(t, hubSrv.URL) {
			if instance.ID == joined.ID && instance.Summary != nil {
				return instance.Summary.Drift
			}
		}
		return nil
	}
	require.Eventually(t, func() bool {
		for _, instance := range instances(t, hubSrv.URL) {
			if instance.ID == joined.ID && instance.Summary != nil {
				return true
			}
		}
		return false
	}, 10*time.Second, 20*time.Millisecond)
	assert.Empty(t, driftOf())

	collector.Record(agentstate.DriftUnknown, "claude", "2.1.346", "rate_limit_event_v2", 1)
	require.Eventually(t, func() bool { return len(driftOf()) == 1 }, 10*time.Second, 20*time.Millisecond)
	got := driftOf()[0]
	assert.Equal(t, agentstate.DriftUnknown, got.Kind)
	assert.Equal(t, "claude", got.Agent)
	assert.Equal(t, "2.1.346", got.Version)
	assert.Equal(t, "rate_limit_event_v2", got.Key)

	// The browsers get it as the drift event, which a hub that starts again
	// still has without the instance.
	driftEvent := func(hubURL string) []fleetdrift.FleetDriftEntry {
		var body fleetdrift.FleetDrift
		require.NoError(t, json.Unmarshal([]byte(firstEvent(t, hubURL, "drift")), &body))
		return body.Entries
	}
	require.Eventually(t, func() bool { return len(driftEvent(hubSrv.URL)) == 1 }, 10*time.Second, 50*time.Millisecond)
	stopHub(t, hubSrv.URL)
	instSrv.Close()
	again := startHubWith(t, following(statePath), false)
	kept := driftEvent(again.URL)
	require.Len(t, kept, 1)
	assert.Equal(t, joined.ID, kept[0].InstanceID)
	assert.Equal(t, "rate_limit_event_v2", kept[0].Key)
	assert.Equal(t, 1, kept[0].Count)
}

// firstEvent is the data of the first event named event of the stream of
// the hub at hubURL, which it then closes.
func firstEvent(t *testing.T, hubURL, event string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hubURL+"/api/events", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+hubToken)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	name := ""
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: ") && name == event:
			return strings.TrimPrefix(line, "data: ")
		}
	}
	t.Fatalf("no %s event", event)
	return ""
}

// The instances join with their webhook; the hub follows their summaries
// and passes the browser's requests on with their token.
func TestHub(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "hub", "instances.json")
	// Started first, stopped last: the hubs' summary streams end first.
	instSrv, _ := startInstance(t)
	hubSrv := startHubWith(t, following(statePath), true)

	// What agentapi hub join does to a running instance.
	webhook := map[string]any{
		"url": hubSrv.URL + "/hooks", "timeout_seconds": 5, "max_attempts": 3,
		"events": []string{"instance.*", "task.*"}, "secret": thisMachine(t, hubSrv.URL), "public_url": instSrv.URL,
	}
	require.Equal(t, http.StatusOK, request(t, http.MethodPut, instSrv.URL+"/webhook", instanceToken, webhook, nil))

	var joined hub.Instance
	require.Eventually(t, func() bool {
		list := instances(t, hubSrv.URL)
		if len(list) == 1 && list[0].Connection == instanceapi.ConnectionConnected {
			joined = list[0]
			return true
		}
		return false
	}, 10*time.Second, 20*time.Millisecond)
	assert.Equal(t, instSrv.URL, joined.URL)
	assert.Equal(t, "api", joined.Name)
	assert.Equal(t, hub.SourceWebhook, joined.Source)
	require.NotNil(t, joined.Summary)
	assert.Empty(t, joined.Token, "the browser never gets a token")
	assert.Equal(t, instanceapi.StateIdle, joined.State)
	// Who it is, as it says: the hub keeps all of it.
	assert.Equal(t, os.Getpid(), joined.PID)
	assert.NotEmpty(t, joined.Version)
	assert.Equal(t, instanceapi.TransportNative, joined.Transport)

	// The browser reaches the instance through the hub, which sends the
	// instance's token, not the browser's credentials.
	id := joined.ID
	var status convstate.StatusChangeBody
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubSrv.URL+"/i/"+id+"/status", hubToken, nil, &status))
	assert.Equal(t, joined.ServerID, status.ServerID)
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodGet, hubSrv.URL+"/i/"+id+"/status", "", nil, nil), "not signed in")
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodGet, hubSrv.URL+"/i/"+id+"/status", instanceToken, nil, nil), "the instance's token isn't the hub's")
	assert.Equal(t, http.StatusNotFound, request(t, http.MethodGet, hubSrv.URL+"/i/nope/status", hubToken, nil, nil))
	req, err := http.NewRequest(http.MethodGet, hubSrv.URL+"/i/nope/status", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+hubToken)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	refused, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, err)
	assert.JSONEq(t, `{"code": "not_found", "message": "no such instance", "error": "no such instance"}`, string(refused), "the hub's errors have jsonapi's shape")
	// As a browser escapes it (encodeURIComponent).
	escaped := strings.ReplaceAll(url.PathEscape(id), ":", "%3A")
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubSrv.URL+"/i/"+escaped+"/status", hubToken, nil, nil))

	// The database keeps the instance, readable by its owner only.
	flushHub(t, hubSrv.URL)
	info, err := os.Stat(filepath.Join(filepath.Dir(statePath), "hub.db"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	// The browser's stream: the instances, then their changes.
	events := openEvents(t, hubSrv.URL+"/api/events")
	first := next(t, events)
	require.Equal(t, "instances", first.event)
	assert.Contains(t, first.data, id)
	require.Equal(t, http.StatusOK, request(t, http.MethodPost, hubSrv.URL+"/i/"+id+"/message", hubToken, map[string]string{"content": "hello", "type": "user"}, nil))
	for {
		e := next(t, events)
		if e.event != "instance" {
			continue
		}
		var changed hub.Instance
		require.NoError(t, json.Unmarshal([]byte(e.data), &changed))
		if changed.Summary != nil && changed.Summary.Task != nil {
			assert.Equal(t, "hello", changed.Summary.Task.Prompt)
			assert.Equal(t, instanceapi.StateOf(changed.Connection, changed.Summary, ""), changed.State, "the state comes with every change")
			break
		}
	}

	// A hub that starts again knows the instance.
	killHub(t, hubSrv.URL)
	again := startHubWith(t, following(statePath), true)
	require.Eventually(t, func() bool {
		list := instances(t, again.URL)
		return len(list) == 1 && list[0].Connection == instanceapi.ConnectionConnected
	}, 10*time.Second, 20*time.Millisecond)

	// Forgetting it.
	require.Equal(t, http.StatusNoContent, request(t, http.MethodDelete, again.URL+"/api/instances/"+id, hubToken, nil, nil))
	assert.Empty(t, instances(t, again.URL))
}

// sign signs body as an AgentAPI does at time at.
func sign(body []byte, secret string, at time.Time) (string, string) {
	timestamp := strconv.FormatInt(at.Unix(), 10)
	return timestamp, instanceapi.Sign(secret, timestamp, body)
}

func postEvent(t *testing.T, hubURL string, event map[string]any, secret string, at time.Time) int {
	t.Helper()
	_, status := postEventBody(t, hubURL, event, secret, at)
	return status
}

// machineKeys are the keys machineKey got, by hub URL and machine.
var machineKeys sync.Map

// machineKey is machine's key on the hub at hubURL, which it joins the
// first time. The key is forgotten when the test ends: a later test's hub
// can get the same port, and doesn't know it.
func machineKey(t *testing.T, hubURL, machine string) string {
	t.Helper()
	if key, ok := machineKeys.Load(hubURL + " " + machine); ok {
		return key.(string)
	}
	key, status := joinMachine(t, hubURL, machine, machine)
	require.Equal(t, http.StatusOK, status)
	machineKeys.Store(hubURL+" "+machine, key)
	t.Cleanup(func() { machineKeys.Delete(hubURL + " " + machine) })
	return key
}

// thisMachine is machineKey for the machine the tests run on, as the
// instances they start report it.
func thisMachine(t *testing.T, hubURL string) string {
	t.Helper()
	hostname, err := os.Hostname()
	require.NoError(t, err)
	return machineKey(t, hubURL, hostname)
}

// eventMachine is the machine whose key signs the event body.
func eventMachine(t *testing.T, body []byte) string {
	t.Helper()
	var event struct {
		Instance instanceapi.WebhookInstance `json:"instance"`
	}
	require.NoError(t, json.Unmarshal(body, &event))
	machine, err := instanceapi.ClaimedMachine(event.Instance)
	require.NoError(t, err)
	return machine
}

// postEventBody is postEvent with the hub's answer.
func postEventBody(t *testing.T, hubURL string, event map[string]any, secret string, at time.Time) ([]byte, int) {
	t.Helper()
	// As an instance of this machine sends it: the hub takes an event for
	// an instance it knows only from that instance's machine.
	if instance, ok := event["instance"].(map[string]any); ok {
		if id, _ := instance["id"].(string); !strings.HasPrefix(id, instanceapi.HostInstancePrefix) && instance["hostname"] == nil {
			hostname, _ := os.Hostname()
			instance["hostname"] = hostname
		}
	}
	body, err := json.Marshal(event)
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, hubURL+"/hooks", bytes.NewReader(body))
	require.NoError(t, err)
	if secret == ownKey {
		secret = machineKey(t, hubURL, eventMachine(t, body))
	}
	timestamp, signature := sign(body, secret, at)
	req.Header.Set("X-AgentAPI-Timestamp", timestamp)
	req.Header.Set("X-AgentAPI-Signature-256", signature)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	answer, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return answer, resp.StatusCode
}

// Only signed, recent events count: an event names the URL the hub sends
// an instance token to.
func TestHubWebhookSignature(t *testing.T) {
	hubSrv := startHubWith(t, following(""), true)
	event := func(id, typ string) map[string]any {
		return map[string]any{
			"id": id, "type": typ, "created_at": time.Now(),
			"instance": map[string]any{"id": "dev-1:3284", "server_id": "s1", "url": "http://127.0.0.1:1", "agent_type": "claude"},
		}
	}
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, hubSrv.URL, event("e1", "instance.started"), "wrong", time.Now()))
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, hubSrv.URL, event("e2", "instance.started"), ownKey, time.Now().Add(-time.Hour)), "too old")
	assert.Empty(t, instances(t, hubSrv.URL))

	assert.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, event("e3", "instance.started"), ownKey, time.Now()))
	list := instances(t, hubSrv.URL)
	require.Len(t, list, 1)
	assert.Equal(t, "http://127.0.0.1:1", list[0].URL)
	require.Eventually(t, func() bool {
		return instances(t, hubSrv.URL)[0].Connection == instanceapi.ConnectionUnreachable
	}, 10*time.Second, 20*time.Millisecond, "nothing listens there")

	// The same delivery again changes nothing; instance.stopped stops it.
	stopped := event("e3", "instance.stopped")
	assert.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, stopped, ownKey, time.Now()))
	assert.NotEqual(t, instanceapi.ConnectionStopped, instances(t, hubSrv.URL)[0].Connection, "a replayed delivery")
	assert.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, event("e4", "instance.stopped"), ownKey, time.Now()))
	assert.Equal(t, instanceapi.ConnectionStopped, instances(t, hubSrv.URL)[0].Connection)
}

// An event without a delivery ID can't be told from a copy of it, which
// would work again for the 10 minutes its signature holds: the hub refuses
// it, and every copy.
func TestHubRefusesEventsWithoutDeliveryID(t *testing.T) {
	var logs lockedBuffer
	h, err := hub.New(hub.Config{Token: hubToken, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	require.NoError(t, err)
	hubSrv := httptest.NewServer(h.Handler())
	t.Cleanup(hubSrv.Close)

	at := time.Now()
	captured := map[string]any{
		"type": "instance.started", "created_at": at,
		"instance": map[string]any{"id": "dev-1:3284", "server_id": "s1", "url": "http://127.0.0.1:1", "agent_type": "claude"},
	}
	for range 2 {
		assert.Equal(t, http.StatusBadRequest, postEvent(t, hubSrv.URL, captured, ownKey, at))
	}
	assert.Empty(t, instances(t, hubSrv.URL))
	check := map[string]any{"type": "webhook.test", "created_at": at, "instance": map[string]any{"id": "agentapi-hub-join-check"}}
	assert.Equal(t, http.StatusBadRequest, postEvent(t, hubSrv.URL, check, ownKey, at))
	assert.Equal(t, 3, strings.Count(logs.String(), "Refused an event without a delivery ID"))
}

// An instance that isn't listening yet when its first event comes (it is
// starting) is connecting, not unreachable, until it does; one that never
// does is unreachable once the connect grace is over.
func TestHubConnectGrace(t *testing.T) {
	hubSrv := startHubWith(t, hub.Config{InstanceToken: instanceToken, ConnectGrace: 3 * time.Second}, true)
	// A port nothing listens on yet.
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := reserved.Addr().String()
	require.NoError(t, reserved.Close())
	started := map[string]any{
		"id": "e1", "type": "instance.started", "created_at": time.Now(),
		"instance": map[string]any{"id": "dev-1:3284", "server_id": "s1", "url": "http://" + addr, "agent_type": "claude"},
	}
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, started, ownKey, time.Now()))

	// It starts a moment later; until then it is connecting.
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		assert.Equal(t, instanceapi.ConnectionConnecting, instances(t, hubSrv.URL)[0].Connection)
		time.Sleep(50 * time.Millisecond)
	}
	listener, err := net.Listen("tcp", addr)
	require.NoError(t, err)
	startInstanceOn(t, listener, "dev-1:3284")
	// Stopped before the instance closes (cleanups run last first): its
	// server waits for the hub's stream to end. With the instance's own
	// server ID, which the hub took from its summary.
	t.Cleanup(func() {
		serverID := ""
		for _, instance := range instances(t, hubSrv.URL) {
			if instance.ID == "dev-1:3284" {
				serverID = instance.ServerID
			}
		}
		stopped := map[string]any{"id": "e3", "type": "instance.stopped", "created_at": time.Now(), "instance": map[string]any{"id": "dev-1:3284", "server_id": serverID, "url": "http://" + addr}}
		assert.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, stopped, ownKey, time.Now()))
	})
	require.Eventually(t, func() bool {
		connection := instances(t, hubSrv.URL)[0].Connection
		assert.NotEqual(t, instanceapi.ConnectionUnreachable, connection)
		return connection == instanceapi.ConnectionConnected
	}, 10*time.Second, 50*time.Millisecond)

	// One that never listens is unreachable after the grace.
	other := map[string]any{
		"id": "e2", "type": "instance.started", "created_at": time.Now(),
		"instance": map[string]any{"id": "dev-2:3284", "server_id": "s2", "url": "http://127.0.0.1:1", "agent_type": "codex"},
	}
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, other, ownKey, time.Now()))
	connection := func() instanceapi.Connection {
		for _, instance := range instances(t, hubSrv.URL) {
			if instance.ID == "dev-2:3284" {
				return instance.Connection
			}
		}
		return ""
	}
	time.Sleep(time.Second)
	assert.Equal(t, instanceapi.ConnectionConnecting, connection(), "within the grace")
	require.Eventually(t, func() bool { return connection() == instanceapi.ConnectionUnreachable }, 20*time.Second, 100*time.Millisecond)
}

// joinInstance has a running AgentAPI join the hub, as agentapi hub join
// does, and returns it once the hub follows it.
func joinInstance(t *testing.T, hubURL, instanceURL string) hub.Instance {
	t.Helper()
	webhook := map[string]any{
		"url": hubURL + "/hooks", "timeout_seconds": 5, "max_attempts": 3,
		"events": []string{"instance.*"}, "secret": thisMachine(t, hubURL), "public_url": instanceURL,
	}
	require.Equal(t, http.StatusOK, request(t, http.MethodPut, instanceURL+"/webhook", instanceToken, webhook, nil))
	var joined hub.Instance
	require.Eventually(t, func() bool {
		list := instances(t, hubURL)
		if len(list) == 1 && list[0].Connection == instanceapi.ConnectionConnected {
			joined = list[0]
			return true
		}
		return false
	}, 10*time.Second, 20*time.Millisecond)
	return joined
}

// Another AgentAPI that answers at an instance's URL (the address went to
// another machine) isn't taken for it: the hub shows why, and doesn't send
// it the instance's requests.
func TestHubOtherInstanceAnswers(t *testing.T) {
	instSrv, _ := startInstance(t)
	hubSrv := startHubWith(t, following(""), true)
	started := map[string]any{
		"id": "o1", "type": "instance.started", "created_at": time.Now(),
		"instance": map[string]any{"id": "dev-1:3284", "server_id": "s1", "url": instSrv.URL, "agent_type": "claude"},
	}
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, started, ownKey, time.Now()))
	var shown hub.Instance
	require.Eventually(t, func() bool {
		shown = instances(t, hubSrv.URL)[0]
		return shown.Connection == instanceapi.ConnectionUnreachable
	}, 10*time.Second, 20*time.Millisecond)
	assert.Contains(t, shown.Error, "another AgentAPI answers at this URL")
	assert.Nil(t, shown.Summary, "not the other one's summary")
	assert.Equal(t, "s1", shown.ServerID)
	assert.Equal(t, instanceapi.StateUnreachable, shown.State)
	assert.Equal(t, http.StatusBadGateway, request(t, http.MethodGet, hubSrv.URL+"/i/dev-1:3284/status", hubToken, nil, nil))
}

// Two AgentAPIs with the same instance ID (machines with the same name):
// the hub keeps the one it follows instead of switching at each heartbeat.
func TestHubKeepsTheRunItFollows(t *testing.T) {
	instSrv, _ := startInstance(t)
	hubSrv := startHubWith(t, following(""), true)
	joined := joinInstance(t, hubSrv.URL, instSrv.URL)

	twin := func(id, typ string) map[string]any {
		return map[string]any{
			"id": id, "type": typ, "created_at": time.Now(),
			"instance": map[string]any{"id": joined.ID, "server_id": "twin", "url": "http://127.0.0.1:1", "agent_type": "claude"},
		}
	}
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, twin("t1", "instance.heartbeat"), ownKey, time.Now()))
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, twin("t2", "instance.stopped"), ownKey, time.Now()))
	kept := instances(t, hubSrv.URL)[0]
	assert.Equal(t, instSrv.URL, kept.URL)
	assert.Equal(t, joined.ServerID, kept.ServerID)
	assert.Equal(t, instanceapi.ConnectionConnected, kept.Connection)

	// Once the one it follows stopped, the other is the instance; but an
	// instance.stopped is no sign its URL is dead (anyone with the secret
	// can send one): the hub tries that URL first, and stays while the
	// instance answers there.
	stopped := map[string]any{
		"id": "s1", "type": "instance.stopped", "created_at": time.Now(),
		"instance": map[string]any{"id": joined.ID, "server_id": joined.ServerID, "url": instSrv.URL},
	}
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, stopped, ownKey, time.Now()))
	require.Equal(t, instanceapi.ConnectionStopped, instances(t, hubSrv.URL)[0].Connection)
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, twin("t3", "instance.heartbeat"), ownKey, time.Now()))
	require.Eventually(t, func() bool {
		return instances(t, hubSrv.URL)[0].Connection == instanceapi.ConnectionConnected
	}, 10*time.Second, 20*time.Millisecond, "it still answers")
	kept = instances(t, hubSrv.URL)[0]
	assert.Equal(t, instSrv.URL, kept.URL)
	assert.Equal(t, joined.ServerID, kept.ServerID)

	// Gone for real: once the hub fails there, the other's next event
	// moves it.
	stopped["id"] = "s2"
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, stopped, ownKey, time.Now()))
	_ = instSrv.Listener.Close()
	instSrv.CloseClientConnections()
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, twin("t4", "instance.heartbeat"), ownKey, time.Now()))
	require.Eventually(t, func() bool {
		return instances(t, hubSrv.URL)[0].Connection == instanceapi.ConnectionUnreachable
	}, 10*time.Second, 20*time.Millisecond)
	assert.Equal(t, instSrv.URL, instances(t, hubSrv.URL)[0].URL, "not before it failed there")
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, twin("t5", "instance.heartbeat"), ownKey, time.Now()))
	moved := instances(t, hubSrv.URL)[0]
	assert.Equal(t, "http://127.0.0.1:1", moved.URL)
	assert.Equal(t, "twin", moved.ServerID)
}

// elsewhere serves another URL and counts the requests it got: the hub
// must send it nothing of an instance it doesn't move there.
func elsewhere(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	var got atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		got.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &got
}

// A signed event moves no instance the hub follows, whatever run it names:
// the hub would send that URL the instance's token, and the user's
// messages and approvals. An instance.* event that names no run is
// refused; AgentAPI has named it since 1.0.
func TestHubEventsDontMoveAFollowedInstance(t *testing.T) {
	instSrv, _ := startInstance(t)
	hubSrv := startHubWith(t, following(""), true)
	joined := joinInstance(t, hubSrv.URL, instSrv.URL)
	otherURL, got := elsewhere(t)

	event := func(id, typ, instanceID, serverID string) map[string]any {
		instance := map[string]any{"id": instanceID, "url": otherURL, "agent_type": "claude"}
		if serverID != "" {
			instance["server_id"] = serverID
		}
		return map[string]any{"id": id, "type": typ, "created_at": time.Now(), "instance": instance}
	}
	for i, typ := range []string{"instance.heartbeat", "instance.started", "instance.stopped"} {
		assert.Equal(t, http.StatusBadRequest, postEvent(t, hubSrv.URL, event("n"+strconv.Itoa(i), typ, joined.ID, ""), ownKey, time.Now()), typ)
	}
	assert.Equal(t, http.StatusBadRequest, postEvent(t, hubSrv.URL, event("n9", "instance.started", "dev-9:3284", ""), ownKey, time.Now()))
	assert.Len(t, instances(t, hubSrv.URL), 1, "nor added")

	// Its own run, or another, at another URL.
	assert.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, event("r1", "instance.heartbeat", joined.ID, joined.ServerID), ownKey, time.Now()))
	assert.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, event("r2", "instance.started", joined.ID, "other"), ownKey, time.Now()))

	kept := instances(t, hubSrv.URL)[0]
	assert.Equal(t, instSrv.URL, kept.URL)
	assert.Equal(t, joined.ServerID, kept.ServerID)
	assert.Equal(t, instanceapi.ConnectionConnected, kept.Connection)
	assert.Equal(t, http.StatusOK, request(t, http.MethodGet, hubSrv.URL+"/i/"+joined.ID+"/status", hubToken, nil, nil))
	assert.Never(t, func() bool { return got.Load() > 0 }, 300*time.Millisecond, 20*time.Millisecond, "nothing went to the other URL")
}

// An AgentAPI whose machine got another address (DHCP, after its
// workspace restarted) names it in its next heartbeat ({ip} in its public
// URL). The hub keeps the URL it reaches while that answers; once it
// stopped answering, the heartbeat moves the instance to the new one.
func TestHubFollowsANewAddress(t *testing.T) {
	oldSrv, inst := startInstanceOn(t, nil, "dev-1:3285")
	hubSrv := startHubWith(t, following(""), true)
	joined := joinInstance(t, hubSrv.URL, oldSrv.URL)
	// The same AgentAPI at its new address.
	newSrv := httptest.NewServer(inst.Handler())
	t.Cleanup(newSrv.Close)
	// Stopped before newSrv closes (cleanups run last first): its server
	// waits for the hub's stream to end.
	t.Cleanup(func() {
		stopped := map[string]any{"id": "d9", "type": "instance.stopped", "created_at": time.Now(), "instance": map[string]any{"id": joined.ID, "server_id": joined.ServerID, "url": newSrv.URL}}
		assert.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, stopped, ownKey, time.Now()))
	})
	heartbeat := func(id string) map[string]any {
		return map[string]any{
			"id": id, "type": "instance.heartbeat", "created_at": time.Now(),
			"instance": map[string]any{"id": joined.ID, "server_id": joined.ServerID, "url": newSrv.URL, "agent_type": "claude"},
			"data":     map[string]any{"heartbeat_seconds": 60},
		}
	}

	// While the old address answers, the hub stays there.
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, heartbeat("d1"), ownKey, time.Now()))
	kept := instances(t, hubSrv.URL)[0]
	assert.Equal(t, oldSrv.URL, kept.URL)
	assert.Equal(t, instanceapi.ConnectionConnected, kept.Connection)

	// The old address is gone.
	_ = oldSrv.Listener.Close()
	oldSrv.CloseClientConnections()
	require.Eventually(t, func() bool {
		return instances(t, hubSrv.URL)[0].Connection == instanceapi.ConnectionUnreachable
	}, 10*time.Second, 20*time.Millisecond)

	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, heartbeat("d2"), ownKey, time.Now()))
	var moved hub.Instance
	require.Eventually(t, func() bool {
		moved = instances(t, hubSrv.URL)[0]
		return moved.Connection == instanceapi.ConnectionConnected
	}, 10*time.Second, 20*time.Millisecond)
	assert.Equal(t, newSrv.URL, moved.URL)
	assert.Equal(t, joined.ServerID, moved.ServerID, "the same run")
	assert.Empty(t, moved.Error)
	assert.Len(t, instances(t, hubSrv.URL), 1, "moved, not added")
	assert.Equal(t, http.StatusOK, request(t, http.MethodGet, hubSrv.URL+"/i/"+joined.ID+"/status", hubToken, nil, nil), "requests go to the new address")
}

// gatedInstance serves an AgentAPI whose summary stream (GET /events) can
// be held: while hold is set, a stream the hub opens waits, unanswered,
// until release (or the hub gives up): the hub connects, and doesn't
// reach it yet.
type gatedInstance struct {
	*httptest.Server
	inst    *httpapi.Server
	hold    atomic.Bool
	release chan struct{}
}

func startGatedInstance(t *testing.T) *gatedInstance {
	t.Helper()
	_, inst := startInstanceOn(t, nil, "dev-1:3285")
	g := &gatedInstance{inst: inst, release: make(chan struct{})}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/events" && g.hold.Load() {
			select {
			case <-g.release:
			case <-r.Context().Done():
				return
			}
		}
		inst.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(g.Close)
	return g
}

// hijack is a heartbeat of another machine that has the hub's secret,
// for the instance joined, with its own URL.
func hijack(id string, joined hub.Instance, url string) map[string]any {
	return map[string]any{
		"id": id, "type": "instance.heartbeat", "created_at": time.Now(),
		"instance": map[string]any{"id": joined.ID, "server_id": joined.ServerID, "url": url, "agent_type": "claude"},
		"data":     map[string]any{"heartbeat_seconds": 60},
	}
}

// A machine that has the hub's secret can't take over another's instance
// while the hub connects to it after it restarted: the hub follows it
// where it last reached it, sends nothing through the proxy until it
// reaches it there, and nothing to the other URL.
func TestHubRestartRefusesAMove(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "instances.json")
	inst := startGatedInstance(t)
	first := startHubWith(t, following(statePath), true)
	joined := joinInstance(t, first.URL, inst.URL)
	otherURL, got := elsewhere(t)
	killHub(t, first.URL)

	inst.hold.Store(true)
	again := startHubWith(t, hub.Config{InstanceToken: instanceToken, StatePath: statePath, ConnectGrace: 5 * time.Second}, true)
	require.Equal(t, instanceapi.ConnectionConnecting, instances(t, again.URL)[0].Connection)
	assert.Equal(t, http.StatusNoContent, postEvent(t, again.URL, hijack("h1", joined, otherURL), ownKey, time.Now()))
	kept := instances(t, again.URL)[0]
	assert.Equal(t, inst.URL, kept.URL)
	assert.Equal(t, instanceapi.ConnectionConnecting, kept.Connection)
	assert.Equal(t, http.StatusServiceUnavailable, request(t, http.MethodGet, again.URL+"/i/"+joined.ID+"/status", hubToken, nil, nil), "not connected yet")

	close(inst.release)
	require.Eventually(t, func() bool {
		return instances(t, again.URL)[0].Connection == instanceapi.ConnectionConnected
	}, 10*time.Second, 20*time.Millisecond)
	assert.Equal(t, inst.URL, instances(t, again.URL)[0].URL)
	assert.Equal(t, http.StatusOK, request(t, http.MethodGet, again.URL+"/i/"+joined.ID+"/status", hubToken, nil, nil))
	assert.Never(t, func() bool { return got.Load() > 0 }, 300*time.Millisecond, 20*time.Millisecond, "nothing went to the other URL")
}

// Nor while its summary stream dropped and the hub connects again, within
// the connect grace.
func TestHubStreamDropRefusesAMove(t *testing.T) {
	inst := startGatedInstance(t)
	hubSrv := startHubWith(t, hub.Config{InstanceToken: instanceToken, ConnectGrace: 5 * time.Second}, true)
	joined := joinInstance(t, hubSrv.URL, inst.URL)
	otherURL, got := elsewhere(t)

	inst.hold.Store(true)
	inst.CloseClientConnections()
	require.Eventually(t, func() bool {
		return instances(t, hubSrv.URL)[0].Connection == instanceapi.ConnectionConnecting
	}, 10*time.Second, 20*time.Millisecond)
	assert.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, hijack("h1", joined, otherURL), ownKey, time.Now()))
	assert.Equal(t, inst.URL, instances(t, hubSrv.URL)[0].URL)
	assert.Equal(t, http.StatusServiceUnavailable, request(t, http.MethodGet, hubSrv.URL+"/i/"+joined.ID+"/status", hubToken, nil, nil))

	close(inst.release)
	require.Eventually(t, func() bool {
		return instances(t, hubSrv.URL)[0].Connection == instanceapi.ConnectionConnected
	}, 10*time.Second, 20*time.Millisecond)
	assert.Equal(t, inst.URL, instances(t, hubSrv.URL)[0].URL)
	assert.Never(t, func() bool { return got.Load() > 0 }, 300*time.Millisecond, 20*time.Millisecond, "nothing went to the other URL")
}

// An instance moved to a URL that doesn't answer as it gets nothing
// through the proxy there: only the hub's watch, which waits for its
// summary.
func TestHubProxyWaitsForAMovedInstance(t *testing.T) {
	inst, _ := startInstanceOn(t, nil, "dev-1:3285")
	hubSrv := startHubWith(t, following(""), true)
	joined := joinInstance(t, hubSrv.URL, inst.URL)
	var mu sync.Mutex
	var paths []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(other.Close)

	_ = inst.Listener.Close()
	inst.CloseClientConnections()
	require.Eventually(t, func() bool {
		return instances(t, hubSrv.URL)[0].Connection == instanceapi.ConnectionUnreachable
	}, 10*time.Second, 20*time.Millisecond)
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, hijack("m1", joined, other.URL), ownKey, time.Now()))
	assert.Equal(t, other.URL, instances(t, hubSrv.URL)[0].URL, "its URL is dead: it moves")
	for _, path := range []string{"/status", "/message", "/update"} {
		assert.Equal(t, http.StatusServiceUnavailable, request(t, http.MethodGet, hubSrv.URL+"/i/"+joined.ID+path, hubToken, nil, nil), path)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, path := range paths {
		assert.Equal(t, "/events", path, "only the hub's watch")
	}
}

// An instance added by hand stays at its URL: no event moves it, not even
// while the hub can't reach it.
func TestHubAddedInstanceStays(t *testing.T) {
	instSrv, _ := startInstance(t)
	hubSrv := startHubWith(t, following(""), true)
	var added hub.Instance
	require.Equal(t, http.StatusOK, request(t, http.MethodPost, hubSrv.URL+"/api/instances", hubToken, map[string]string{"url": instSrv.URL, "token": instanceToken}, &added))
	otherURL, got := elsewhere(t)
	// Gone, as far as the hub can tell (Close would wait for the hub's
	// stream to end).
	_ = instSrv.Listener.Close()
	instSrv.CloseClientConnections()
	require.Eventually(t, func() bool {
		return instances(t, hubSrv.URL)[0].Connection == instanceapi.ConnectionUnreachable
	}, 10*time.Second, 20*time.Millisecond)

	heartbeat := map[string]any{
		"id": "m1", "type": "instance.heartbeat", "created_at": time.Now(),
		"instance": map[string]any{"id": added.ID, "server_id": "another-run", "url": otherURL, "agent_type": "claude"},
	}
	assert.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, heartbeat, ownKey, time.Now()))
	kept := instances(t, hubSrv.URL)[0]
	assert.Equal(t, instSrv.URL, kept.URL)
	assert.Equal(t, hub.SourceManual, kept.Source)
	assert.Never(t, func() bool { return got.Load() > 0 }, 300*time.Millisecond, 20*time.Millisecond, "nothing went to the other URL")
}

// An instance added by its URL, with its own token.
func TestHubAddInstance(t *testing.T) {
	instSrv, _ := startInstance(t)
	hubSrv := startHubWith(t, following(""), true)
	assert.Equal(t, http.StatusBadRequest, request(t, http.MethodPost, hubSrv.URL+"/api/instances", hubToken, map[string]string{"url": "ftp://x"}, nil))
	var added hub.Instance
	require.Equal(t, http.StatusOK, request(t, http.MethodPost, hubSrv.URL+"/api/instances", hubToken, map[string]string{"url": instSrv.URL + "/", "token": instanceToken}, &added))
	assert.Equal(t, hub.SourceManual, added.Source)
	assert.Equal(t, instSrv.URL, added.URL)
	assert.Empty(t, added.Token)
	require.Eventually(t, func() bool {
		list := instances(t, hubSrv.URL)
		return len(list) == 1 && list[0].Connection == instanceapi.ConnectionConnected
	}, 10*time.Second, 20*time.Millisecond)
}

// Signing in trades the hub token for a cookie, which the hub's pages and
// the proxy accept.
func TestHubSession(t *testing.T) {
	hubSrv := startHubWith(t, following(""), true)
	var session map[string]bool
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubSrv.URL+"/api/session", "", nil, &session))
	assert.False(t, session["authenticated"])
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodPost, hubSrv.URL+"/api/session", "", map[string]string{"token": "wrong"}, nil))

	body, _ := json.Marshal(map[string]string{"token": hubToken})
	resp, err := http.Post(hubSrv.URL+"/api/session", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	cookies := resp.Cookies()
	require.Len(t, cookies, 1)
	assert.True(t, cookies[0].HttpOnly)
	assert.NotContains(t, cookies[0].Value, hubToken)

	req, err := http.NewRequest(http.MethodGet, hubSrv.URL+"/api/instances", nil)
	require.NoError(t, err)
	req.AddCookie(cookies[0])
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

// The hub checks a cookie's age itself, and an older hub's cookie, without
// an issue time, no longer signs in.
func TestHubSessionExpires(t *testing.T) {
	clock := quartz.NewMock(t)
	clock.Set(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	hubSrv := startHubWith(t, hub.Config{Clock: clock}, false)
	signedIn := func(value string) bool {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, hubSrv.URL+"/api/session", nil)
		require.NoError(t, err)
		req.AddCookie(&http.Cookie{Name: "agentapi_hub_session", Value: value})
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		var session map[string]bool
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&session))
		return session["authenticated"]
	}
	body, _ := json.Marshal(map[string]string{"token": hubToken})
	resp, err := http.Post(hubSrv.URL+"/api/session", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Len(t, resp.Cookies(), 1)
	cookie := resp.Cookies()[0].Value
	unix, _, ok := strings.Cut(cookie, ".")
	require.True(t, ok)
	assert.Equal(t, strconv.FormatInt(clock.Now().Unix(), 10), unix)

	assert.True(t, signedIn(cookie))
	assert.False(t, signedIn(strconv.FormatInt(clock.Now().Unix()+1, 10)+cookie[len(unix):]), "the issue time is signed")
	mac := hmac.New(sha256.New, []byte(hubToken))
	mac.Write([]byte("agentapi-hub-session-v1"))
	assert.False(t, signedIn(hex.EncodeToString(mac.Sum(nil))), "an older hub's cookie")

	clock.Advance(30*24*time.Hour - time.Second)
	assert.True(t, signedIn(cookie))
	clock.Advance(time.Second)
	assert.False(t, signedIn(cookie), "30 days after it was issued")
}

func TestNewRefusesWithoutSecrets(t *testing.T) {
	_, err := hub.New(hub.Config{})
	assert.ErrorContains(t, err, "--token")
	_, err = hub.New(hub.Config{Token: "t"})
	assert.NoError(t, err)
	_, err = hub.New(hub.Config{Token: "t", NoToken: true})
	assert.ErrorContains(t, err, "not both")
}

// A hub without a token lets everyone in: no sign-in, no bearer.
func TestHubNoToken(t *testing.T) {
	h, err := hub.New(hub.Config{NoToken: true})
	require.NoError(t, err)
	srv := httptest.NewServer(h.Handler())
	t.Cleanup(srv.Close)

	var session struct {
		Authenticated bool `json:"authenticated"`
	}
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, srv.URL+"/api/session", "", nil, &session))
	assert.True(t, session.Authenticated)
	var list struct {
		Instances []hub.Instance `json:"instances"`
	}
	assert.Equal(t, http.StatusOK, request(t, http.MethodGet, srv.URL+"/api/instances", "", nil, &list))
	// Signing in with anything works too, for a page that tries.
	assert.Equal(t, http.StatusOK, request(t, http.MethodPost, srv.URL+"/api/session", "", map[string]string{"token": "anything"}, &session))
	assert.True(t, session.Authenticated)
}

type sseEvent struct{ event, data string }

// overviewEvents are the events of the overview's cards, which openEvents
// leaves out.
var overviewEvents = map[string]bool{"limits": true, "usage": true, "activity": true, "drift": true, "insights": true, "tasks": true, "logins": true}

func openEvents(t *testing.T, url string) <-chan sseEvent {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+hubToken)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	events := make(chan sseEvent, 100)
	go func() {
		defer close(events)
		defer func() { _ = resp.Body.Close() }()
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 1<<20), 1<<20)
		var e sseEvent
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				e.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				e.data = strings.TrimPrefix(line, "data: ")
			case line == "" && overviewEvents[e.event]:
				// Left out: they come at first and whenever the figures
				// change (firstEvent reads them).
				e = sseEvent{}
			case line == "" && e.event != "":
				events <- e
				e = sseEvent{}
			}
		}
	}()
	return events
}

func next(t *testing.T, events <-chan sseEvent) sseEvent {
	t.Helper()
	select {
	case e, ok := <-events:
		require.True(t, ok, "the stream ended")
		return e
	case <-time.After(10 * time.Second):
		t.Fatal("no event")
		return sseEvent{}
	}
}

// A group set on the hub's page stays: through the instance's own events
// and a restart of the hub.
func TestHubGroups(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "instances.json")
	hubSrv := startHubWith(t, following(statePath), true)
	event := func(id string) map[string]any {
		return map[string]any{
			"id": id, "type": "instance.heartbeat", "created_at": time.Now(),
			"instance": map[string]any{"id": "dev-1:3284", "name": "api", "server_id": "s1", "url": "http://127.0.0.1:1", "agent_type": "claude"},
		}
	}
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, event("g1"), ownKey, time.Now()))
	path := hubSrv.URL + "/api/instances/" + url.PathEscape("dev-1:3284")

	var changed hub.Instance
	require.Equal(t, http.StatusOK, request(t, http.MethodPatch, path, hubToken, map[string]string{"group": "  Client   work "}, &changed))
	assert.Equal(t, "Client work", changed.Group, "spaces are collapsed")
	assert.Equal(t, http.StatusBadRequest, request(t, http.MethodPatch, path, hubToken, map[string]string{"group": strings.Repeat("長", 41)}, nil))
	assert.Equal(t, http.StatusBadRequest, request(t, http.MethodPatch, path, hubToken, map[string]string{}, nil))
	assert.Equal(t, http.StatusNotFound, request(t, http.MethodPatch, hubSrv.URL+"/api/instances/nope", hubToken, map[string]string{"group": "x"}, nil))
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodPatch, path, "", map[string]string{"group": "x"}, nil))

	// The instance's events don't touch it.
	require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, event("g2"), ownKey, time.Now()))
	assert.Equal(t, "Client work", instances(t, hubSrv.URL)[0].Group)

	// A hub that starts again knows it.
	killHub(t, hubSrv.URL)
	again := startHubWith(t, following(statePath), true)
	assert.Equal(t, "Client work", instances(t, again.URL)[0].Group)
	var ungrouped hub.Instance
	require.Equal(t, http.StatusOK, request(t, http.MethodPatch, again.URL+"/api/instances/"+url.PathEscape("dev-1:3284"), hubToken, map[string]string{"group": ""}, &ungrouped))
	assert.Empty(t, ungrouped.Group)
}

// lockedBuffer is a log the hub's goroutines write while a test reads it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// startHubOnClock runs a hub on clock that follows its instances and
// returns its URL; retry traps the waits between its attempts to reach an
// instance, until the test ends.
func startHubOnClock(t *testing.T, clock *quartz.Mock) (string, *quartz.Trap) {
	t.Helper()
	srv := startHubWith(t, hub.Config{ConnectGrace: 10 * time.Second, Clock: clock}, true)
	retry := clock.Trap().NewTimer("hub", "retry")
	// Closed first: a watch waits in it.
	t.Cleanup(retry.Close)
	return srv.URL, retry
}

// passRetries lets the hub's waits between attempts pass, until the clock
// is at least until past start.
func passRetries(t *testing.T, clock *quartz.Mock, retry *quartz.Trap, start time.Time, until time.Duration) {
	t.Helper()
	for clock.Now().Sub(start) < until {
		call := retry.MustWait(t.Context())
		call.Release()
		advanceThrough(t, clock, call.Duration)
	}
}

// advanceThrough moves the clock d on, stopping at each timer and ticker on
// the way, such as the hub's upkeep and the browser's heartbeats.
func advanceThrough(t *testing.T, clock *quartz.Mock, d time.Duration) {
	t.Helper()
	for d > 0 {
		step := d
		if next, ok := clock.Peek(); ok && next < step {
			step = next
		}
		clock.Advance(step).MustWait(t.Context())
		d -= step
	}
}

// An instance killed without instance.stopped (with its workspace) stops
// sending heartbeats: once it missed three while the hub couldn't reach
// it, it counts as stopped and the hub stops trying. Its next heartbeat
// follows it again.
func TestHubMissedHeartbeats(t *testing.T) {
	clock := quartz.NewMock(t)
	hubURL, retry := startHubOnClock(t, clock)
	heartbeat := func(id string) map[string]any {
		return map[string]any{
			"id": id, "type": "instance.heartbeat", "created_at": clock.Now(),
			"instance": map[string]any{"id": "dev-1:3284", "server_id": "s1", "url": "http://127.0.0.1:1", "agent_type": "claude"},
			"data":     map[string]any{"status": "stable", "heartbeat_seconds": 60},
		}
	}
	start := clock.Now()
	require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, heartbeat("h1"), ownKey, start))
	passRetries(t, clock, retry, start, 2*time.Minute)
	gone := instances(t, hubURL)[0]
	assert.Equal(t, instanceapi.ConnectionUnreachable, gone.Connection, "two heartbeats missed")
	assert.Equal(t, 60, gone.HeartbeatSeconds)

	passRetries(t, clock, retry, start, 3*time.Minute)
	require.Eventually(t, func() bool {
		return instances(t, hubURL)[0].Connection == instanceapi.ConnectionStopped
	}, 5*time.Second, 10*time.Millisecond, "three missed")
	assert.Equal(t, instanceapi.StateStopped, instances(t, hubURL)[0].State)

	require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, heartbeat("h2"), ownKey, clock.Now()))
	assert.Equal(t, instanceapi.ConnectionConnecting, instances(t, hubURL)[0].Connection)
	retry.MustWait(t.Context()).Release()
}

// An AgentAPI that doesn't say how often it sends a heartbeat (an older
// one, or one with them off) isn't taken as stopped for missing them.
func TestHubNoHeartbeats(t *testing.T) {
	clock := quartz.NewMock(t)
	hubURL, retry := startHubOnClock(t, clock)
	started := map[string]any{
		"id": "o1", "type": "instance.started", "created_at": clock.Now(),
		"instance": map[string]any{"id": "dev-1:3284", "server_id": "s1", "url": "http://127.0.0.1:1", "agent_type": "claude"},
	}
	start := clock.Now()
	require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, started, ownKey, start))
	passRetries(t, clock, retry, start, 10*time.Minute)
	assert.Equal(t, instanceapi.ConnectionUnreachable, instances(t, hubURL)[0].Connection)
}

// The API and the browser's stream say when each instance last changed what
// its row shows (changed_at, RFC 3339): when the hub first saw it, not again
// for a heartbeat, and when the hub can't reach it any more.
func TestHubChangedAt(t *testing.T) {
	clock := quartz.NewMock(t)
	hubURL, retry := startHubOnClock(t, clock)
	heartbeat := func(id string) map[string]any {
		return map[string]any{
			"id": id, "type": "instance.heartbeat", "created_at": clock.Now(),
			"instance": map[string]any{"id": "dev-1:3284", "server_id": "s1", "url": "http://127.0.0.1:1", "agent_type": "claude"},
		}
	}
	start := clock.Now()
	require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, heartbeat("c1"), ownKey, start))
	firstSeen := `"changed_at":"` + start.Format(time.RFC3339Nano) + `"`
	req, err := http.NewRequest(http.MethodGet, hubURL+"/api/instances", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+hubToken)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, err)
	assert.Contains(t, string(body), firstSeen)
	events := openEvents(t, hubURL+"/api/events")
	first := next(t, events)
	require.Equal(t, "instances", first.event)
	assert.Contains(t, first.data, firstSeen)

	advance := func(d time.Duration) { advanceThrough(t, clock, d) }

	// Its first attempt to reach it failed; a heartbeat changes nothing.
	call := retry.MustWait(t.Context())
	advance(5 * time.Second)
	require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, heartbeat("c2"), ownKey, clock.Now()))
	assert.True(t, instances(t, hubURL)[0].ChangedAt.Equal(start), "a heartbeat")
	call.Release()
	advance(call.Duration)

	// Unreachable once the grace is over.
	for clock.Now().Sub(start) < 15*time.Second {
		call := retry.MustWait(t.Context())
		call.Release()
		advance(call.Duration)
	}
	retry.MustWait(t.Context()).Release()
	gone := instances(t, hubURL)[0]
	require.Equal(t, instanceapi.ConnectionUnreachable, gone.Connection)
	assert.True(t, gone.ChangedAt.After(start))
	for {
		e := next(t, events)
		var changed hub.Instance
		if e.event != "instance" || json.Unmarshal([]byte(e.data), &changed) != nil || changed.Connection != instanceapi.ConnectionUnreachable {
			continue
		}
		assert.True(t, changed.ChangedAt.Equal(gone.ChangedAt))
		break
	}
	require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, heartbeat("c3"), ownKey, clock.Now()))
	assert.True(t, instances(t, hubURL)[0].ChangedAt.Equal(gone.ChangedAt), "heard of while unreachable")
}

// The hub keeps the delivery IDs it took in its database: a copy of an
// event replayed just after it restarts is refused, as before it.
func TestHubRefusesAReplayAfterARestart(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "instances.json")
	first := startHubWith(t, hub.Config{StatePath: statePath}, false).URL
	event := map[string]any{
		"id": "r1", "type": "instance.heartbeat", "created_at": time.Now(),
		"instance": map[string]any{"id": "dev-1:3284", "server_id": "s1", "url": "http://127.0.0.1:1", "agent_type": "claude"},
	}
	signedAt := time.Now()
	require.Equal(t, http.StatusNoContent, postEvent(t, first, event, ownKey, signedAt))
	require.Equal(t, http.StatusNoContent, request(t, http.MethodDelete, first+"/api/instances/dev-1:3284", hubToken, nil, nil))
	killHub(t, first)

	again := startHubWith(t, hub.Config{StatePath: statePath}, false).URL
	require.Equal(t, http.StatusNoContent, postEvent(t, again, event, ownKey, signedAt))
	assert.Empty(t, instances(t, again), "the copy is refused")
	event["id"] = "r2"
	require.Equal(t, http.StatusNoContent, postEvent(t, again, event, ownKey, time.Now()))
	assert.Len(t, instances(t, again), 1, "a new event counts")
}

// POST /api/instances/forget forgets those listed that are stopped, at
// once: one that runs, or that the hub doesn't have, stays as it is.
func TestHubForgetStopped(t *testing.T) {
	hubSrv := startHubWith(t, following(""), false)
	n := 0
	post := func(id, typ string) {
		n++
		event := map[string]any{
			"id": fmt.Sprintf("e%d", n), "type": typ, "created_at": time.Now(),
			"instance": map[string]any{"id": id, "server_id": "s-" + id, "url": "http://127.0.0.1:1", "agent_type": "claude"},
		}
		require.Equal(t, http.StatusNoContent, postEvent(t, hubSrv.URL, event, ownKey, time.Now()))
	}
	for _, id := range []string{"dev:1", "dev:2", "dev:3"} {
		post(id, "instance.started")
	}
	post("dev:1", "instance.stopped")
	post("dev:3", "instance.stopped")
	require.Equal(t, http.StatusOK, request(t, http.MethodPatch, hubSrv.URL+"/api/instances/dev:3", hubToken, map[string]any{"pinned": true}, nil))

	events := openEvents(t, hubSrv.URL+"/api/events")
	require.Equal(t, "instances", next(t, events).event)

	var forgot struct {
		IDs []string `json:"ids"`
	}
	require.Equal(t, http.StatusOK, request(t, http.MethodPost, hubSrv.URL+"/api/instances/forget", hubToken, map[string]any{"ids": []string{"dev:3", "dev:2", "nope", "dev:1"}}, &forgot))
	assert.Equal(t, []string{"dev:3", "dev:1"}, forgot.IDs, "the stopped ones, in the order sent")
	list := instances(t, hubSrv.URL)
	require.Len(t, list, 1)
	assert.Equal(t, "dev:2", list[0].ID)
	var removed []string
	for len(removed) < 2 {
		e := next(t, events)
		if e.event == "removed" {
			var body struct {
				ID string `json:"id"`
			}
			require.NoError(t, json.Unmarshal([]byte(e.data), &body))
			removed = append(removed, body.ID)
		}
	}
	assert.ElementsMatch(t, []string{"dev:1", "dev:3"}, removed)

	// None stopped: none forgotten, and an empty list back.
	forgot.IDs = nil
	require.Equal(t, http.StatusOK, request(t, http.MethodPost, hubSrv.URL+"/api/instances/forget", hubToken, map[string]any{"ids": []string{"dev:2"}}, &forgot))
	assert.Equal(t, []string{}, forgot.IDs)
	assert.Len(t, instances(t, hubSrv.URL), 1)

	assert.Equal(t, http.StatusBadRequest, request(t, http.MethodPost, hubSrv.URL+"/api/instances/forget", hubToken, map[string]any{}, nil))
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodPost, hubSrv.URL+"/api/instances/forget", "", map[string]any{"ids": []string{"dev:2"}}, nil))
}
