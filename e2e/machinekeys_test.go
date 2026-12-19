package main_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/userconfig"
)

const e2eHubToken = "e2e-hub-token"

// e2eHub is an agentapi hub serve process with a scratch state.
type e2eHub struct {
	t     *testing.T
	cmd   *exec.Cmd
	url   string
	state string
}

// startHub runs agentapi hub serve on a free port with state in dir, and
// the extra flags.
func startHub(ctx context.Context, t *testing.T, dir string, port int, flags ...string) *e2eHub {
	t.Helper()
	args := append([]string{
		"hub", "serve", "--bind", "127.0.0.1", fmt.Sprintf("--port=%d", port), "--token", e2eHubToken,
		"--state", filepath.Join(dir, "instances.json"), "--allow-loopback-instances",
	}, flags...)
	cmd := exec.Command(agentapiBinary(ctx, t), args...)
	cmd.Env = append(cleanEnv(), "HOME="+dir, "PATH="+os.Getenv("PATH"))
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	cmd.Stderr = cmd.Stdout
	require.NoError(t, cmd.Start())
	h := &e2eHub{t: t, cmd: cmd, url: fmt.Sprintf("http://127.0.0.1:%d", port), state: dir}
	go logOutput(t, "HUB", stdout)
	t.Cleanup(h.stop)
	require.Eventually(t, func() bool {
		resp, err := http.Get(h.url + "/api/session")
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return true
	}, healthCheckTimeout, 100*time.Millisecond, "the hub starts")
	return h
}

func (h *e2eHub) stop() { stopServer(h.cmd) }

// call sends a signed-in request to the hub and decodes its answer.
func (h *e2eHub) call(method, path string, body, out any) int {
	h.t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		require.NoError(h.t, err)
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, h.url+path, reader)
	require.NoError(h.t, err)
	req.Header.Set("Authorization", "Bearer "+e2eHubToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(h.t, err)
	defer func() { _ = resp.Body.Close() }()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

type e2eMachine struct {
	Name     string     `json:"name"`
	State    string     `json:"state"`
	LastUsed *time.Time `json:"last_used"`
}

// machine is how the hub lists name, if it does.
func (h *e2eHub) machine(name string) (e2eMachine, string) {
	h.t.Helper()
	var body struct {
		Machines     []e2eMachine `json:"machines"`
		SharedSecret string       `json:"shared_secret"`
	}
	require.Equal(h.t, http.StatusOK, h.call(http.MethodGet, "/api/machines", nil, &body))
	for _, m := range body.Machines {
		if m.Name == name {
			return m, body.SharedSecret
		}
	}
	return e2eMachine{}, body.SharedSecret
}

// connected reports whether the hub follows the instance id.
func (h *e2eHub) connected(id string) bool {
	var body struct {
		Instances []struct {
			ID         string `json:"id"`
			Connection string `json:"connection"`
		} `json:"instances"`
	}
	if h.call(http.MethodGet, "/api/instances", nil, &body) != http.StatusOK {
		return false
	}
	for _, i := range body.Instances {
		if i.ID == id {
			return i.Connection == string(instanceapi.ConnectionConnected)
		}
	}
	return false
}

// postAs posts an instance.heartbeat of machine's instance to the hub,
// signed with key, as another machine's Tendyard does.
func postAs(t *testing.T, hubURL, machine, key, delivery string) int {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"id": delivery, "type": "instance.heartbeat", "created_at": time.Now(),
		"instance": map[string]any{"id": machine + ":3285", "hostname": machine, "server_id": "run-" + machine, "url": "http://127.0.0.1:9", "agent_type": "claude"},
	})
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, hubURL+"/hooks", bytes.NewReader(body))
	require.NoError(t, err)
	instanceapi.SignRequest(req, key, body)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// A fleet on the hub's shared secret moves to keys of its own: machine A
