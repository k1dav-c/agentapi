package statedb

import (
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	conv "github.com/coder/agentapi/lib/conversation"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// recorder records what a DB reports about failing writes.
type recorder struct {
	mu        sync.Mutex
	errs      []error
	recovered int
}

func (r *recorder) watch(db *DB) {
	db.OnWriteError(func(err error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.errs = append(r.errs, err)
	})
	db.OnWriteRecovered(func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.recovered++
	})
}

func (r *recorder) get() ([]error, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]error(nil), r.errs...), r.recovered
}

// failFor makes db's next n writes fail with err, and counts attempts.
func failFor(db *DB, n int64, err error) *atomic.Int64 {
	var attempts atomic.Int64
	db.FailWritesForTest(func() error {
		if attempts.Add(1) <= n {
			return err
		}
		return nil
	})
	return &attempts
}

func reopen(t *testing.T, path string) Snapshot {
	t.Helper()
	db, err := Open(path, quiet())
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	snap, err := db.Load()
	require.NoError(t, err)
	return snap
}

func messageTexts(snap Snapshot) []string {
	var texts []string
	for _, m := range snap.Messages {
		texts = append(texts, m.Message.Message)
	}
	return texts
}

func TestWriteKeepsAFailedBatchUntilItGoesThrough(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := Open(path, quiet())
	require.NoError(t, err)
	var r recorder
	r.watch(db)
	attempts := failFor(db, reportAfter-1, errors.New("disk I/O error"))
	db.PutMessage(conv.Message{Id: 0, Message: "first"}, 1)
	require.Error(t, db.Flush())
	// Changes made while the batch waits are written with it; a newer
	// version of a row replaces the kept one.
	db.PutMessage(conv.Message{Id: 1, Message: "second"}, 2)
	db.PutMessage(conv.Message{Id: 0, Message: "first, edited"}, 3)
	require.Eventually(t, func() bool { return attempts.Load() >= reportAfter }, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, db.Flush())
	errs, recovered := r.get()
	assert.Empty(t, errs, "failures a retry got past aren't reported")
	assert.Zero(t, recovered)
	require.NoError(t, db.Close())

	snap := reopen(t, path)
	assert.True(t, snap.Clean)
	assert.Equal(t, []string{"first, edited", "second"}, messageTexts(snap))
}

func TestWriteReportsAnOutageOnceAndItsEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := Open(path, quiet())
	require.NoError(t, err)
	var r recorder
	r.watch(db)
	broken := errors.New("disk full")
	var failing atomic.Bool
	failing.Store(true)
	var attempts atomic.Int64
	db.FailWritesForTest(func() error {
		attempts.Add(1)
		if failing.Load() {
			return broken
		}
		return nil
	})
	db.PutMessage(conv.Message{Id: 0, Message: "kept"}, 1)
	require.Eventually(t, func() bool { return attempts.Load() >= reportAfter+2 }, 10*time.Second, 5*time.Millisecond)
	// More changes and explicit flushes in the same outage aren't reported
	// again.
	db.PutMessage(conv.Message{Id: 1, Message: "later"}, 2)
	require.ErrorIs(t, db.Flush(), broken)
	errs, recovered := r.get()
	require.Len(t, errs, 1)
	assert.ErrorIs(t, errs[0], broken)
	assert.NotErrorIs(t, errs[0], ErrChangesDropped)
	assert.Zero(t, recovered)

	failing.Store(false)
	require.NoError(t, db.Flush())
	errs, recovered = r.get()
	assert.Len(t, errs, 1)
	assert.Equal(t, 1, recovered)
	require.NoError(t, db.Close())

	snap := reopen(t, path)
	assert.True(t, snap.Clean, "nothing was lost")
	assert.Equal(t, []string{"kept", "later"}, messageTexts(snap))
}

func TestWriteBacksOff(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.db"), quiet())
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	attempts := failFor(db, 1<<30, errors.New("disk full"))
	db.PutMessage(conv.Message{Id: 0, Message: "kept"}, 1)
	// 50+100+200+400+800 ms: about 5 attempts in 1.6 s, not one per tick.
	time.Sleep(1600 * time.Millisecond)
	n := attempts.Load()
	assert.GreaterOrEqual(t, n, int64(4))
	assert.LessOrEqual(t, n, int64(7))
	db.mu.Lock()
	defer db.mu.Unlock()
	assert.Len(t, db.pending, 1, "the failed change is kept")
}

func TestCloseWhileWritesFail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := Open(path, quiet())
	require.NoError(t, err)
	_, err = db.Load()
	require.NoError(t, err)
	db.PutMessage(conv.Message{Id: 0, Message: "written"}, 1)
	require.NoError(t, db.Flush())
	broken := errors.New("disk full")
	failFor(db, 1<<30, broken)
	db.PutMessage(conv.Message{Id: 1, Message: "not written"}, 2)
	// Let the backoff grow past what Close waits for.
	db.mu.Lock()
	db.failures = 20
	db.nextTry = time.Now().Add(maxRetryDelay)
	db.mu.Unlock()

	start := time.Now()
	err = db.Close()
	assert.Less(t, time.Since(start), 2*time.Second)
	require.ErrorIs(t, err, ErrChangesDropped)
	require.ErrorIs(t, err, broken)

	snap := reopen(t, path)
	assert.False(t, snap.Clean, "the file misses changes")
	assert.Equal(t, []string{"written"}, messageTexts(snap))
}

func TestCloseDoesNotWaitForAHungWrite(t *testing.T) {
	defer func(d time.Duration) { closeTimeout = d }(closeTimeout)
	closeTimeout = 500 * time.Millisecond
	db, err := Open(filepath.Join(t.TempDir(), "state.db"), quiet())
	require.NoError(t, err)
	release := make(chan struct{})
	defer close(release)
	db.FailWritesForTest(func() error {
		<-release
		return nil
	})
	db.PutMessage(conv.Message{Id: 0, Message: "stuck"}, 1)
	start := time.Now()
	err = db.Close()
	assert.Less(t, time.Since(start), closeTimeout+2*time.Second)
	require.ErrorIs(t, err, ErrChangesDropped)
}

func TestWriteDropsLoudlyPastTheBound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := Open(path, quiet())
	require.NoError(t, err)
	_, err = db.Load()
	require.NoError(t, err)
	var r recorder
	r.watch(db)
	broken := errors.New("disk full")
	failFor(db, 1<<30, broken)
	for i := range maxKept + 1 {
		db.PutMessage(conv.Message{Id: i, Message: "row"}, uint64(i+1))
	}
	require.Error(t, db.Flush())
	// The write loop may have tried (and reported) before the flush.
	errs, _ := r.get()
	require.NotEmpty(t, errs)
	last := errs[len(errs)-1]
	assert.ErrorIs(t, last, ErrChangesDropped)
	assert.ErrorIs(t, last, broken)
	db.mu.Lock()
	assert.Empty(t, db.pending)
	db.mu.Unlock()

	// Writes that work again are kept, but the file misses changes.
	db.FailWritesForTest(nil)
	db.PutMessage(conv.Message{Id: 0, Message: "after"}, 1)
	err = db.Close()
	require.ErrorIs(t, err, ErrChangesDropped)

	snap := reopen(t, path)
	assert.False(t, snap.Clean)
	assert.Equal(t, []string{"after"}, messageTexts(snap))
}
