package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hubjoin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/userconfig"
)

// joinCode makes a join code on the hub at url as a signed-in user.
func joinCode(t *testing.T, url, machine string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"machine": machine})
	req, err := http.NewRequest(http.MethodPost, url+"/api/machines/join-codes", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer t")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	var made struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&made))
	return made.Code
}

// join --code trades a join code for this machine's own key and writes it;
// rotate replaces it, and the old one stops working.
func TestJoinWithCodeAndRotate(t *testing.T) {
	hubURL := startHub(t)
	t.Setenv("AGENTAPI_API_TOKEN", "")
	t.Setenv("AGENTAPI_HUB_JOIN_CODE", "")
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	flags := []string{"--config", configPath, "--registry-dir", filepath.Join(dir, "instances")}
	machine, err := hubjoin.MachineName()
	require.NoError(t, err)

	code := joinCode(t, hubURL, "")
	out, err := run(t, append([]string{"join", hubURL + "/hooks", "--code", code, "--public-url", "http://127.0.0.1:{port}"}, flags...)...)
	require.NoError(t, err, out)
	assert.Contains(t, out, "a key of its own")
	assert.Contains(t, out, "took a signed test event")
	config, err := userconfig.Load(configPath)
	require.NoError(t, err)
	key, _ := config[keySecret].(string)
	assert.True(t, instanceapi.IsMachineKey(key))
	assert.Equal(t, machine, config[hubjoin.ConfigMachine])

	out, err = run(t, append([]string{"status"}, flags...)...)
	require.NoError(t, err)
	assert.Contains(t, out, "signed with the key of "+machine+", fingerprint "+instanceapi.Fingerprint(key))

	// A used code is refused.
	_, err = run(t, append([]string{"join", hubURL + "/hooks", "--code", code}, flags...)...)
	assert.ErrorContains(t, err, "unknown, used or expired")

	out, err = run(t, append([]string{"rotate"}, flags...)...)
	require.NoError(t, err, out)
	config, err = userconfig.Load(configPath)
	require.NoError(t, err)
	fresh, _ := config[keySecret].(string)
	assert.NotEqual(t, key, fresh)
	assert.True(t, instanceapi.IsMachineKey(fresh))
	require.NoError(t, checkHub(t.Context(), hubURL+"/hooks", fresh))
	require.Error(t, checkHub(t.Context(), hubURL+"/hooks", key), "the old key stops working")

	// A machine without a key can't rotate.
	config[keySecret] = "another"
	require.NoError(t, userconfig.Save(configPath, config))
	_, err = run(t, append([]string{"rotate"}, flags...)...)
	assert.ErrorContains(t, err, "no key of this machine's")
}
