package hubdb

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withMigration adds a migration for the test: the databases Open made
// before it are of an older hub.
func withMigration(t *testing.T) {
	t.Helper()
	saved := migrations
	migrations = append(slices.Clone(migrations), "CREATE TABLE extra (x TEXT)")
	t.Cleanup(func() { migrations = saved })
}

// oldDatabase is a database of the schema before the test's migration,
// with a document in it.
func oldDatabase(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hub", FileName)
	db, err := Open(path, nil)
	require.NoError(t, err)
	writeDocument(t, db, "before")
	require.NoError(t, db.Close())
	return path
}

// schemaOf is the schema of the closed database at path.
func schemaOf(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", readOnlyURI(path))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	var schema int
	require.NoError(t, db.QueryRow("PRAGMA user_version").Scan(&schema))
	return schema
}

// A database of an older schema is copied before the migration: the copy
// is at the old schema, private, named for the schema migrated to, and the
// schedule's pruning leaves it.
func TestOpenSnapshotsBeforeMigration(t *testing.T) {
	path := oldDatabase(t)
	old := Schema()
	withMigration(t)
	dir := filepath.Join(filepath.Dir(path), BackupDirName)

	db, err := OpenWith(path, Options{BackupDir: dir})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var schema int
	require.NoError(t, db.SQL().QueryRow("PRAGMA user_version").Scan(&schema))
	assert.Equal(t, Schema(), schema, "migrated")

	files := snapshots(t, dir)
	require.Len(t, files, 1)
	assert.Regexp(t, `^hub-\d{8}T\d{6}Z-before-v`+strconv.Itoa(Schema())+`\.db$`, files[0])
	file := filepath.Join(dir, files[0])
	assertPrivate(t, file)
	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())

	schema, err = CheckSnapshot(file)
	require.NoError(t, err)
	assert.Equal(t, old, schema, "the copy is at the old schema")
	snap, err := sql.Open("sqlite", readOnlyURI(file))
	require.NoError(t, err)
	var data string
	require.NoError(t, snap.QueryRow("SELECT data FROM documents WHERE name = 'test'").Scan(&data))
	assert.Equal(t, "before", data)
	var extra int
	require.NoError(t, snap.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name = 'extra'").Scan(&extra))
	assert.Zero(t, extra, "before the migration")
	require.NoError(t, snap.Close())

	// The schedule keeps it, whatever it keeps of its own.
	b := db.Backups(BackupConfig{Dir: dir, Days: 1, Weeks: -1})
	require.NoError(t, b.Take())
	require.NoError(t, b.Take())
	assert.Contains(t, snapshots(t, dir), files[0])
}

// A copy that fails leaves the database unmigrated, and Open says why.
func TestOpenRefusesMigrationWithoutSnapshot(t *testing.T) {
	path := oldDatabase(t)
	old := Schema()
	withMigration(t)
	blocked := filepath.Join(filepath.Dir(path), "blocked")
	require.NoError(t, os.WriteFile(blocked, nil, 0o600))

	_, err := OpenWith(path, Options{BackupDir: blocked})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "isn't migrated")
	assert.Contains(t, err.Error(), "--backup-interval 0")
	assert.Equal(t, old, schemaOf(t, path), "not migrated")

	// Without backups it migrates without a copy.
	db, err := OpenWith(path, Options{})
	require.NoError(t, err)
	require.NoError(t, db.Close())
	assert.Equal(t, Schema(), schemaOf(t, path))
}

// A database of this hub's schema, or a new one, takes no copy.
func TestOpenCurrentTakesNoSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backups")
	path := filepath.Join(t.TempDir(), FileName)
	db, err := OpenWith(path, Options{BackupDir: dir})
	require.NoError(t, err, "new")
	require.NoError(t, db.Close())
	db, err = OpenWith(path, Options{BackupDir: dir})
	require.NoError(t, err, "current")
	require.NoError(t, db.Close())
	assert.NoDirExists(t, dir)
}
