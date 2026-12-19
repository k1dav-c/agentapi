package hub

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub"
	"github.com/coder/agentapi/lib/hubdb"
)

// agentapi hub restore puts a snapshot in place of the database of
// --state, and refuses while a hub has it open.
func TestRestoreCommand(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "hub", "work.json")
	path := hub.DatabasePath(statePath)
	db, err := hubdb.Open(path, nil)
	require.NoError(t, err)
	require.NoError(t, hubdb.SaveDocument(db, "test", 1, []byte("kept")))
	snapshot := filepath.Join(filepath.Dir(path), hubdb.BackupDirName, "work-20261218T030000Z.db")
	require.NoError(t, db.Snapshot(snapshot))
	require.NoError(t, hubdb.SaveDocument(db, "test", 1, []byte("lost")))

	_, err = run(t, "restore", "--state", statePath, snapshot)
	require.ErrorIs(t, err, hubdb.ErrInUse, "the hub runs")
	assert.Contains(t, err.Error(), "stop the hub first")
	require.NoError(t, db.Close())

	out, err := run(t, "restore", "--state", statePath, snapshot)
	require.NoError(t, err)
	assert.Contains(t, out, "Restored "+snapshot+" into "+path)
	assert.Contains(t, out, path+".before-restore-")

	db, err = hubdb.Open(path, nil)
	require.NoError(t, err)
	data, _, err := hubdb.GetDocument(db.SQL(), "test")
	require.NoError(t, err)
	assert.Equal(t, "kept", string(data))
	require.NoError(t, db.Close())
}

// The backup flags: 0 takes no snapshots, and what they keep is checked.
func TestBackupFlags(t *testing.T) {
	config, err := (&backupFlags{interval: 0, days: 7, weeks: 4}).config()
	require.NoError(t, err)
	assert.Nil(t, config, "off")

	config, err = (&backupFlags{interval: time.Hour, dir: "/b", days: 3, weeks: 0}).config()
	require.NoError(t, err)
	assert.Equal(t, &hubdb.BackupConfig{Dir: "/b", Interval: time.Hour, Days: 3, Weeks: -1}, config)

	for _, bad := range []backupFlags{{interval: -time.Hour, days: 1}, {interval: time.Hour, days: 0}, {interval: time.Hour, days: 1, weeks: -1}} {
		_, err := bad.config()
		assert.Error(t, err, "%+v", bad)
	}
}
