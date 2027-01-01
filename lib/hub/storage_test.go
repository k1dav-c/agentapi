package hub

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub/issues"
	"github.com/coder/agentapi/lib/hubdb"
)

// The files a hub before 5.17 kept next to --state, which 5.17 to 5.24
// imported on their first start.
var legacyFiles = []string{
	"instances.json", "instances.deliveries.json", "activity.json", "push.json",
	"providers.json", "openrouter.json", "dispatch.json", "github-app.json",
}

// A hub without a database yet refuses to start next to a file of a hub
// before it, rather than start empty and leave it behind; once it has a
// database, the files next to it are left alone.
func TestStorageRefusesLegacyFiles(t *testing.T) {
	for _, name := range legacyFiles {
		dir := t.TempDir()
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(`{"version": 1}`), 0o600))
		statePath := filepath.Join(dir, "instances.json")
		_, err := OpenStorage(statePath, StorageOptions{})
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), path, name)
		assert.Contains(t, err.Error(), "Tendyard 5.24", name)
		_, err = os.Stat(filepath.Join(dir, hubdb.FileName))
		assert.ErrorIs(t, err, os.ErrNotExist, "%s: no database made", name)

		require.NoError(t, os.Rename(path, path+".aside"))
		storage, err := OpenStorage(statePath, StorageOptions{})
		require.NoError(t, err, name)
		require.NoError(t, storage.Close())
		require.NoError(t, os.Rename(path+".aside", path))
		storage, err = OpenStorage(statePath, StorageOptions{})
		require.NoError(t, err, "%s: next to a database", name)
		require.NoError(t, storage.Close())
	}

	// The GitHub App where --github-app-file says.
	dir := t.TempDir()
	app := filepath.Join(t.TempDir(), "app.json")
	require.NoError(t, os.WriteFile(app, []byte(`{}`), 0o600))
	_, err := OpenStorage(filepath.Join(dir, "instances.json"), StorageOptions{GitHubAppPath: app})
	require.ErrorContains(t, err, app)
}

// The GitHub App is in the document a hub before 7.0 kept it in: an
// upgrade keeps the hub connected, and removing the App removes it.
func TestAppStore(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "instances.json")
	app := []byte(`{"app_id": 42, "slug": "tendyard", "pem": "x", "webhook_secret": "w"}`)
	storage, err := OpenStorage(statePath, StorageOptions{})
	require.NoError(t, err)
	require.NoError(t, hubdb.SaveDocument(storage.db, "github_app", 1, app))
	require.NoError(t, storage.Close())

	storage, err = OpenStorage(statePath, StorageOptions{})
	require.NoError(t, err)
	store := storage.AppStore()
	got, err := store.LoadApp()
	require.NoError(t, err)
	assert.Equal(t, app, got)
	require.NoError(t, store.SaveApp(nil))
	got, err = store.LoadApp()
	require.NoError(t, err)
	assert.Nil(t, got)
	require.NoError(t, storage.Close())
}

// newIssues is the issues' service without an App, on a store of its own.
func newIssues(t *testing.T) *issues.Service {
	t.Helper()
	storage, err := OpenStorage(filepath.Join(t.TempDir(), "instances.json"), StorageOptions{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })
	s, err := issues.New(issues.Config{Store: storage.AppStore()})
	require.NoError(t, err)
	return s
}
