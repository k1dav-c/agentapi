package hub_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub"
	"github.com/coder/agentapi/lib/hubdb"
)

type backupEvent struct {
	Last         time.Time `json:"last"`
	FailingSince time.Time `json:"failing_since"`
	Error        string    `json:"error"`
}

// nextBackup is the next backup event of events that has what done wants.
func nextBackup(t *testing.T, events <-chan sseEvent, done func(backupEvent) bool) backupEvent {
	t.Helper()
	for {
		e := next(t, events)
		if e.event != "backup" {
			continue
		}
		var status backupEvent
		require.NoError(t, json.Unmarshal([]byte(e.data), &status))
		if done(status) {
			return status
		}
	}
}

// A hub with backups takes a snapshot when it starts, into backups next to
// its database, and tells the browsers.
func TestHubBackups(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "hub", "instances.json")
	storage, err := hub.OpenStorage(statePath, hub.StorageOptions{Backup: &hubdb.BackupConfig{}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })
	srv := startHubWith(t, hub.Config{Storage: storage}, true)

	status := nextBackup(t, openEvents(t, srv.URL+"/api/events"), func(s backupEvent) bool { return !s.Last.IsZero() })
	assert.Empty(t, status.Error)
	entries, err := os.ReadDir(filepath.Join(filepath.Dir(statePath), hubdb.BackupDirName))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Regexp(t, `^hub-\d{8}T\d{6}Z\.db$`, entries[0].Name())
}

// A snapshot that fails reaches the browsers, with its error.
func TestHubBackupFails(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "blocked")
	require.NoError(t, os.WriteFile(blocked, nil, 0o600))
	storage, err := hub.OpenStorage(filepath.Join(dir, "instances.json"), hub.StorageOptions{Backup: &hubdb.BackupConfig{Dir: blocked}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })
	srv := startHubWith(t, hub.Config{Storage: storage}, true)

	status := nextBackup(t, openEvents(t, srv.URL+"/api/events"), func(s backupEvent) bool { return s.Error != "" })
	assert.False(t, status.FailingSince.IsZero())
	assert.True(t, status.Last.IsZero())
}

// A hub without backups sends no backup event.
func TestHubNoBackupEvent(t *testing.T) {
	srv := startHubWith(t, hub.Config{}, false)
	events := openEvents(t, srv.URL+"/api/events")
	for _, want := range []string{"instances", "favorites"} {
		assert.Equal(t, want, next(t, events).event)
	}
	select {
	case e := <-events:
		assert.NotEqual(t, "backup", e.event)
	case <-time.After(100 * time.Millisecond):
	}
}
