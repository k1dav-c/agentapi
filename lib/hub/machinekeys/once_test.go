package machinekeys

import (
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// What the hub took is remembered until its signature no longer holds, also
// across a restart; the database drops what expired. Nothing is forgotten
// to make room.
func TestOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	now := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	clock := now
	open := func() (*hubdb.DB, *Keys) {
		t.Helper()
		db, err := hubdb.Open(path, slog.New(slog.DiscardHandler))
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		keys, err := Open(Config{DB: db, Now: func() time.Time { return clock }})
		require.NoError(t, err)
		return db, keys
	}
	signature := func(s string) http.Header { return http.Header{instanceapi.HeaderSignature: {s}} }
	db, keys := open()
	assert.True(t, keys.Once("a", now.Add(time.Minute)))
	assert.True(t, keys.Once("b", now.Add(20*time.Minute)))
	assert.True(t, keys.OnceSigned(signature("s1")))
	assert.True(t, keys.Once("s1", now.Add(time.Minute)), "an ID that looks like a signature is another thing")
	clock = now.Add(30 * time.Second)
	assert.False(t, keys.Once("a", now.Add(time.Minute)))
	assert.False(t, keys.OnceSigned(signature("s1")))
	for n := range 5000 {
		assert.True(t, keys.Once(fmt.Sprint("many-", n), now.Add(10*time.Minute)))
	}
	assert.False(t, keys.Once("b", now.Add(20*time.Minute)), "still remembered past 5000 others")
	require.NoError(t, keys.Close())
	require.NoError(t, db.Close())

	clock = now.Add(2 * time.Minute)
	db, keys = open()
	assert.False(t, keys.Once("b", now.Add(20*time.Minute)))
	assert.False(t, keys.OnceSigned(signature("s1")), "a signature too")
	assert.True(t, keys.Once("a", clock.Add(time.Minute)), "its signature no longer holds")
	require.NoError(t, keys.Close())
	var rows int
	require.NoError(t, db.SQL().QueryRow("SELECT COUNT(*) FROM deliveries WHERE expires <= ?", clock.Unix()).Scan(&rows))
	assert.Zero(t, rows, "those that expired are deleted")

	clock = now.Add(time.Minute + 2*instanceapi.MaxSkew)
	assert.True(t, keys.OnceSigned(signature("s1")), "it no longer holds")
}
