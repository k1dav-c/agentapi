package activity

import (
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hubdb"
)

// flush writes what the database is behind on now.
func (a *Activity) flush() error {
	return a.marker.Flush()
}

// addCount counts one under key at now.
func (a *Activity) addCount(key string, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.addCountLocked(key, now)
}

// countJob counts what a job did from before to after (countJobLocked).
func (a *Activity) countJob(before, after jobRound, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.countJobLocked(before, after, now)
}

// openDB opens the hub's database in dir at now, importing activity.json
// there the first time and renaming it, as the hub's storage does.
func openDB(dir string, now time.Time) (*hubdb.DB, error) {
	logger := slog.New(slog.DiscardHandler)
	db, err := hubdb.Open(filepath.Join(dir, hubdb.FileName), logger)
	if err != nil {
		return nil, err
	}
	path := Path(filepath.Join(dir, "instances.json"))
	if _, err := os.Stat(path); err != nil {
		return db, nil
	}
	imported := false
	if err := db.Update(func(tx *sql.Tx) error {
		var err error
		imported, err = Import(tx, path, logger, now)
		return err
	}); err != nil {
		_ = db.Close()
		return nil, err
	}
	if imported {
		if err := os.Rename(path, path+".pre-sqlite"); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return db, nil
}

// openActivity opens the activity in the database in dir at now (which
// imports activity.json there the first time); close closes both.
func openActivity(dir string, now time.Time) (a *Activity, close func() error, err error) {
	db, err := openDB(dir, now)
	if err != nil {
		return nil, nil, err
	}
	if a, err = New(db, now); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	return a, func() error { return errors.Join(a.Close(), db.Close()) }, nil
}

// openActivityStorage opens the activity in the database in dir at now,
// with the database, which the test closes or kills.
func openActivityStorage(t *testing.T, dir string, now time.Time) (*Activity, *hubdb.DB) {
	t.Helper()
	db, err := openDB(dir, now)
	require.NoError(t, err)
	a, err := New(db, now)
	require.NoError(t, err)
	return a, db
}
