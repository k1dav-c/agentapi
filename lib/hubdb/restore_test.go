package hubdb

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeDocument sets the test document to value at once.
func writeDocument(t *testing.T, db *DB, value string) {
	t.Helper()
	require.NoError(t, SaveDocument(db, "test", 1, []byte(value)))
}

func assertPrivate(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), path)
}

// A snapshot restored replaces the database, which is kept beside it; the
// hub opens the result.
func TestRestoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hub", FileName)
	db, err := Open(path, nil)
	require.NoError(t, err)
	writeDocument(t, db, "one")
	snapshot := filepath.Join(dir, "hub", BackupDirName, "hub-20261218T030000Z.db")
	require.NoError(t, db.Snapshot(snapshot))
	writeDocument(t, db, "two")
	require.NoError(t, db.Close())

	schema, err := CheckSnapshot(snapshot)
	require.NoError(t, err)
	assert.Equal(t, Schema(), schema)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	aside, err := Restore(path, snapshot, now)
	require.NoError(t, err)
	assert.Equal(t, path+".before-restore-20261218T100000Z", aside)
	assertPrivate(t, path)
	assertPrivate(t, aside)
	assert.FileExists(t, snapshot, "the snapshot stays")

	db, err = Open(path, nil)
	require.NoError(t, err)
	assert.Equal(t, "one", document(t, db), "the snapshot's")
	writeDocument(t, db, "three")
	require.NoError(t, db.Close())

	before, err := Open(aside, nil)
	require.NoError(t, err)
	assert.Equal(t, "two", document(t, before), "the database before the restore")
	require.NoError(t, before.Close())
}

// Without a database, the snapshot is copied into place.
func TestRestoreNoDatabase(t *testing.T) {
	dir := t.TempDir()
	db := openTest(t)
	writeDocument(t, db, "one")
	snapshot := filepath.Join(dir, "snap.db")
	require.NoError(t, db.Snapshot(snapshot))

	path := filepath.Join(dir, "new", FileName)
	aside, err := Restore(path, snapshot, time.Now())
	require.NoError(t, err)
	assert.Empty(t, aside)
	assertPrivate(t, path)
	info, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	restored, err := Open(path, nil)
	require.NoError(t, err)
	assert.Equal(t, "one", document(t, restored))
	require.NoError(t, restored.Close())
}

// A running hub's database is left alone.
func TestRestoreRefusesWhileRunning(t *testing.T) {
	db := openTest(t)
	writeDocument(t, db, "running")
	snapshot := filepath.Join(t.TempDir(), "snap.db")
	require.NoError(t, db.Snapshot(snapshot))
	writeDocument(t, db, "newer")

	_, err := Restore(db.Path(), snapshot, time.Now())
	require.ErrorIs(t, err, ErrInUse)
	assert.Equal(t, "newer", document(t, db))
	entries, err := os.ReadDir(filepath.Dir(db.Path()))
	require.NoError(t, err)
	for _, entry := range entries {
		assert.NotContains(t, entry.Name(), "before-restore", "nothing moved aside")
	}
}

// A snapshot of a newer hub, one that isn't the hub's database, and the
// database itself are refused before anything changes.
func TestRestoreRefusesSnapshots(t *testing.T) {
	dir := t.TempDir()
	db := openTest(t)
	writeDocument(t, db, "current")
	newer := filepath.Join(dir, "newer.db")
	require.NoError(t, db.Snapshot(newer))
	path := db.Path()
	require.NoError(t, db.Close())
	// The newer hub's: a schema this hub doesn't know.
	newerDB, err := Open(newer, nil)
	require.NoError(t, err)
	_, err = newerDB.SQL().Exec("PRAGMA user_version = 99")
	require.NoError(t, err)
	require.NoError(t, newerDB.Close())

	_, err = CheckSnapshot(newer)
	require.ErrorIs(t, err, ErrNewerSnapshot)
	_, err = Restore(path, newer, time.Now())
	require.ErrorIs(t, err, ErrNewerSnapshot)

	junk := filepath.Join(dir, "junk.db")
	require.NoError(t, os.WriteFile(junk, []byte("not a database at all, not even close to one"), 0o600))
	_, err = Restore(path, junk, time.Now())
	require.Error(t, err)

	other, err := Open(filepath.Join(dir, "other", "other.db"), nil)
	require.NoError(t, err)
	_, err = other.SQL().Exec("DROP TABLE instances")
	require.NoError(t, err)
	require.NoError(t, other.Close())
	_, err = Restore(path, other.Path(), time.Now())
	require.ErrorContains(t, err, "isn't the hub's database")

	_, err = Restore(path, path, time.Now())
	require.ErrorContains(t, err, "the database itself")

	_, err = Restore(path, filepath.Join(dir, "missing.db"), time.Now())
	require.ErrorIs(t, err, os.ErrNotExist)

	db, err = Open(path, nil)
	require.NoError(t, err)
	assert.Equal(t, "current", document(t, db), "unchanged")
	require.NoError(t, db.Close())
}
