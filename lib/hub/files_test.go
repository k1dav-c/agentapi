package hub

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub/providers"
	"github.com/coder/agentapi/lib/webpush"
)

// The policies of the files of a hub before the database other than
// instances.json (persist.go), as the database imports them, each with a
// file of a hub before it had a version.

// openStorage opens the database in dir, which imports the files there,
// closed at the end of the test.
func openStorage(t *testing.T, dir string) (*Storage, error) {
	t.Helper()
	s, err := OpenStorage(filepath.Join(dir, "instances.json"), StorageOptions{Logger: slog.New(slog.DiscardHandler)})
	if err == nil {
		t.Cleanup(func() { _ = s.Close() })
	}
	return s, err
}

// assertImported checks that the database imported path: renamed for a
// downgrade, as it was.
func assertImported(t *testing.T, path, content string) {
	t.Helper()
	_, err := os.Stat(path)
	assert.ErrorIs(t, err, os.ErrNotExist, "%s: renamed", path)
	data, err := os.ReadFile(path + preSQLiteSuffix)
	require.NoError(t, err)
	assert.Equal(t, content, string(data))
}

// push.json has a version since 5.8; one without imports, and a damaged
// or newer one stops the hub rather than lose its VAPID key.
func TestPushFilePolicy(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	key, err := webpush.GenerateKey()
	require.NoError(t, err)
	encoded, err := webpush.EncodePrivateKey(key)
	require.NoError(t, err)
	dir := t.TempDir()
	path := filepath.Join(dir, "push.json")
	old, err := json.Marshal(map[string]any{"vapid_private_key": encoded, "subscriptions": []any{}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, old, 0o600))

	storage, err := openStorage(t, dir)
	require.NoError(t, err)
	s, err := newPushStore(storage.db, "tok", logger)
	require.NoError(t, err)
	assert.True(t, s.key.Equal(key), "the key of the file without a version")
	assertImported(t, path, string(old))
	s.persist.Mark()
	require.NoError(t, s.close())
	require.NoError(t, storage.Close())
	again, err := openStorage(t, dir)
	require.NoError(t, err)
	s, err = newPushStore(again.db, "tok", logger)
	require.NoError(t, err)
	assert.True(t, s.key.Equal(key), "kept")

	for name, content := range map[string]string{
		"newer":    `{"version": 2, "vapid_private_key": "` + encoded + `", "subscriptions": []}`,
		"not json": `{"vapid_private_key": `,
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "push.json")
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		_, err := openStorage(t, dir)
		require.Error(t, err, name)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, content, string(data), "%s: left as it was", name)
	}
}

// providers.json has a version since 4.4; one without imports, and a
// damaged or newer one stops the hub rather than lose the providers' keys.
func TestProvidersFilePolicy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "providers.json")
	old := `{"revision": "3", "providers": [{"id": "gw", "name": "Gateway", "base_url": "https://gw.example/v1", "api_key": "sk-1"}]}`
	require.NoError(t, os.WriteFile(path, []byte(old), 0o600))

	storage, err := openStorage(t, dir)
	require.NoError(t, err)
	assertImported(t, path, old)
	// The revision and its next one: lib/hub/providers' TestProvidersRevision.
	s, err := providers.New(providers.Config{DB: storage.db, Logger: slog.New(slog.DiscardHandler), Clock: quartz.NewMock(t)})
	require.NoError(t, err)
	list := s.Synced()
	require.Len(t, list, 1)
	assert.Equal(t, "sk-1", list[0].APIKey)

	for name, content := range map[string]string{
		"newer":      `{"version": 2, "revision": "1", "providers": []}`,
		"not json":   `{"revision": `,
		"wrong type": `{"version": 1, "revision": 3, "providers": []}`,
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "providers.json")
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		_, err := openStorage(t, dir)
		require.Error(t, err, name)
		_, err = os.Stat(path)
		assert.NoError(t, err, "%s: left in place for the next start", name)
	}
}

// The delivery IDs of a file without a version import; a damaged or newer
// file is dropped and the hub starts without them.
func TestDeliveriesFilePolicy(t *testing.T) {
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	for name, test := range map[string]struct {
		content string
		kept    bool
	}{
		"current":    {`{"version": 1, "deliveries": [{"id": "a", "expires": "` + expires + `"}]}`, true},
		"no version": {`{"deliveries": [{"id": "a", "expires": "` + expires + `"}]}`, true},
		"newer":      {`{"version": 2, "deliveries": [{"id": "a", "expires": "` + expires + `"}]}`, false},
		"not json":   {`{"version": 1, "deliveries": [`, false},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "instances.deliveries.json")
		require.NoError(t, os.WriteFile(path, []byte(test.content), 0o600))
		storage, err := openStorage(t, dir)
		require.NoError(t, err, name)
		d, err := newDeliveries(storage.db, time.Now)
		require.NoError(t, err)
		now := time.Now()
		assert.Equal(t, !test.kept, d.add("a", now.Add(time.Hour), now), "%s: whether the ID was kept", name)
		require.NoError(t, d.close())
		if test.kept {
			assertImported(t, path, test.content)
		}
	}
}

// openrouter.json without a version imports; a damaged or newer one is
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
		dir := t.TempDir()
		path := filepath.Join(dir, "openrouter.json")
		require.NoError(t, os.WriteFile(path, []byte(test.content), 0o600))
		storage, err := openStorage(t, dir)
		require.NoError(t, err, name)
		s, err := providers.New(providers.Config{DB: storage.db, Logger: logger, Clock: quartz.NewMock(t)})
		require.NoError(t, err)
		router := chi.NewRouter()
		s.Mount(router)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/providers", nil))
		var body struct {
			Prices struct {
				Models int `json:"models"`
			} `json:"prices"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, test.models, body.Prices.Models, name)
		if test.models > 0 {
			assertImported(t, path, test.content)
			continue
		}
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, test.content, string(data), "%s: left as it was", name)
	}
}
