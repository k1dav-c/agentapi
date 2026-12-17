package hub

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/coder/quartz"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub/providers"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/webpush"
)

// The policies of the documents the hub keeps whole (hubdb.LoadDocument),
// other than the settings: what each does with one that doesn't parse or
// is of a newer hub.

// openStorage opens the database in dir, closed at the end of the test.
func openStorage(t *testing.T, dir string) (*Storage, error) {
	t.Helper()
	s, err := OpenStorage(filepath.Join(dir, "instances.json"), StorageOptions{Logger: slog.New(slog.DiscardHandler)})
	if err == nil {
		t.Cleanup(func() { _ = s.Close() })
	}
	return s, err
}

// putDocument keeps content as the document name, of version, in the
// database in dir.
func putDocument(t *testing.T, dir, name string, version int, content string) {
	t.Helper()
	storage, err := openStorage(t, dir)
	require.NoError(t, err)
	require.NoError(t, hubdb.SaveDocument(storage.db, name, version, []byte(content)))
	require.NoError(t, storage.Close())
}

// The push document keeps the VAPID key; a damaged one, or one of a newer
// hub, stops the hub rather than lose it.
func TestPushDocumentPolicy(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	key, err := webpush.GenerateKey()
	require.NoError(t, err)
	encoded, err := webpush.EncodePrivateKey(key)
	require.NoError(t, err)
	dir := t.TempDir()
	putDocument(t, dir, docPush, pushVersion, `{"version": 1, "vapid_private_key": "`+encoded+`", "subscriptions": []}`)
	storage, err := openStorage(t, dir)
	require.NoError(t, err)
	s, err := newPushStore(storage.db, "tok", logger)
	require.NoError(t, err)
	assert.True(t, s.key.Equal(key))
	require.NoError(t, s.close())

	for name, test := range map[string]struct {
		version int
		content string
	}{
		"newer":    {2, `{"version": 2, "vapid_private_key": "` + encoded + `", "subscriptions": []}`},
		"not json": {1, `{"vapid_private_key": `},
	} {
		dir := t.TempDir()
		putDocument(t, dir, docPush, test.version, test.content)
		storage, err := openStorage(t, dir)
		require.NoError(t, err)
		_, err = newPushStore(storage.db, "tok", logger)
		require.Error(t, err, name)
	}
}

// The providers document keeps the providers' keys; a damaged one, or one
// of a newer hub, stops the hub rather than lose them. Its version is the
// database's: one imported from a file without a version reads.
func TestProvidersDocumentPolicy(t *testing.T) {
	dir := t.TempDir()
	putDocument(t, dir, providers.DocProviders, 1, `{"revision": "3", "providers": [{"id": "gw", "name": "Gateway", "base_url": "https://gw.example/v1", "api_key": "sk-1"}]}`)
	storage, err := openStorage(t, dir)
	require.NoError(t, err)
	// The revision and its next one: lib/hub/providers' TestProvidersRevision.
	s, err := providers.New(providers.Config{DB: storage.db, Logger: slog.New(slog.DiscardHandler), Clock: quartz.NewMock(t)})
	require.NoError(t, err)
	list := s.Synced()
	require.Len(t, list, 1)
	assert.Equal(t, "sk-1", list[0].APIKey)

	for name, test := range map[string]struct {
		version int
		content string
	}{
		"newer":      {2, `{"version": 2, "revision": "1", "providers": []}`},
		"not json":   {1, `{"revision": `},
		"wrong type": {1, `{"version": 1, "revision": 3, "providers": []}`},
	} {
		dir := t.TempDir()
		putDocument(t, dir, providers.DocProviders, test.version, test.content)
		storage, err := openStorage(t, dir)
		require.NoError(t, err)
		_, err = providers.New(providers.Config{DB: storage.db, Logger: slog.New(slog.DiscardHandler), Clock: quartz.NewMock(t)})
		require.Error(t, err, name)
	}
}

// The OpenRouter list is a cache: a damaged one, or one of a newer hub, is
// ignored until the next refresh replaces it.
func TestOpenRouterDocumentPolicy(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	models := `"models": [{"id": "acme/model", "name": "Model", "price": {"input": 1, "output": 2}}]`
	for name, test := range map[string]struct {
		version int
		content string
		models  int
	}{
		"current":  {1, `{"version": 1, "fetched_at": "2026-12-01T09:00:00Z", ` + models + `}`, 1},
		"newer":    {2, `{"version": 2, "fetched_at": "2026-12-01T09:00:00Z", ` + models + `}`, 0},
		"not json": {1, `{"version": 1, ` + models, 0},
	} {
		dir := t.TempDir()
		putDocument(t, dir, providers.DocOpenRouter, test.version, test.content)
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
	}
}
