package hubdb

import (
	"cmp"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testPart writes value as the document name ("test" when empty) when
// marked, and fails while fail is set.
type testPart struct {
	name      string
	mu        sync.Mutex
	value     string
	fail      bool
	committed []bool
}

func (p *testPart) Persist(tx *sql.Tx) (func(bool), error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail {
		return nil, errors.New("disk on fire")
	}
	return func(ok bool) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.committed = append(p.committed, ok)
	}, PutDocument(tx, cmp.Or(p.name, "test"), 1, []byte(p.value))
}

func (p *testPart) set(value string, fail bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.value, p.fail = value, fail
}

func document(t *testing.T, db *DB) string {
	t.Helper()
	data, _, err := GetDocument(db.SQL(), "test")
	require.NoError(t, err)
	return string(data)
}

// The database and its directory are the owner's only; a second hub
// can't open it while one has it.
func TestOpen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hub")
	path := filepath.Join(dir, FileName)
	db, err := Open(path, nil)
	require.NoError(t, err)
	for p, mode := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
		info, err := os.Stat(p)
		require.NoError(t, err)
		assert.Equal(t, mode, info.Mode().Perm(), p)
	}

	_, err = Open(path, nil)
	assert.ErrorIs(t, err, ErrInUse)
	require.NoError(t, db.Close())

	again, err := Open(path, nil)
	require.NoError(t, err)
	require.NoError(t, again.Close())
}

// A database of a newer hub is refused rather than written with an older
// schema.
func TestOpenNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	db, err := Open(path, nil)
	require.NoError(t, err)
	_, err = db.SQL().Exec("PRAGMA user_version = 99")
	require.NoError(t, err)
	require.NoError(t, db.Close())

	_, err = Open(path, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "99")
}

// A marked part is written within its delay; Close writes what is
// marked, Kill doesn't.
func TestMarkFlushKill(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	db, err := Open(path, nil)
	require.NoError(t, err)
	p := &testPart{}
	marker := db.Register("test", p, 10*time.Millisecond)
	p.set("one", false)
	marker.Mark()
	require.Eventually(t, func() bool { return document(t, db) == "one" }, 5*time.Second, 5*time.Millisecond)

	p.set("two", false)
	marker.Mark()
	db.Register("other", &testPart{name: "other"}, time.Hour).Mark()
	require.NoError(t, marker.Flush())
	assert.Equal(t, "two", document(t, db), "flushed at once")

	p.set("three", false)
	slow := db.Register("slow", p, time.Hour)
	slow.Mark()
	require.NoError(t, db.Kill())
	db, err = Open(path, nil)
	require.NoError(t, err)
	assert.Equal(t, "two", document(t, db), "a killed hub loses what it hadn't written")

	marker = db.Register("test", p, time.Hour)
	marker.Mark()
	require.NoError(t, db.Close())
	db, err = Open(path, nil)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	assert.Equal(t, "three", document(t, db), "Close writes it")
}

// A write that fails commits nothing, tells the part, and is tried again.
func TestFlushRetries(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), FileName), nil)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	ok := &testPart{}
	ok.set("kept", false)
	bad := &testPart{name: "bad"}
	bad.set("", true)
	db.Register("ok", ok, time.Hour).Mark()
	db.Register("bad", bad, time.Hour).Mark()
	require.Error(t, db.Flush())
	assert.Empty(t, document(t, db), "one transaction: the other part's write is rolled back")
	assert.Equal(t, []bool{false}, ok.committed)

	bad.set("", false)
	require.Eventually(t, func() bool { return document(t, db) != "" }, 5*time.Second, 10*time.Millisecond, "tried again after retryDelay")
}

// What the issue dispatch kept goes with the upgrade to 7.0; the GitHub
// App stays.
func TestMigrateDropsTheDispatch(t *testing.T) {
	saved := migrations
	t.Cleanup(func() { migrations = saved })
	migrations = saved[:9]
	path := filepath.Join(t.TempDir(), FileName)
	db, err := Open(path, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	for _, name := range []string{"dispatch", "github_app"} {
		require.NoError(t, SaveDocument(db, name, 1, []byte(`{}`)))
	}
	_, err = db.SQL().Exec("INSERT INTO dispatch_counts (key, day, count) VALUES ('dispatch/issues', 0, 1)")
	require.NoError(t, err)
	require.NoError(t, db.Close())

	migrations = saved
	db, err = Open(path, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	data, _, err := GetDocument(db.SQL(), "dispatch")
	require.NoError(t, err)
	assert.Nil(t, data)
	data, _, err = GetDocument(db.SQL(), "github_app")
	require.NoError(t, err)
	assert.NotNil(t, data)
	var tables int
	require.NoError(t, db.SQL().QueryRow("SELECT count(*) FROM sqlite_master WHERE name LIKE 'dispatch%'").Scan(&tables))
	assert.Zero(t, tables)
}
