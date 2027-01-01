package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/hubjoin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/registry"
	"github.com/coder/agentapi/lib/userconfig"
)

// fakeAgentAPI serves /webhook like an AgentAPI and records the changes.
type fakeAgentAPI struct {
	mu      sync.Mutex
	current map[string]any
	puts    []map[string]any
}

func (f *fakeAgentAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path != "/webhook" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method == http.MethodPut {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.puts = append(f.puts, body)
		for k, v := range body {
			f.current[k] = v
		}
	}
	_ = json.NewEncoder(w).Encode(f.current)
}

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := HubCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

// startHub serves a hub that browsers sign in to with "t".
func startHub(t *testing.T) string {
	t.Helper()
	h, err := hub.New(hub.Config{Token: "t"})
	require.NoError(t, err)
	srv := httptest.NewServer(h.Handler())
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestJoinStatusLeave(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	registryDir := filepath.Join(dir, "instances")
	t.Setenv("AGENTAPI_API_TOKEN", "")
	t.Setenv("AGENTAPI_HUB_JOIN_CODE", "")

	// A setting of the user's stays.
	require.NoError(t, userconfig.Save(configPath, userconfig.Config{"allowed-hosts": []string{"*"}}))
	fake := &fakeAgentAPI{current: map[string]any{"url": "", "timeout_seconds": 7, "max_attempts": 2}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	hostname, _ := os.Hostname()
	_, err := registry.Write(registryDir, registry.Entry{WebhookInstance: instanceapi.WebhookInstance{ID: "host:1", Name: "api", ServerID: "a1", URL: srv.URL, Hostname: hostname, Port: 3286, PID: os.Getpid(), AgentType: "claude"}, StartedAt: time.Now()})
	require.NoError(t, err)
	flags := []string{"--config", configPath, "--registry-dir", registryDir}

	_, err = run(t, append([]string{"join", "ftp://hub"}, flags...)...)
	require.Error(t, err)

	hubURL := startHub(t)
	_, err = run(t, append([]string{"join", hubURL + "/hooks"}, flags...)...)
	require.ErrorContains(t, err, "joining takes a join code")
	out, err := run(t, append([]string{"join", hubURL + "/hooks", "--code", joinCode(t, hubURL, ""), "--public-url", "http://127.0.0.1:{port}"}, flags...)...)
	require.NoError(t, err, out)
	assert.Contains(t, out, "api (")
	config, err := userconfig.Load(configPath)
	require.NoError(t, err)
	assert.Equal(t, hubURL+"/hooks", config[keyURL])
	key, _ := config[keySecret].(string)
	assert.True(t, instanceapi.IsMachineKey(key))
	assert.Equal(t, []any{"instance.*"}, config[keyEvents], "the summary stream says the rest")
	assert.Equal(t, []any{"*"}, config["allowed-hosts"])
	require.Len(t, fake.puts, 1)
	put := fake.puts[0]
	assert.Equal(t, hubURL+"/hooks", put["url"])
	assert.Equal(t, key, put["secret"])
	assert.Equal(t, []any{"instance.*"}, put["events"])
	assert.EqualValues(t, 7, put["timeout_seconds"], "kept")
	assert.EqualValues(t, 2, put["max_attempts"], "kept")
	assert.Equal(t, "http://127.0.0.1:3286", put["public_url"], "filled in for the instance")
	assert.Equal(t, "http://127.0.0.1:{port}", config[keyPublic], "the file keeps the placeholder")

	out, err = run(t, append([]string{"status"}, flags...)...)
	require.NoError(t, err)
	assert.Contains(t, out, "Hub: "+hubURL+"/hooks")
	assert.Contains(t, out, "signed with the key of "+hostname)
	assert.Contains(t, out, "reports to "+hubURL+"/hooks")

	out, err = run(t, append([]string{"leave"}, flags...)...)
	require.NoError(t, err, out)
	config, err = userconfig.Load(configPath)
	require.NoError(t, err)
	assert.Nil(t, config[keyURL])
	assert.Nil(t, config[keySecret])
	assert.Equal(t, []any{"*"}, config["allowed-hosts"])
	assert.Equal(t, "", fake.puts[1]["url"])
}

// join --allow-update lets the hub update the AgentAPIs: it writes
// allow-update: true, which a join without it and leave keep.
func TestJoinAllowUpdate(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	t.Setenv("AGENTAPI_API_TOKEN", "")
	t.Setenv("AGENTAPI_HUB_JOIN_CODE", "")
	flags := []string{"--config", configPath, "--registry-dir", filepath.Join(dir, "instances")}

	hubURL := startHub(t)
	hostname, err := os.Hostname()
	require.NoError(t, err)
	join := func(args ...string) (string, error) {
		t.Helper()
		// A code made for this machine: it joins again with each.
		return run(t, append(append([]string{"join", hubURL + "/hooks", "--code", joinCode(t, hubURL, hostname)}, args...), flags...)...)
	}

	out, err := join()
	require.NoError(t, err, out)
	config, err := userconfig.Load(configPath)
	require.NoError(t, err)
	assert.Nil(t, config[keyAllowUpdate], "off unless asked")
	assert.NotContains(t, out, "update")

	out, err = join("--allow-update")
	require.NoError(t, err, out)
	assert.Contains(t, out, "The hub can update the AgentAPIs that start from now on")
	config, err = userconfig.Load(configPath)
	require.NoError(t, err)
	assert.Equal(t, true, config[keyAllowUpdate])
	assert.Equal(t, hubURL+"/hooks", config[keyURL])

	_, err = join()
	require.NoError(t, err)
	config, err = userconfig.Load(configPath)
	require.NoError(t, err)
	assert.Equal(t, true, config[keyAllowUpdate], "joining again keeps it")

	_, err = run(t, append([]string{"leave"}, flags...)...)
	require.NoError(t, err)
	config, err = userconfig.Load(configPath)
	require.NoError(t, err)
	assert.Nil(t, config[keyURL])
	assert.Equal(t, true, config[keyAllowUpdate], "leaving keeps it")
}

// An AgentAPI that needs a token and gets none keeps its webhook until it
// restarts; joining still writes the file.
func TestJoinNeedsToken(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	registryDir := filepath.Join(dir, "instances")
	t.Setenv("AGENTAPI_API_TOKEN", "")
	hostname, _ := os.Hostname()
	_, err := registry.Write(registryDir, registry.Entry{WebhookInstance: instanceapi.WebhookInstance{ID: "host:1", ServerID: "a1", URL: "http://127.0.0.1:1", Hostname: hostname, PID: os.Getpid()}, AuthRequired: true, StartedAt: time.Now()})
	require.NoError(t, err)

	hubURL := startHub(t)
	out, err := run(t, "join", hubURL+"/hooks", "--code", joinCode(t, hubURL, ""), "--config", configPath, "--registry-dir", registryDir)
	require.Error(t, err)
	assert.Contains(t, out, "needs an API token")
	config, err := userconfig.Load(configPath)
	require.NoError(t, err)
	assert.NotEmpty(t, config[keySecret])
}

// join --public-url 'http://{ip}:{port}': the config file keeps the
// template, and the AgentAPIs running get it too, and follow the machine's
// address. join reaches
// an AgentAPI whose registry URL names an address the machine no longer
// has at its port on localhost.
func TestJoinIP(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	registryDir := filepath.Join(dir, "instances")
	t.Setenv("AGENTAPI_API_TOKEN", "")
	t.Setenv("AGENTAPI_HUB_JOIN_CODE", "")
	var resolvedFor []string
	defaultResolve := resolveIP
	resolveIP = func(hubURL string) (string, error) {
		resolvedFor = append(resolvedFor, hubURL)
		return "192.168.9.49", nil
	}
	t.Cleanup(func() { resolveIP = defaultResolve })

	hostname, _ := os.Hostname()
	fakes := map[string]*fakeAgentAPI{}
	for i, v := range []string{"5.24.0", "5.20.0"} {
		fake := &fakeAgentAPI{current: map[string]any{"url": "", "timeout_seconds": 5, "max_attempts": 3}}
		srv := httptest.NewServer(fake)
		t.Cleanup(srv.Close)
		port := srv.Listener.Addr().(*net.TCPAddr).Port
		url := srv.URL
		if v == "5.20.0" {
			// Its public URL, from before DHCP gave the machine another
			// address.
			url = "http://127.0.0.2:1"
		}
		fakes[v] = fake
		_, err := registry.Write(registryDir, registry.Entry{WebhookInstance: instanceapi.WebhookInstance{
			ID: fmt.Sprintf("host:%d", port), ServerID: fmt.Sprintf("s%d", i), URL: url, Hostname: hostname, Port: port, PID: os.Getpid(), AgentType: "claude", Version: v,
		}, StartedAt: time.Now()})
		require.NoError(t, err)
	}

	hubURL := startHub(t)
	out, err := run(t, "join", hubURL+"/hooks", "--code", joinCode(t, hubURL, ""), "--public-url", "http://{ip}:{port}", "--config", configPath, "--registry-dir", registryDir)
	require.NoError(t, err, out)
	assert.Equal(t, []string{hubURL + "/hooks"}, resolvedFor, "toward the hub")
	assert.Contains(t, out, "{ip} is 192.168.9.49 now")
	assert.Equal(t, 2, strings.Count(out, "): applied\n"), out)
	config, err := userconfig.Load(configPath)
	require.NoError(t, err)
	assert.Equal(t, "http://{ip}:{port}", config[keyPublic], "the file keeps the template")

	publicURL := func(v string) any {
		t.Helper()
		fake := fakes[v]
		fake.mu.Lock()
		defer fake.mu.Unlock()
		require.Len(t, fake.puts, 1, v)
		return fake.puts[0]["public_url"]
	}
	assert.Regexp(t, `^http://\{ip\}:\d+$`, publicURL("5.24.0"), "fills it in itself")
	assert.Regexp(t, `^http://\{ip\}:\d+$`, publicURL("5.20.0"), "reached on localhost")

	// No address for {ip}: nothing is written.
	resolveIP = func(string) (string, error) { return "", errors.New("no interface has an IPv4 address") }
	other := filepath.Join(dir, "other.yaml")
	_, err = run(t, "join", hubURL+"/hooks", "--code", "x", "--public-url", "http://{ip}:{port}", "--config", other, "--registry-dir", filepath.Join(dir, "none"))
	require.ErrorContains(t, err, "no address of this machine for {ip}")
	_, statErr := os.Stat(other)
	assert.True(t, os.IsNotExist(statErr))
}

// join first checks that the hub takes this machine's events, and says why
// not: an unknown code, a sign-in page in front of the hub, no
// hub there, or a public URL a hub on another machine can't reach.
func TestJoinChecksHub(t *testing.T) {
	hubURL := startHub(t)
	signIn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://coder.example.com/login", http.StatusSeeOther)
	}))
	defer signIn.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	t.Setenv("AGENTAPI_API_TOKEN", "")
	t.Setenv("AGENTAPI_HUB_JOIN_CODE", "")
	join := func(args ...string) (string, userconfig.Config, error) {
		t.Helper()
		dir := t.TempDir()
		configPath := filepath.Join(dir, "config.yaml")
		out, err := run(t, append(append([]string{"join"}, args...), "--config", configPath, "--registry-dir", filepath.Join(dir, "instances"))...)
		config, loadErr := userconfig.Load(configPath)
		require.NoError(t, loadErr)
		return out, config, err
	}

	out, config, err := join(hubURL+"/hooks", "--code", joinCode(t, hubURL, ""), "--public-url", "http://127.0.0.1:{port}")
	require.NoError(t, err, out)
	assert.Contains(t, out, "took a signed test event")
	assert.Equal(t, hubURL+"/hooks", config[keyURL])

	_, config, err = join(hubURL+"/hooks", "--code", "wrong")
	require.ErrorContains(t, err, "the join code is unknown")
	assert.Nil(t, config[keyURL], "nothing written")

	_, _, err = join(signIn.URL+"/hooks", "--code", "x")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "a sign-in page is in front of it")

	_, _, err = join(closedURL+"/hooks", "--code", "x")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "can't reach the hub")

	_, _, err = join("http://hub.tailnet:3290/hooks", "--code", "x", "--public-url", "http://localhost:{port}")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "on another machine")
}

