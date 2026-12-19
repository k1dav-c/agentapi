package hubdb

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// openTest opens a database in a directory of its own.
func openTest(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "hub", FileName), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// snapshots lists the files in dir, sorted.
func snapshots(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	return names
}

// A snapshot taken while writes go on is one transaction's view: each
// write adds an instance and the count in meta together, and every
// snapshot has as many instances as its count says.
func TestSnapshotWhileWriting(t *testing.T) {
	db := openTest(t)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 1; ctx.Err() == nil; i++ {
			err := db.Update(func(tx *sql.Tx) error {
				if _, err := tx.Exec("INSERT INTO instances (id, record) VALUES (?, '{}')", fmt.Sprint(i)); err != nil {
					return err
				}
				return PutMeta(tx, "count", fmt.Sprint(i))
			})
			if !assert.NoError(t, err) {
				return
			}
		}
	})
	dir := filepath.Join(t.TempDir(), "backups")
	var last int
	for i := range 20 {
		path := filepath.Join(dir, fmt.Sprintf("hub-%d.db", i))
		require.NoError(t, db.Snapshot(path))
		_, err := CheckSnapshot(path)
		require.NoError(t, err)
		snap, err := sql.Open("sqlite", readOnlyURI(path))
		require.NoError(t, err)
		var rows int
		var count string
		require.NoError(t, snap.QueryRow("SELECT count(*) FROM instances").Scan(&rows))
		err = snap.QueryRow("SELECT value FROM meta WHERE key = 'count'").Scan(&count)
		if err == sql.ErrNoRows {
			count = "0"
		} else {
			require.NoError(t, err)
		}
		require.NoError(t, snap.Close())
		assert.Equal(t, count, fmt.Sprint(rows), "snapshot %d", i)
		assert.GreaterOrEqual(t, rows, last, "snapshots go forward")
		last = rows
	}
	cancel()
	wg.Wait()
	assert.Positive(t, last, "the writes went on during the snapshots")
	for _, name := range snapshots(t, dir) {
		assert.Regexp(t, `^hub-\d+\.db$`, name, "no temporary or journal files stay")
	}
}

// The snapshots and their directory are the owner's only, whatever the
// umask.
func TestSnapshotPermissions(t *testing.T) {
	db := openTest(t)
	dir := filepath.Join(t.TempDir(), "backups")
	b := db.Backups(BackupConfig{Dir: dir})
	require.NoError(t, b.Take())
	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	status := b.Status()
	require.NotEmpty(t, status.File)
	assert.Regexp(t, `^hub-\d{8}T\d{6}Z\.db$`, filepath.Base(status.File))
	info, err = os.Stat(status.File)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

// retained keeps the newest of each of the last days and of each of the
// last weeks.
func TestRetained(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		require.NoError(t, err)
		return v
	}
	times := []time.Time{
		at("2026-12-18T09:00:00Z"), at("2026-12-18T03:00:00Z"), // Friday: the newest stays
		at("2026-12-17T03:00:00Z"),
		at("2026-12-16T03:00:00Z"),
		at("2026-12-14T03:00:00Z"), // Monday, week 51
		at("2026-12-13T03:00:00Z"), // Sunday, week 50: the 5th day, kept as its week's newest
		at("2026-12-12T03:00:00Z"), // week 50, older than its newest: goes
		at("2026-12-06T03:00:00Z"), // week 49
		at("2026-11-29T03:00:00Z"), // week 48
		at("2026-11-22T03:00:00Z"), // week 47: past 4 weeks
	}
	keep := retained(times, 4, 4)
	var kept []string
	for _, v := range times {
		if keep[v] {
			kept = append(kept, v.Format(time.DateTime))
		}
	}
	assert.Equal(t, []string{
		"2026-12-18 09:00:00", "2026-12-17 03:00:00", "2026-12-16 03:00:00", "2026-12-14 03:00:00",
		"2026-12-13 03:00:00", "2026-12-06 03:00:00", "2026-11-29 03:00:00",
	}, kept)
	assert.Empty(t, retained(times, -1, -1))
}

// Taking a snapshot a day, then two in a day, keeps the default 7 days
// and 4 weeks; files besides the snapshots are left alone, and what an
// interrupted snapshot left goes.
func TestBackupsRotate(t *testing.T) {
	db := openTest(t)
	dir := filepath.Join(t.TempDir(), "backups")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	for _, name := range []string{"notes.txt", "other-20260101T000000Z.db", ".hub-20260101T000000Z.db.tmp"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
	}
	clock := quartz.NewMock(t)
	clock.Set(time.Date(2026, 11, 1, 3, 0, 0, 0, time.UTC))
	b := db.Backups(BackupConfig{Dir: dir, Clock: clock})
	for range 45 {
		require.NoError(t, b.Take())
		clock.Advance(24 * time.Hour)
	}
	clock.Advance(-12 * time.Hour) // 2026-12-15 15:00, a second one that day
	require.NoError(t, b.Take())
	assert.Equal(t, []string{
		// The newest of weeks 48 and 49 (ISO weeks end on Sunday); weeks 50
		// and 51 have theirs among the last 7 days.
		"hub-20261129T030000Z.db",
		"hub-20261206T030000Z.db",
		"hub-20261209T030000Z.db", "hub-20261210T030000Z.db", "hub-20261211T030000Z.db",
		"hub-20261212T030000Z.db", "hub-20261213T030000Z.db", "hub-20261214T030000Z.db",
		"hub-20261215T150000Z.db",
		"notes.txt", "other-20260101T000000Z.db",
	}, snapshots(t, dir))
}

// A snapshot that fails shows in the status until one succeeds, and Run
// tries again after a minute.
func TestBackupsFailAndRetry(t *testing.T) {
	db := openTest(t)
	parent := t.TempDir()
	dir := filepath.Join(parent, "backups")
	// A file where the directory goes: the snapshots fail.
	require.NoError(t, os.WriteFile(dir, nil, 0o600))
	clock := quartz.NewMock(t)
	b := db.Backups(BackupConfig{Dir: dir, Clock: clock})
	changed, stop := b.Subscribe()
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	trap := clock.Trap().NewTimer("hubdb", "backup")
	defer trap.Close()
	done := make(chan struct{})
	go func() {
		b.Run(ctx)
		close(done)
	}()
	call := trap.MustWait(ctx)
	assert.Equal(t, time.Minute, call.Duration, "retried after a minute")
	call.Release()
	<-changed
	status := b.Status()
	assert.False(t, status.FailingSince.IsZero())
	assert.NotEmpty(t, status.Error)
	assert.True(t, status.Last.IsZero())

	require.NoError(t, os.Remove(dir))
	clock.Advance(time.Minute).MustWait(ctx)
	call = trap.MustWait(ctx)
	assert.Equal(t, DefaultBackupInterval, call.Duration, "then a day")
	call.Release()
	<-changed
	status = b.Status()
	assert.True(t, status.FailingSince.IsZero())
	assert.Empty(t, status.Error)
	assert.FileExists(t, status.File)
	cancel()
	<-done
}
