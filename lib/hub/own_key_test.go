package hub_test

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/httpapi"
	"github.com/coder/agentapi/lib/hub/machinekeys"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/userconfig"
	"github.com/coder/agentapi/lib/webhook"
)

// joinedConfig writes a config file that joined hubURL with the shared
// secret, and returns its path.
func joinedConfig(t *testing.T, hubURL string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, userconfig.Save(path, userconfig.Config{
		"webhook-url": hubURL + "/hooks", "webhook-secret": hubSecret, "webhook-events": []string{"instance.*"}, "allow-update": true,
	}))
	return path
}

// startJoined starts an instance of the config file at path, which reports
// to the hub, and waits until the hub is connected to want instances.
func startJoined(t *testing.T, hubURL, path, id string, want int, change func(*httpapi.ServerConfig)) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	url := "http://" + listener.Addr().String()
	startInstanceConfig(t, listener, id, func(c *httpapi.ServerConfig) {
		c.Webhook = webhook.Config{URL: hubURL + "/hooks", Secret: hubSecret, Events: []string{"instance.*"}, InstanceID: id, PublicURL: url, Heartbeat: time.Second}
		c.ConfigPath = path
		if change != nil {
			change(c)
		}
	})
	// Before the instance, whose server waits for the hub's streams.
	t.Cleanup(func() { stopHub(t, hubURL) })
	require.Eventually(t, func() bool {
		connected := 0
		for _, i := range instances(t, hubURL) {
			if i.Connection == instanceapi.ConnectionConnected {
				connected++
			}
		}
		return connected == want
	}, 10*time.Second, 20*time.Millisecond)
	return url
}

func machineNamed(t *testing.T, hubURL, name string) machinekeys.MachineStatus {
	t.Helper()
	for _, m := range listMachines(t, hubURL).Machines {
		if m.Name == name {
			return m
		}
	}
	t.Fatalf("the hub doesn't list %s", name)
	return machinekeys.MachineStatus{}
}

// giveOwnKey posts to the machine's own-key route and returns the answer's
// fingerprint or message.
func giveOwnKey(t *testing.T, hubURL, name string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, hubURL+"/api/machines/"+name+"/own-key", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+hubToken)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var answer struct{ Fingerprint, Message string }
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&answer))
	return resp.StatusCode, answer.Fingerprint + answer.Message
}

// The hub gives a machine on the shared secret its own key through one of
// its instances; the machine's other instances take it from the config
// file, and the shared secret no longer signs for it.
func TestHubGivesAMachineItsOwnKey(t *testing.T) {
	t.Parallel()
	hubURL := startHubWith(t, following(""), true).URL
	machine, err := os.Hostname()
	require.NoError(t, err)
	path := joinedConfig(t, hubURL)
	startJoined(t, hubURL, path, "a", 1, nil)
	startJoined(t, hubURL, path, "b", 2, nil)
	before := machineNamed(t, hubURL, machine)
	assert.Equal(t, machinekeys.StateSharedSecret, before.State)
	assert.True(t, before.CanGetKey, before.OwnKeyBlocked)

	status, fingerprint := giveOwnKey(t, hubURL, machine)
	require.Equal(t, http.StatusOK, status, fingerprint)
	file, err := userconfig.Load(path)
	require.NoError(t, err)
	key, _ := file["webhook-secret"].(string)
	require.True(t, instanceapi.IsMachineKey(key))
	assert.Equal(t, instanceapi.Fingerprint(key), fingerprint)
	assert.Equal(t, machine, file["hub-machine"])
	assert.Equal(t, true, file["allow-update"], "the other settings stay")
	after := machineNamed(t, hubURL, machine)
	assert.Equal(t, machinekeys.StateOwnKey, after.State)
	assert.Equal(t, fingerprint, after.Fingerprint)
	assert.False(t, after.CanGetKey)

	// Both sign with it: their heartbeats are taken again.
	require.Eventually(t, func() bool {
		seen := map[string]time.Time{}
		for _, i := range instances(t, hubURL) {
			seen[i.ID] = i.LastSeen
		}
		return seen["a"].After(*after.IssuedAt) && seen["b"].After(*after.IssuedAt)
	}, 15*time.Second, 50*time.Millisecond)
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, hubURL, machineEvent("x", machine+":1", machine), hubSecret, time.Now()))

	status, message := giveOwnKey(t, hubURL, machine)
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, message, "own already")
}

// Why the hub gives no key: each refusal leaves the machine on the shared
// secret.
func TestHubOwnKeyBlocked(t *testing.T) {
	t.Parallel()
	machine, err := os.Hostname()
	require.NoError(t, err)
	stillShared := func(t *testing.T, hubURL, path string) {
		t.Helper()
		file, err := userconfig.Load(path)
		require.NoError(t, err)
		assert.Equal(t, hubSecret, file["webhook-secret"])
		assert.Equal(t, machinekeys.StateSharedSecret, machineNamed(t, hubURL, machine).State)
	}
	// An event in the machine's name with the shared secret, from an
	// instance the hub can't reach.
	claim := func(t *testing.T, hubURL, url, version string) {
		t.Helper()
		event := machineEvent("claim", "elsewhere", machine)
		event["instance"].(map[string]any)["url"] = url
		event["instance"].(map[string]any)["agentapi_version"] = version
		require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, event, hubSecret, time.Now()))
	}
	for name, test := range map[string]struct {
		change func(t *testing.T, hubURL, path string)
		// listed: GET /api/machines says so already.
		listed bool
		says   string
	}{
		"an instance at another address": {func(t *testing.T, hubURL, _ string) {
			claim(t, hubURL, "http://localhost:1", "6.11.0")
		}, true, "at 2 addresses"},
		"an old instance": {func(t *testing.T, hubURL, _ string) {
			claim(t, hubURL, "http://127.0.0.1:1", "6.10.1")
		}, true, "elsewhere must run 6.11.0 or later"},
		"another config file": {func(t *testing.T, hubURL, _ string) {
			startJoined(t, hubURL, joinedConfig(t, hubURL), "b", 2, nil)
		}, false, "read different config files"},
		"a secret from a flag": {func(t *testing.T, hubURL, path string) {
			startJoined(t, hubURL, path, "b", 2, func(c *httpapi.ServerConfig) { c.WebhookSecretPinned = true })
		}, false, "--webhook-secret"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			hubURL := startHubWith(t, following(""), true).URL
			path := joinedConfig(t, hubURL)
			startJoined(t, hubURL, path, "a", 1, nil)
			test.change(t, hubURL, path)
			if test.listed {
				listed := machineNamed(t, hubURL, machine)
				assert.False(t, listed.CanGetKey)
				assert.Contains(t, listed.OwnKeyBlocked, test.says)
			}
			status, message := giveOwnKey(t, hubURL, machine)
			assert.Equal(t, http.StatusConflict, status)
			assert.Contains(t, message, test.says)
			stillShared(t, hubURL, path)
		})
	}

	hubURL := startHubWith(t, following(""), true).URL
	status, message := giveOwnKey(t, hubURL, "nowhere")
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, message, "no instance of it is connected")
}