// lockedBuffer is the output a running hub writes while a test reads it.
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

// Once it listens, the hub logs the command that joins a machine, with the
// port it got. What a hub before 8.0 took for its shared secret starts it
// all the same, and the log says so without the secret: others may read it.
func TestServeLogsHowToJoin(t *testing.T) {
	t.Setenv("AGENTAPI_HUB_LOG_LEVEL", "")
	t.Setenv("AGENTAPI_HUB_SECRET", "env-secret")
	t.Setenv("AGENTAPI_HUB_REFUSE_SHARED_SECRET", "true")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out lockedBuffer
	cmd := serveCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{
		"--token", "t", "--secret", "join-secret", "--refuse-shared-secret", "--bind", "127.0.0.1", "--port", "0",
		"--state", filepath.Join(t.TempDir(), "instances.json"),
	})
	served := make(chan error, 1)
	go func() { served <- cmd.ExecuteContext(ctx) }()
	require.Eventually(t, func() bool { return strings.Contains(out.String(), "Add dialog") }, 10*time.Second, 10*time.Millisecond)
	cancel()
	require.NoError(t, <-served)

	logged := out.String()
	assert.Regexp(t, `command="agentapi hub join http://127\.0\.0\.1:[1-9][0-9]*/hooks --public-url 'http://\{ip\}:\{port\}'"`, logged)
	assert.Contains(t, logged, "AGENTAPI_HUB_JOIN_CODE")
	assert.Contains(t, logged, "AGENTAPI_HUB_SECRET has no effect since 8.0")
	assert.NotContains(t, logged, "join-secret")
	assert.NotContains(t, logged, "env-secret")
}

