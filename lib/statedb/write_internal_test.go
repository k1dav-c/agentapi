package statedb

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/quartz"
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

// faults decides whether db's writes fail: each attempt calls fn, and
// fails with what it returns. It counts attempts.
type faults struct {
	mu       sync.Mutex
	fn       func() error
	attempts atomic.Int64
}

func (f *faults) set(fn func() error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fn = fn
}

func (f *faults) check() error {
	f.attempts.Add(1)
	f.mu.Lock()
	fn := f.fn
	f.mu.Unlock()
	if fn == nil {
		return nil
	}
	return fn()
}

// begin starts a transaction on db unless the attempt fails.
func (f *faults) begin(db *sql.DB) (*sql.Tx, error) {
	if err := f.check(); err != nil {
		return nil, err
	}
	return db.Begin()
}

// failFor makes the next n attempts fail with err.
func (f *faults) failFor(n int64, err error) {
	start := f.attempts.Load()
	f.set(func() error {
		if f.attempts.Load()-start <= n {
			return err
		}
		return nil
	})
}

// openMocked opens a database at path on clock whose writes f can fail.
func openMocked(t *testing.T, path string, clock *quartz.Mock, opts ...Option) (*DB, *faults) {
	t.Helper()
	// Wait for the write loop's ticker: the clock's events start with it.
	ticker := clock.Trap().NewTicker("statedb", "flush")
	defer ticker.Close()
	f := &faults{}
	db, err := Open(path, quiet(), append([]Option{WithClock(clock), WithBegin(f.begin)}, opts...)...)
	require.NoError(t, err)
	ticker.MustWait(t.Context()).Release()
	return db, f
}

// advance moves clock d ahead, through the events on the way.
func advance(t *testing.T, clock *quartz.Mock, d time.Duration) {
	t.Helper()
	end := clock.Now().Add(d)
	for {
		left := end.Sub(clock.Now())
		next, ok := clock.Peek()
		if !ok || next > left {
			clock.Advance(left).MustWait(t.Context())
			return
		}
		clock.Advance(next).MustWait(t.Context())
	}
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
	db, f := openMocked(t, path, quartz.NewMock(t))
	var r recorder
	r.watch(db)
	f.failFor(reportAfter-1, errors.New("disk I/O error"))
	db.PutMessage(conv.Message{Id: 0, Message: "first"}, 1)
	require.Error(t, db.Flush())
	// Changes made while the batch waits are written with it; a newer
	// version of a row replaces the kept one.
	db.PutMessage(conv.Message{Id: 1, Message: "second"}, 2)
	db.PutMessage(conv.Message{Id: 0, Message: "first, edited"}, 3)
	for range reportAfter - 2 {
		require.Error(t, db.Flush())
	}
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
	db, f := openMocked(t, path, quartz.NewMock(t))
	var r recorder
	r.watch(db)
	broken := errors.New("disk full")
	var failing atomic.Bool
	failing.Store(true)
	f.set(func() error {
		if failing.Load() {
			return broken
		}
		return nil
	})
	db.PutMessage(conv.Message{Id: 0, Message: "kept"}, 1)
	for range reportAfter + 2 {
		require.ErrorIs(t, db.Flush(), broken)
	}
	// More changes and flushes in the same outage aren't reported again.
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
	clock := quartz.NewMock(t)
	path := filepath.Join(t.TempDir(), "state.db")
	db, f := openMocked(t, path, clock)
	var r recorder
	r.watch(db)
	start := clock.Now()
	var mu sync.Mutex
	var at []time.Duration
	var failing atomic.Bool
	failing.Store(true)
	f.set(func() error {
		mu.Lock()
		defer mu.Unlock()
		at = append(at, clock.Since(start))
		if failing.Load() {
			return errors.New("disk full")
		}
		return nil
	})
	attempts := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(at)
	}
	// While writes fail, the write loop resets its retry timer once for
	// every tick or retry: the trap steps through them one at a time.
	resets := clock.Trap().TimerReset("statedb", "retry")
	db.PutMessage(conv.Message{Id: 0, Message: "kept"}, 1)
	for i := 0; attempts() < 5; i++ {
		require.Less(t, i, 20)
		_, w := clock.AdvanceNext()
		resets.MustWait(t.Context()).Release()
		w.MustWait(t.Context())
	}
	resets.Close()
	// The first tick writes; then 50, 100, 200, 400 ms apart, not one
	// attempt per tick.
	mu.Lock()
	assert.Equal(t, []time.Duration{200, 250, 350, 550, 950}, scaled(at, time.Millisecond))
	mu.Unlock()
	errs, recovered := r.get()
	assert.Len(t, errs, 1, "reported after reportAfter attempts")
	assert.Zero(t, recovered)
	db.mu.Lock()
	assert.Len(t, db.pending, 1, "the failed change is kept")
	db.mu.Unlock()

	// The loop tries again until the write goes through.
	failing.Store(false)
	require.Eventually(t, func() bool {
		_, w := clock.AdvanceNext()
		w.MustWait(t.Context())
		_, recovered := r.get()
		return recovered == 1
	}, 5*time.Second, time.Millisecond)
	require.NoError(t, db.Close())
	assert.Equal(t, []string{"kept"}, messageTexts(reopen(t, path)))
}

