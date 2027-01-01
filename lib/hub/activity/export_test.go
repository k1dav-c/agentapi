package activity

import (
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/hubdb"
)

// openDB opens the hub's database in dir.
func openDB(dir string) (*hubdb.DB, error) {
	return hubdb.Open(filepath.Join(dir, hubdb.FileName), slog.New(slog.DiscardHandler))
}

// openActivity opens the usage history and the activity in the database in
// dir at now; the test closes them with close, or kills the database.
func openActivity(t *testing.T, dir string, now time.Time) (a *Activity, u *usage.Usage, db *hubdb.DB, close func() error) {
	t.Helper()
	db, err := openDB(dir)
	require.NoError(t, err)
	u, err = usage.New(db, nil, now)
	require.NoError(t, err)
	return New(u), u, db, func() error { return errors.Join(u.Close(), db.Close()) }
}