// runs a real Tendyard joined with the shared secret, which agentapi hub
// join --code moves to its own key while it runs; machine B, which hasn't
// moved, keeps reporting until the hub refuses the shared secret. (Both
// machines' Tendyard would report this machine's hostname, so B is the
// test's own signed requests.)
func TestMachineKeysMigration(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a hub and a server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	const secret = "e2e-shared-secret"
	hubPort, err := getFreePort()
	require.NoError(t, err)
	hubDir := t.TempDir()
	hub := startHub(ctx, t, hubDir, hubPort, "--secret", secret)
	hooks := hub.url + "/hooks"

	// Machine A, joined with the shared secret as before this release.
	config := fmt.Sprintf("webhook-url: %s\nwebhook-secret: %s\nwebhook-events: [instance.*]\npublic-url: http://127.0.0.1:{port}\n", hooks, secret)
	a := startNativeWith(ctx, t, config, "--webhook-heartbeat=1s")
	hostname, err := os.Hostname()
	require.NoError(t, err)
	id := hostname + strings.TrimPrefix(a.url, "http://localhost")
	require.Eventually(t, func() bool { return hub.connected(id) }, 20*time.Second, 200*time.Millisecond, "A reports with the shared secret")
	machineA, shared := hub.machine(hostname)
	assert.Equal(t, "shared_secret", machineA.State)
	assert.Equal(t, "accepted", shared)

	// Machine B, not moved: the shared secret still works for it.
	assert.Equal(t, http.StatusNoContent, postAs(t, hub.url, "e2e-machine-b", secret, "b1"))

	// A moves to its own key with a join code, while its Tendyard runs.
	var code struct {
		Code string `json:"code"`
	}
	require.Equal(t, http.StatusCreated, hub.call(http.MethodPost, "/api/machines/join-codes", map[string]string{}, &code))
	join := exec.CommandContext(ctx, agentapiBinary(ctx, t), "hub", "join", hooks, "--public-url", "http://127.0.0.1:{port}",
		"--config", filepath.Join(a.tmp, "config.yaml"), "--registry-dir", filepath.Join(a.tmp, "registry"))
	join.Env = append(cleanEnv(), "HOME="+a.tmp, "PATH="+os.Getenv("PATH"), "AGENTAPI_HUB_JOIN_CODE="+code.Code)
	out, err := join.CombinedOutput()
	require.NoError(t, err, "%s", out)
	assert.Contains(t, string(out), "a key of its own")
	assert.Contains(t, string(out), ": applied")
	written, err := userconfig.Load(filepath.Join(a.tmp, "config.yaml"))
	require.NoError(t, err)
	key, _ := written["webhook-secret"].(string)
	require.True(t, instanceapi.IsMachineKey(key))

	machineA, _ = hub.machine(hostname)
	require.Equal(t, "own_key", machineA.State)
	// A's running Tendyard signs its heartbeats with the key now.
	require.Eventually(t, func() bool {
		m, _ := hub.machine(hostname)
		return m.LastUsed != nil
	}, 10*time.Second, 200*time.Millisecond, "A's heartbeats come signed with its key")
	assert.Equal(t, http.StatusUnauthorized, postAs(t, hub.url, hostname, secret, "a-shared"), "the shared secret no longer signs as A")
	assert.Equal(t, http.StatusUnauthorized, postAs(t, hub.url, "e2e-machine-b", key, "b-with-a"), "A's key can't sign as B")

	// The hub restarts refusing the shared secret: A keeps reporting, B is
	// refused until it joins with a code.
	hub.stop()
	hub = startHub(ctx, t, hubDir, hubPort, "--secret", secret, "--refuse-shared-secret")
	_, shared = hub.machine(hostname)
	assert.Equal(t, "refused", shared)
	require.Eventually(t, func() bool {
		m, _ := hub.machine(hostname)
		return m.LastUsed != nil && hub.connected(id)
	}, 20*time.Second, 200*time.Millisecond, "A reports after the restart, with its key from the hub's database")
	assert.Equal(t, http.StatusUnauthorized, postAs(t, hub.url, "e2e-machine-b", secret, "b2"))

	// Revoked, A is refused.
	require.Equal(t, http.StatusNoContent, hub.call(http.MethodPost, "/api/machines/"+hostname+"/revoke", nil, nil))
	assert.Equal(t, http.StatusUnauthorized, postAs(t, hub.url, hostname, key, "a-revoked"))
}