// scaled returns ds in units of unit.
func scaled(ds []time.Duration, unit time.Duration) []time.Duration {
	out := make([]time.Duration, len(ds))
	for i, d := range ds {
		out[i] = d / unit
	}
	return out
}

func TestCloseWhileWritesFail(t *testing.T) {
	clock := quartz.NewMock(t)
	path := filepath.Join(t.TempDir(), "state.db")
	db, f := openMocked(t, path, clock)
	_, err := db.Load()
	require.NoError(t, err)
	db.PutMessage(conv.Message{Id: 0, Message: "written"}, 1)
	require.NoError(t, db.Flush())
	broken := errors.New("disk full")
	f.set(func() error { return broken })
	db.PutMessage(conv.Message{Id: 1, Message: "not written"}, 2)

	// The final write is tried closeAttempts times, closeRetryDelay apart,
	// whatever the backoff.
	pauses := clock.Trap().NewTimer("statedb", "close-retry")
	defer pauses.Close()
	closed := make(chan error, 1)
	go func() { closed <- db.Close() }()
	for range closeAttempts - 1 {
		pauses.MustWait(t.Context()).Release()
		advance(t, clock, closeRetryDelay)
	}
	err = <-closed
	require.ErrorIs(t, err, ErrChangesDropped)
	require.ErrorIs(t, err, broken)
	assert.EqualValues(t, 1+closeAttempts, f.attempts.Load())

	snap := reopen(t, path)
	assert.False(t, snap.Clean, "the file misses changes")
	assert.Equal(t, []string{"written"}, messageTexts(snap))
}

func TestCloseDoesNotWaitForAHungWrite(t *testing.T) {
	clock := quartz.NewMock(t)
	db, f := openMocked(t, filepath.Join(t.TempDir(), "state.db"), clock)
	release := make(chan struct{})
	defer close(release)
	f.set(func() error {
		<-release
		return nil
	})
	db.PutMessage(conv.Message{Id: 0, Message: "stuck"}, 1)
	timeouts := clock.Trap().NewTimer("statedb", "close")
	defer timeouts.Close()
	closed := make(chan error, 1)
	go func() { closed <- db.Close() }()
	timeouts.MustWait(t.Context()).Release()
	advance(t, clock, closeTimeout)
	require.ErrorIs(t, <-closed, ErrChangesDropped)
}

// keepAtMost bounds the bytes of kept changes to n.
func keepAtMost(n int) Option {
	return func(o *options) { o.maxKeptBytes = n }
}

func TestWriteEncodesAKeptChangeOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, f := openMocked(t, path, quartz.NewMock(t))
	f.failFor(2, errors.New("disk full"))
	db.PutMessage(conv.Message{Id: 0, Message: "kept"}, 1)
	db.mu.Lock()
	require.NotNil(t, db.pending[0].encode, "encoded when first tried, not when queued")
	db.mu.Unlock()
	require.Error(t, db.Flush())
	db.mu.Lock()
	kept := db.pending[0]
	db.mu.Unlock()
	assert.Nil(t, kept.encode, "the next attempts reuse the row")
	assert.JSONEq(t, string(mustJSON(t, conv.Message{Id: 0, Message: "kept"})), string(kept.data))
	assert.Equal(t, len(kept.data), kept.size)
	require.Error(t, db.Flush())
	require.NoError(t, db.Flush())
	require.NoError(t, db.Close())
	assert.Equal(t, []string{"kept"}, messageTexts(reopen(t, path)))
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	return data
}

func TestWriteDropsLoudlyPastTheBound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, f := openMocked(t, path, quartz.NewMock(t), keepAtMost(64<<10))
	_, err := db.Load()
	require.NoError(t, err)
	var r recorder
	r.watch(db)
	broken := errors.New("disk full")
	f.set(func() error { return broken })
	big := strings.Repeat("x", 16<<10)
	for i := range 3 {
		db.PutMessage(conv.Message{Id: i, Message: big}, uint64(i+1))
	}
	require.Error(t, db.Flush())
	errs, _ := r.get()
	assert.Empty(t, errs, "about 48 KiB is kept")
	// Changes queued since count once they were tried.
	db.PutMessage(conv.Message{Id: 3, Message: big}, 4)
	db.PutMessage(conv.Message{Id: 4, Message: big}, 5)
	require.Error(t, db.Flush())
	errs, _ = r.get()
	require.Len(t, errs, 1)
	assert.ErrorIs(t, errs[0], ErrChangesDropped)
	assert.ErrorIs(t, errs[0], broken)
	db.mu.Lock()
	assert.Empty(t, db.pending)
	db.mu.Unlock()

	// Writes that work again are kept, but the file misses changes.
	f.set(nil)
	db.PutMessage(conv.Message{Id: 0, Message: "after"}, 1)
	err = db.Close()
	require.ErrorIs(t, err, ErrChangesDropped)

	snap := reopen(t, path)
	assert.False(t, snap.Clean)
	assert.Equal(t, []string{"after"}, messageTexts(snap))
}
