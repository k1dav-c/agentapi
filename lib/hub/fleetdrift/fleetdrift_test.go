package fleetdrift

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/hubdb"
)

func open(t *testing.T, dir string, now time.Time) (*Drift, *hubdb.DB) {
	t.Helper()
	db, err := hubdb.Open(filepath.Join(dir, hubdb.FileName), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	d, err := New(db, now)
	require.NoError(t, err)
	return d, db
}

func entry(key string, count int, first, last time.Time) agentstate.DriftEntry {
	return agentstate.DriftEntry{Kind: agentstate.DriftUnknown, Agent: "claude", Version: "2.1.346", Key: key, Count: count, FirstSeen: first, LastSeen: last}
}

// Each run of an instance counts from zero: the runs add up, and a hub
// that starts again has them.
func TestDriftAddsUpRunsAndSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	d, db := open(t, dir, now)
	notified := 0
	d.Notify(func() { notified++ })
	d.Observe("api", "run-1", []agentstate.DriftEntry{entry("rate_limit_event_v2", 3, now.Add(-time.Hour), now)}, now)
	// The same again is no news.
	d.Observe("api", "run-1", []agentstate.DriftEntry{entry("rate_limit_event_v2", 3, now.Add(-time.Hour), now)}, now)
	assert.Equal(t, 1, notified)
	// The instance restarted: its count starts again.
	later := now.Add(time.Hour)
	d.Observe("api", "run-2", []agentstate.DriftEntry{entry("rate_limit_event_v2", 2, later, later)}, later)
	assert.Equal(t, 2, notified)
	want := []FleetDriftEntry{{
		InstanceID: "api", Kind: agentstate.DriftUnknown, Agent: "claude", Version: "2.1.346", Key: "rate_limit_event_v2",
		Count: 5, FirstSeen: now.Add(-time.Hour), LastSeen: later,
	}}
	assert.Equal(t, want, d.Entries())
	require.NoError(t, d.Close())
	require.NoError(t, db.Close())

	again, db := open(t, dir, later)
	defer func() { require.NoError(t, db.Close()) }()
	assert.Equal(t, want, again.Entries())
	data, err := again.JSON()
	require.NoError(t, err)
	var body FleetDrift
	require.NoError(t, json.Unmarshal(data, &body))
	assert.Equal(t, want, body.Entries)
}

// Entries not seen for 30 days go, in memory and in the database, and so
// does an instance the hub forgot.
func TestDriftPrunesAndForgets(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	d, db := open(t, dir, now)
	d.Observe("old", "r", []agentstate.DriftEntry{entry("a", 1, now, now)}, now)
	d.Observe("gone", "r", []agentstate.DriftEntry{entry("b", 1, now, now)}, now)
	d.Observe("new", "r", []agentstate.DriftEntry{entry("c", 1, now.Add(20*24*time.Hour), now.Add(20*24*time.Hour))}, now.Add(20*24*time.Hour))
	d.Forget("gone")
	d.Maintain(now.Add(31 * 24 * time.Hour))
	require.Len(t, d.Entries(), 1)
	assert.Equal(t, "new", d.Entries()[0].InstanceID)
	require.NoError(t, d.Close())
	require.NoError(t, db.Close())

	again, db := open(t, dir, now.Add(31*24*time.Hour))
	defer func() { require.NoError(t, db.Close()) }()
	require.Len(t, again.Entries(), 1)
	var rows int
	require.NoError(t, db.SQL().QueryRow("SELECT count(*) FROM drift_entries").Scan(&rows))
	assert.Equal(t, 1, rows)
}

// Past maxRows rows, the one seen longest ago goes.
func TestDriftIsBounded(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	d, err := New(nil, now)
	require.NoError(t, err)
	for i := range maxRows + 1 {
		at := now.Add(time.Duration(i) * time.Second)
		d.Observe("api", "r", []agentstate.DriftEntry{entry(fmt.Sprint("k", i), 1, at, at)}, at)
	}
	entries := d.Entries()
	require.Len(t, entries, maxRows)
	for _, e := range entries {
		assert.NotEqual(t, "k0", e.Key)
	}
}
