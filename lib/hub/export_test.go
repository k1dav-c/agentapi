package hub

import (
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hubdb"
)

// Flush writes what the database is behind on now, for a test that starts
// another hub on it while the hub runs.
func (h *Hub) Flush() error {
	if h.ownStorage == nil {
		return nil
	}
	return h.ownStorage.db.Flush()
}

// Kill closes the hub's database as a hub that is killed leaves it: what
// it didn't write yet is lost.
func (h *Hub) Kill() error {
	if h.ownStorage == nil {
		return nil
	}
	return h.ownStorage.db.Kill()
}

// flush writes what the database is behind on now.
func (a *activity) flush() error {
	return a.marker.Flush()
}

// trackedStore is a store with its activity following it, as New wires
// them, on the database next to path (none for an empty path), for the
// tests of the store and the activity.
type trackedStore struct {
	*store
	activity *activity
	storage  *Storage
}

func newTrackedStore(path string, logger *slog.Logger, clock quartz.Clock) (*trackedStore, error) {
	var (
		storage *Storage
		db      *hubdb.DB
	)
	if path != "" {
		var err error
		if storage, err = OpenStorage(path, StorageOptions{Logger: logger, Now: func() time.Time { return clock.Now() }}); err != nil {
			return nil, err
		}
		db = storage.db
	}
	fail := func(err error) (*trackedStore, error) {
		if storage != nil {
			_ = storage.Close()
		}
		return nil, err
	}
	s, err := newStore(db, logger, clock)
	if err != nil {
		return fail(err)
	}
	a, err := newActivity(db, clock.Now())
	if err != nil {
		return fail(err)
	}
	a.follow(s)
	return &trackedStore{store: s, activity: a, storage: storage}, nil
}

func (s *trackedStore) activityDays(loc *time.Location, days int) activityBody {
	now, ongoing := s.ongoingWork()
	return s.activity.days(loc, days, now, ongoing)
}

// close closes the store and the activity, as the hub does, and their
// database.
func (s *trackedStore) close() error {
	err := errors.Join(s.store.close(), s.activity.close())
	if s.storage != nil {
		err = errors.Join(err, s.storage.Close())
	}
	return err
}

func (s *trackedStore) flush() error {
	if s.storage == nil {
		return nil
	}
	return s.storage.db.Flush()
}

// kill closes the database as a hub that is killed leaves it.
func (s *trackedStore) kill() error {
	if s.storage == nil {
		return nil
	}
	return s.storage.db.Kill()
}

// addCount counts one under key at now.
func (a *activity) addCount(key string, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.addCountLocked(key, now)
}

// countJob counts what a job did from before to after (countJobLocked).
func (a *activity) countJob(before, after jobRound, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.countJobLocked(before, after, now)
}

// openActivity opens the activity in the database in dir at now (which
// imports activity.json there the first time); close closes both.
func openActivity(dir string, now time.Time) (a *activity, close func() error, err error) {
	storage, err := OpenStorage(dir+"/instances.json", StorageOptions{Now: func() time.Time { return now }})
	if err != nil {
		return nil, nil, err
	}
	if a, err = newActivity(storage.db, now); err != nil {
		_ = storage.Close()
		return nil, nil, err
	}
	return a, func() error { return errors.Join(a.close(), storage.Close()) }, nil
}

// storeOf is a store, or a trackedStore, for the tests' helpers.
type storeOf interface{ base() *store }

func (s *store) base() *store { return s }

// openActivityStorage opens the activity in the database in dir at now,
// with the database, which the test closes or kills.
func openActivityStorage(t *testing.T, dir string, now time.Time) (*activity, *Storage) {
	t.Helper()
	storage, err := OpenStorage(dir+"/instances.json", StorageOptions{Now: func() time.Time { return now }})
	require.NoError(t, err)
	a, err := newActivity(storage.db, now)
	require.NoError(t, err)
	return a, storage
}
