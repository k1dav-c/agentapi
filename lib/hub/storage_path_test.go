package hub

import (
	"bytes"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub/providers"
	"github.com/coder/agentapi/lib/hubdb"
)

// The database is named after --state: hub.db for the default
// instances.json, as every hub's was in 5.17, <name>.db for any other.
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

// The default --state keeps hub.db, and records that it is its database;
// two hubs with their own --state in one directory both start, each on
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
	stamped, err := hubdb.GetMeta(def.db.SQL(), metaStateFile)
	require.NoError(t, err)
	assert.Equal(t, "instances.json", stamped)

	a, b := open("a.json"), open("b.json")
	assert.Equal(t, filepath.Join(dir, "a.db"), a.Path())
	assert.Equal(t, filepath.Join(dir, "b.db"), b.Path())

	_, err = OpenStorage(filepath.Join(dir, "a.json"), StorageOptions{})
	assert.ErrorIs(t, err, hubdb.ErrInUse, "one hub per --state still")
}

// A hub with another --state imports its own files of a hub before the
// database (<name>.json, <name>.deliveries.json) into <name>.db; the files
// every hub in the directory shared (activity.json, providers.json, ...)
// go to the first hub that imports, as in 5.17, and a second one finds
// them renamed.
func TestStorageImportsANamedState(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"work.json":            legacyFiles["instances.json"],
		"work.deliveries.json": legacyFiles["instances.deliveries.json"],
		"providers.json":       legacyFiles["providers.json"],
	}
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	work, err := OpenStorage(filepath.Join(dir, "work.json"), StorageOptions{})
	require.NoError(t, err)
	defer func() { _ = work.Close() }()
	assert.Equal(t, filepath.Join(dir, "work.db"), work.Path())
	for name, content := range files {
		assertImported(t, filepath.Join(dir, name), content)
	}
	assert.Equal(t, 1, countRows(t, work, "SELECT COUNT(*) FROM instances WHERE id = 'dev:1'"))
	assert.Equal(t, 1, countRows(t, work, "SELECT COUNT(*) FROM deliveries"))
	data, _, err := hubdb.GetDocument(work.db.SQL(), providers.DocProviders)
	require.NoError(t, err)
	assert.NotEmpty(t, data)

	other, err := OpenStorage(filepath.Join(dir, "other.json"), StorageOptions{})
	require.NoError(t, err)
	defer func() { _ = other.Close() }()
	assert.Equal(t, 0, countRows(t, other, "SELECT COUNT(*) FROM instances"))
	data, _, err = hubdb.GetDocument(other.db.SQL(), providers.DocProviders)
	require.NoError(t, err)
	assert.Empty(t, data, "taken by the first")
}

// legacyDatabase makes the hub.db of a 5.17 hub in dir: no --state file
// recorded, and a mark to find it by.
func legacyDatabase(t *testing.T, dir string) {
	t.Helper()
	db, err := hubdb.Open(filepath.Join(dir, hubdb.FileName), nil)
	require.NoError(t, err)
	require.NoError(t, db.Update(func(tx *sql.Tx) error { return hubdb.PutMeta(tx, "test_mark", "5.17") }))
	require.NoError(t, db.Close())
}

// A 5.17 hub with another --state kept its database in hub.db: once, the
// hub renames it after --state, when its import renamed that --state file
// (so the hub.db is that state's). Without that sign, or once a hub of
// 5.18 recorded hub.db as its own, it starts a database of its own and
// leaves hub.db alone.
func TestStorageAdoptsTheLegacyDatabase(t *testing.T) {
	mark := func(storage *Storage) string {
		got, err := hubdb.GetMeta(storage.db.SQL(), "test_mark")
		require.NoError(t, err)
		return got
	}

	t.Run("imported by this state", func(t *testing.T) {
		dir := t.TempDir()
		legacyDatabase(t, dir)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "work.json"+preSQLiteSuffix), []byte(legacyFiles["instances.json"]), 0o600))
		var logs bytes.Buffer
		storage, err := OpenStorage(filepath.Join(dir, "work.json"), StorageOptions{Logger: slog.New(slog.NewTextHandler(&logs, nil))})
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(dir, "work.db"), storage.Path())
		assert.Equal(t, "5.17", mark(storage), "the same data")
		assert.Contains(t, logs.String(), "Renamed the hub's database of 5.17")
		_, err = os.Stat(filepath.Join(dir, hubdb.FileName))
		assert.ErrorIs(t, err, os.ErrNotExist)
		require.NoError(t, storage.Close())

		// Once: the next start opens work.db.
		again, err := OpenStorage(filepath.Join(dir, "work.json"), StorageOptions{})
		require.NoError(t, err)
		assert.Equal(t, "5.17", mark(again))
		require.NoError(t, again.Close())
	})

	t.Run("no sign it is this state's", func(t *testing.T) {
		dir := t.TempDir()
		legacyDatabase(t, dir)
		var logs bytes.Buffer
		storage, err := OpenStorage(filepath.Join(dir, "work.json"), StorageOptions{Logger: slog.New(slog.NewTextHandler(&logs, nil))})
		require.NoError(t, err)
		defer func() { _ = storage.Close() }()
		assert.Empty(t, mark(storage), "a database of its own")
		assert.Contains(t, logs.String(), "If it is this hub's, stop the hub and rename it")
		_, err = os.Stat(filepath.Join(dir, hubdb.FileName))
		assert.NoError(t, err, "left alone")
	})

	t.Run("the default hub's", func(t *testing.T) {
		dir := t.TempDir()
		legacyDatabase(t, dir)
		def, err := OpenStorage(filepath.Join(dir, "instances.json"), StorageOptions{})
		require.NoError(t, err)
		require.NoError(t, def.Close())
		require.NoError(t, os.WriteFile(filepath.Join(dir, "work.json"+preSQLiteSuffix), []byte("{}"), 0o600))
		storage, err := OpenStorage(filepath.Join(dir, "work.json"), StorageOptions{})
		require.NoError(t, err)
		defer func() { _ = storage.Close() }()
		assert.Empty(t, mark(storage))
		again, err := OpenStorage(filepath.Join(dir, "instances.json"), StorageOptions{})
		require.NoError(t, err)
		assert.Equal(t, "5.17", mark(again), "the default hub keeps hub.db")
		require.NoError(t, again.Close())
	})

	t.Run("in use by a running hub", func(t *testing.T) {
		dir := t.TempDir()
		legacyDatabase(t, dir)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "work.json"+preSQLiteSuffix), []byte("{}"), 0o600))
		running, err := hubdb.Open(filepath.Join(dir, hubdb.FileName), nil)
		require.NoError(t, err)
		defer func() { _ = running.Close() }()
		storage, err := OpenStorage(filepath.Join(dir, "work.json"), StorageOptions{})
		require.NoError(t, err)
		defer func() { _ = storage.Close() }()
		assert.Empty(t, mark(storage))
	})
}
