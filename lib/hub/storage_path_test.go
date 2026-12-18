package hub

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hubdb"
)

// The database is named after --state: hub.db for the default
// instances.json, <name>.db for any other.
func TestDatabasePath(t *testing.T) {
	for state, db := range map[string]string{
		"/h/instances.json": "/h/hub.db",
		"/h/work.json":      "/h/work.db",
		"/h/work":           "/h/work.db",
		"/h/hub.json":       "/h/hub.db",
		"/h/a.b.json":       "/h/a.b.db",
	} {
		assert.Equal(t, db, DatabasePath(state), state)
	}
}

// The default --state keeps hub.db; two hubs with their own --state in one directory both start, each on
// its own database, beside the default one.
func TestHubsShareADirectory(t *testing.T) {
	dir := t.TempDir()
	open := func(name string) *Storage {
		storage, err := OpenStorage(filepath.Join(dir, name), StorageOptions{Dispatch: true})
		require.NoError(t, err, name)
		t.Cleanup(func() { _ = storage.Close() })
		return storage
	}
	def := open("instances.json")
	assert.Equal(t, filepath.Join(dir, hubdb.FileName), def.Path())

	a, b := open("a.json"), open("b.json")
	assert.Equal(t, filepath.Join(dir, "a.db"), a.Path())
	assert.Equal(t, filepath.Join(dir, "b.db"), b.Path())

	_, err := OpenStorage(filepath.Join(dir, "a.json"), StorageOptions{})
	assert.ErrorIs(t, err, hubdb.ErrInUse, "one hub per --state still")
}

// A hub with another --state and no database of its own refuses to start
// next to the hub.db of a 5.17 hub whose import renamed its --state file:
// that hub.db may be its database, which 5.18 to 5.24 renamed after it.
func TestStorageRefusesA517Database(t *testing.T) {
	dir := t.TempDir()
	db, err := hubdb.Open(filepath.Join(dir, hubdb.FileName), nil)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	other, err := OpenStorage(filepath.Join(dir, "other.json"), StorageOptions{})
	require.NoError(t, err, "no sign it is its own")
	require.NoError(t, other.Close())

	require.NoError(t, os.WriteFile(filepath.Join(dir, "work.json.pre-sqlite"), []byte("{}"), 0o600))
	_, err = OpenStorage(filepath.Join(dir, "work.json"), StorageOptions{})
	require.ErrorContains(t, err, "Tendyard 5.17")
	def, err := OpenStorage(filepath.Join(dir, "instances.json"), StorageOptions{})
	require.NoError(t, err, "the default hub's own")
	require.NoError(t, def.Close())
}
