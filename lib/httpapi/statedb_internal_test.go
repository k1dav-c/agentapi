package httpapi

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/native/nativetest"
	"github.com/coder/agentapi/lib/statedb"
)

func TestStateDBWriteFailuresShowInTheChat(t *testing.T) {
	var failing atomic.Bool
	db, err := statedb.Open(filepath.Join(t.TempDir(), "state.db"), nil, statedb.WithBegin(func(db *sql.DB) (*sql.Tx, error) {
		if failing.Load() {
			return nil, errors.New("disk full")
		}
		return db.Begin()
	}))
	require.NoError(t, err)
	t.Cleanup(func() {
		failing.Store(false)
		_ = db.Close()
	})
	srv, _ := newQuietNativeServerConfig(t, &nativetest.Factory{}, func(c *ServerConfig) {
		c.StateDB = db
		c.CWD = "/work"
	})
	failing.Store(true)
	db.SetSeenAt(time.Now())
	// The write loop retries with a backoff and reports once.
	require.Eventually(t, func() bool { return len(errorMessages(srv.emitter)) == 1 }, 10*time.Second, 10*time.Millisecond)
	for range 3 {
		require.Error(t, db.Flush())
	}
	messages := errorMessages(srv.emitter)
	require.Len(t, messages, 1, "an outage is reported once")
	assert.True(t, strings.HasPrefix(messages[0], "Failed to save the conversation in the state database; trying again"), messages[0])
	assert.Contains(t, messages[0], "disk full")

	failing.Store(false)
	require.NoError(t, db.Flush())
	messages = errorMessages(srv.emitter)
	require.Len(t, messages, 2)
	assert.Contains(t, messages[1], "works again")
}
