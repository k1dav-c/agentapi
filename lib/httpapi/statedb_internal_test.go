package httpapi

import (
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
	db, err := statedb.Open(filepath.Join(t.TempDir(), "state.db"), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	srv, _ := newQuietNativeServerConfig(t, &nativetest.Factory{}, func(c *ServerConfig) {
		c.StateDB = db
		c.CWD = "/work"
	})
	var failing atomic.Bool
	failing.Store(true)
	db.FailWritesForTest(func() error {
		if failing.Load() {
			return errors.New("disk full")
		}
		return nil
	})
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
