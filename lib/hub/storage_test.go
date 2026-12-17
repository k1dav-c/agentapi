package hub

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/dispatch"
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
		_, err := OpenStorage(statePath, StorageOptions{Dispatch: true})
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), path, name)
		assert.Contains(t, err.Error(), "Tendyard 5.24", name)
		_, err = os.Stat(filepath.Join(dir, hubdb.FileName))
		assert.ErrorIs(t, err, os.ErrNotExist, "%s: no database made", name)

		require.NoError(t, os.Rename(path, path+".aside"))
		storage, err := OpenStorage(statePath, StorageOptions{Dispatch: true})
		require.NoError(t, err, name)
		require.NoError(t, storage.Close())
		require.NoError(t, os.Rename(path+".aside", path))
		storage, err = OpenStorage(statePath, StorageOptions{Dispatch: true})
		require.NoError(t, err, "%s: next to a database", name)
		require.NoError(t, storage.Close())
	}

	// The dispatch's files only for a hub with the dispatch, the GitHub
	// App where --github-app-file says.
	dir := t.TempDir()
	app := filepath.Join(t.TempDir(), "app.json")
	require.NoError(t, os.WriteFile(app, []byte(`{}`), 0o600))
	_, err := OpenStorage(filepath.Join(dir, "instances.json"), StorageOptions{Dispatch: true, GitHubAppPath: app})
	require.ErrorContains(t, err, app)
	storage, err := OpenStorage(filepath.Join(dir, "instances.json"), StorageOptions{GitHubAppPath: app})
	require.NoError(t, err)
	require.NoError(t, storage.Close())
}

// The dispatch keeps its machines and jobs and the GitHub App in the
// database: a change is there after a restart, and removing the app
// removes its document.
func TestDispatchStore(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "instances.json")
	storage, err := OpenStorage(statePath, StorageOptions{Dispatch: true})
	require.NoError(t, err)
	require.NoError(t, hubdb.SaveDocument(storage.db, docDispatch, dispatchVersion,
		[]byte(`{"version": 1, "hosts": [{"hostname": "box", "url": "http://box:3300", "token": "lt"}], "jobs": [], "deliveries": {}}`)))
	require.NoError(t, storage.Close())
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
	app := []byte(`{"app_id": 42, "slug": "tendyard", "pem": "-----BEGIN RSA PRIVATE KEY-----\nx\n-----END RSA PRIVATE KEY-----\n", "webhook_secret": "w"}`)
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
