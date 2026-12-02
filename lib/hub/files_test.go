package hub

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/webpush"
)

// The policies of the hub's files other than instances.json (persist.go),
// each with a file of a hub before it had a version.

func fileVersion(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var head struct {
		Version int `json:"version"`
	}
	require.NoError(t, json.Unmarshal(data, &head))
	return head.Version
}

// push.json has a version since this hub; one without reads, and a
// damaged or newer one stops the hub rather than lose its VAPID key.
func TestPushFilePolicy(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	key, err := webpush.GenerateKey()
	require.NoError(t, err)
	encoded, err := webpush.EncodePrivateKey(key)
	require.NoError(t, err)
	state := filepath.Join(t.TempDir(), "instances.json")
	path := filepath.Join(filepath.Dir(state), "push.json")
	old, err := json.Marshal(map[string]any{"vapid_private_key": encoded, "subscriptions": []any{}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, old, 0o600))

	s, err := newPushStore(state, "tok", logger)
	require.NoError(t, err)
	assert.True(t, s.key.Equal(key), "the key of the file without a version")
	s.persist.Mark()
	require.NoError(t, s.close())
	assert.Equal(t, pushVersion, fileVersion(t, path))

	for name, content := range map[string]string{
		"newer":    `{"version": 2, "vapid_private_key": "` + encoded + `", "subscriptions": []}`,
		"not json": `{"vapid_private_key": `,
	} {
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		_, err := newPushStore(state, "tok", logger)
		require.Error(t, err, name)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, content, string(data), "%s: left as it was", name)
	}
}

// providers.json has a version since this hub; one without reads, and a
// damaged or newer one stops the hub rather than lose the providers' keys.
func TestProvidersFilePolicy(t *testing.T) {
	state := filepath.Join(t.TempDir(), "instances.json")
	path := filepath.Join(filepath.Dir(state), "providers.json")
	old := `{"revision": "3", "providers": [{"id": "gw", "name": "Gateway", "base_url": "https://gw.example/v1", "api_key": "sk-1"}]}`
	require.NoError(t, os.WriteFile(path, []byte(old), 0o600))

	s, err := newProviderStore(state)
	require.NoError(t, err)
	list, _, revision := s.state()
	assert.Equal(t, "3", revision)
	require.Len(t, list, 1)
	assert.Equal(t, "sk-1", list[0].APIKey)
	_, err = s.replace("3", []providerChange{{Provider: list[0]}})
	require.NoError(t, err)
	assert.Equal(t, providersVersion, fileVersion(t, path))
	again, err := newProviderStore(state)
	require.NoError(t, err)
	list, _, revision = again.state()
	assert.Equal(t, "4", revision)
	assert.Equal(t, "sk-1", list[0].APIKey)

	for name, content := range map[string]string{
		"newer":    `{"version": 2, "revision": "1", "providers": []}`,
		"not json": `{"revision": `,
	} {
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		_, err := newProviderStore(state)
		require.Error(t, err, name)
	}
}

// The delivery IDs of a file without a version read; a damaged or newer
// file is dropped and the hub starts without them.
func TestDeliveriesFilePolicy(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	expires := now.Add(time.Hour).Format(time.RFC3339)
	for name, test := range map[string]struct {
		content string
		kept    bool
	}{
		"current":    {`{"version": 1, "deliveries": [{"id": "a", "expires": "` + expires + `"}]}`, true},
		"no version": {`{"deliveries": [{"id": "a", "expires": "` + expires + `"}]}`, true},
		"newer":      {`{"version": 2, "deliveries": [{"id": "a", "expires": "` + expires + `"}]}`, false},
		"not json":   {`{"version": 1, "deliveries": [`, false},
	} {
		path := filepath.Join(t.TempDir(), "instances.deliveries.json")
		require.NoError(t, os.WriteFile(path, []byte(test.content), 0o600))
		d := newDeliveries(path, logger, now)
		assert.Equal(t, !test.kept, d.add("a", now.Add(time.Hour), now), "%s: whether the ID was kept", name)
		require.NoError(t, d.close())
		if !test.kept {
			assert.Equal(t, deliveriesVersion, fileVersion(t, path), "%s: written again", name)
		}
	}
}

// openrouter.json without a version reads; a damaged or newer one is
// ignored until the next refresh replaces it.
func TestOpenRouterFilePolicy(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	models := `"models": [{"id": "acme/model", "name": "Model", "price": {"input": 1, "output": 2}}]`
	for name, test := range map[string]struct {
		content string
		models  int
	}{
		"current":    {`{"version": 1, "fetched_at": "2026-12-01T09:00:00Z", ` + models + `}`, 1},
		"no version": {`{"fetched_at": "2026-12-01T09:00:00Z", ` + models + `}`, 1},
		"newer":      {`{"version": 2, "fetched_at": "2026-12-01T09:00:00Z", ` + models + `}`, 0},
		"not json":   {`{"version": 1, ` + models, 0},
	} {
		state := filepath.Join(t.TempDir(), "instances.json")
		path := filepath.Join(filepath.Dir(state), "openrouter.json")
		require.NoError(t, os.WriteFile(path, []byte(test.content), 0o600))
		b := newPriceBook(state, "", nil, logger, quartz.NewMock(t))
		assert.Equal(t, test.models, b.status().Models, name)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, test.content, string(data), "%s: left as it was", name)
	}
}