// An unknown --log-level (or AGENTAPI_HUB_LOG_LEVEL) stops the hub before
// it starts.
func TestServeRefusesAnUnknownLogLevel(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		env  string
	}{
		"a flag":     {args: []string{"--log-level", "verbose"}},
		"a variable": {env: "loud"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("AGENTAPI_HUB_LOG_LEVEL", tc.env)
			cmd := serveCmd()
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			cmd.SetArgs(append(tc.args, "--no-token", "--bind", "127.0.0.1", "--port", "0",
				"--state", filepath.Join(t.TempDir(), "instances.json")))
			assert.ErrorContains(t, cmd.Execute(), "invalid --log-level: unknown log level")
		})
	}
}

// AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES takes a boolean; another value
// stops the hub before it starts, rather than leaving it off.
func TestServeRefusesABadLoopbackVariable(t *testing.T) {
	t.Setenv("AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES", "maybe")
	cmd := serveCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--no-token", "--bind", "127.0.0.1", "--port", "0", "--state", filepath.Join(t.TempDir(), "instances.json")})
	assert.ErrorContains(t, cmd.Execute(), "AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES")
}

// The hub writes its database a moment after a change, and once more when
// it stops: a change just before it stops is kept.
func TestServeKeepsTheLastChangeOnStop(t *testing.T) {
	t.Setenv("AGENTAPI_HUB_LOG_LEVEL", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	statePath := filepath.Join(t.TempDir(), "instances.json")
	var out lockedBuffer
	cmd := serveCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--token", "t", "--bind", "127.0.0.1", "--port", "0", "--state", statePath})
	served := make(chan error, 1)
	go func() { served <- cmd.ExecuteContext(ctx) }()
	var address string
	require.Eventually(t, func() bool {
		_, rest, ok := strings.Cut(out.String(), `msg="Hub listening" address=`)
		address, _, _ = strings.Cut(rest, " ")
		return ok && address != ""
	}, 10*time.Second, 10*time.Millisecond)

	hubURL := "http://" + address
	key, err := hubjoin.Enroll(ctx, hubURL+"/hooks", joinCode(t, hubURL, ""), "dev")
	require.NoError(t, err)
	body, err := json.Marshal(map[string]any{
		"id": "d1", "type": "instance.heartbeat", "created_at": time.Now(),
		"instance": map[string]any{"id": "dev:1", "server_id": "s1", "url": "http://127.0.0.1:1"},
	})
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, hubURL+"/hooks", bytes.NewReader(body))
	require.NoError(t, err)
	timestamp := fmt.Sprint(time.Now().Unix())
	req.Header.Set(instanceapi.HeaderTimestamp, timestamp)
	req.Header.Set(instanceapi.HeaderSignature, instanceapi.Sign(key, timestamp, body))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	cancel()
	require.NoError(t, <-served)

	db, err := hubdb.Open(filepath.Join(filepath.Dir(statePath), hubdb.FileName), nil)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	var n int
	require.NoError(t, db.SQL().QueryRow("SELECT COUNT(*) FROM instances WHERE id = 'dev:1'").Scan(&n))
	assert.Equal(t, 1, n)
}
