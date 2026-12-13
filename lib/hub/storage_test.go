package hub

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/hub/providers"
	"github.com/coder/agentapi/lib/hubdb"
)

// legacyFiles are the files of a hub before the database, in the formats
// it wrote them: the instances' {version: 1} envelope with the favorites
// and an instance's work spans, the delivery IDs, the activity, the
// providers, the OpenRouter list, the dispatch's state and the GitHub App
// (push.json: TestPushFilePolicy).
var legacyFiles = map[string]string{
	"instances.json": `{"version": 1, "instances": [` +
		`{"id": "dev:1", "url": "http://dev:1", "source": "webhook", "token": "its-own", "group": "Work", "last_seen": "2026-12-01T09:00:00Z", ` +
		`"work": {"spans": [[1764576000, 1764577800], [1764579600, 1764580200]]}}], ` +
		`"settings": {"favorites": [{"id": "f1", "title": "Review", "text": "Review the diff"}]}}`,
	"instances.deliveries.json": `{"version": 1, "deliveries": [{"id": "d-1", "expires": "2099-01-01T00:00:00Z"}, {"id": "d-old", "expires": "2020-01-01T00:00:00Z"}]}`,
	"activity.json":             `{"version": 1, "started": "2026-11-01T00:00:00Z", "hours": [[1796112000, 1800, 0.5, 0, 0, 0, 0]]}`,
	"providers.json":            `{"version": 1, "revision": "3", "providers": []}`,
	"openrouter.json":           `{"version": 1, "fetched_at": "2026-12-01T09:00:00Z", "models": [{"id": "acme/model", "name": "Model", "price": {"input": 1, "output": 2}}]}`,
	"dispatch.json":             `{"version": 1, "hosts": [{"hostname": "box", "url": "http://box:3300", "token": "lt"}], "jobs": [], "deliveries": {}}`,
	"github-app.json":           `{"app_id": 42, "slug": "tendyard", "pem": "-----BEGIN RSA PRIVATE KEY-----\nx\n-----END RSA PRIVATE KEY-----\n", "webhook_secret": "w"}`,
}

// The first start imports every file in one transaction and renames each
// to <name>.pre-sqlite; later starts read only the database, and a file
// left or put back next to it isn't imported again.
func TestStorageImportsEveryFile(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "instances.json")
	for name, content := range legacyFiles {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	open := func() *Storage {
		storage, err := OpenStorage(statePath, StorageOptions{Logger: logger, Dispatch: true, Now: func() time.Time { return now }})
		require.NoError(t, err)
		return storage
	}

	storage := open()
	for name, content := range legacyFiles {
		assertImported(t, filepath.Join(dir, name), content)
	}
	info, err := os.Stat(filepath.Join(dir, hubdb.FileName))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "it holds the GitHub App's key")

	db := storage.db.SQL()
	count := func(query string) int { return countRows(t, storage, query) }
	assert.Equal(t, 1, count("SELECT COUNT(*) FROM instances"))
	assert.Equal(t, 2, count("SELECT COUNT(*) FROM work_spans WHERE instance_id = 'dev:1'"), "a row per span")
	assert.Equal(t, 1, count("SELECT COUNT(*) FROM deliveries"), "the expired one is left out")
	assert.Equal(t, 1, count("SELECT COUNT(*) FROM activity_hours"))
	for _, name := range []string{docSettings, providers.DocProviders, providers.DocOpenRouter, docDispatch, docGitHubApp} {
		data, _, err := hubdb.GetDocument(db, name)
		require.NoError(t, err)
		assert.NotEmpty(t, data, name)
	}
	app, err := storage.DispatchStore().LoadApp()
	require.NoError(t, err)
	assert.Contains(t, string(app), `"app_id": 42`)
	state, err := storage.DispatchStore().LoadState()
	require.NoError(t, err)
	assert.Contains(t, string(state), `"box"`)

	s, err := newStore(storage.db, logger, quartz.NewMock(t))
	require.NoError(t, err)
	instance, ok := s.get("dev:1")
	require.True(t, ok)
	assert.Equal(t, "its-own", instance.Token)
	assert.Equal(t, "Work", instance.Group)
	assert.Len(t, instance.work.spans, 2)
	assert.Equal(t, []Favorite{{ID: "f1", Title: "Review", Text: "Review the diff"}}, s.settings.Favorites)
	require.NoError(t, s.close())
	require.NoError(t, storage.Close())

	// A file put back isn't imported again: the hub warns, and keeps what
	// its database has.
	require.NoError(t, os.WriteFile(statePath, []byte(`{"version": 1, "instances": []}`), 0o600))
	storage = open()
	defer func() { _ = storage.Close() }()
	assert.Equal(t, 1, countRows(t, storage, "SELECT COUNT(*) FROM instances"))
	assert.Contains(t, logs.String(), "doesn't read this file")
	_, err = os.Stat(statePath)
	assert.NoError(t, err, "left as it is")
}

// countRows is the count query returns.
func countRows(t *testing.T, storage *Storage, query string) int {
	t.Helper()
	var n int
	require.NoError(t, storage.db.SQL().QueryRow(query).Scan(&n))
	return n
}

// The dispatch keeps its machines and jobs and the GitHub App in the
// database: a change is there after a restart, and removing the app
// removes its document.
func TestDispatchStore(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "instances.json")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "dispatch.json"), []byte(legacyFiles["dispatch.json"]), 0o600))
	open := func() (*Storage, *dispatch.Service) {
		storage, err := OpenStorage(statePath, StorageOptions{Dispatch: true})
		require.NoError(t, err)
		d, err := dispatch.New(dispatch.Config{Store: storage.DispatchStore(), Secret: "s"})
		require.NoError(t, err)
		return storage, d
	}

	storage, d := open()
	require.Len(t, d.Hosts(), 1)
	require.NoError(t, d.ForgetHost("box"))
	d.Close()
	require.NoError(t, storage.Close())

	storage, d = open()
	assert.Empty(t, d.Hosts(), "forgotten across a restart")
	store := storage.DispatchStore()
	app := []byte(legacyFiles["github-app.json"])
	require.NoError(t, store.SaveApp(app))
	got, err := store.LoadApp()
	require.NoError(t, err)
	assert.Equal(t, app, got)
	require.NoError(t, store.SaveApp(nil))
	got, err = store.LoadApp()
	require.NoError(t, err)
	assert.Nil(t, got)
	d.Close()
	require.NoError(t, storage.Close())
}
