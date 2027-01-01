package usage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/instanceapi"
)

func noneLive(string) bool { return false }

// rows counts the rows of a scope's hour, and their sources.
func rows(t *testing.T, u *Usage, scope string, at time.Time) (int, []string) {
	t.Helper()
	require.NoError(t, u.marker.Flush())
	var sources []string
	r, err := u.db.SQL().Query("SELECT source FROM usage_hours WHERE scope = ? AND at = ? ORDER BY provider, model", scope, at.Unix())
	require.NoError(t, err)
	defer func() { _ = r.Close() }()
	for r.Next() {
		var s string
		require.NoError(t, r.Scan(&s))
		sources = append(sources, s)
	}
	return len(sources), sources
}

// An instance and the machine's reporter reporting the same scope-hour
// leave one row of each split: the same rows replaced, never added.
func TestLauncherAndInstanceShareAScopeHour(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)
	u, db := open(t, t.TempDir(), now)
	defer func() { require.NoError(t, db.Close()) }()
	hour := time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)
	listed := []instanceapi.SummaryHour{{Hour: hour, USD: 3, Tokens: tokens(30, 0, 0, 0), Models: []instanceapi.SummaryModelSpend{model("default", "m-a", 3, 30)}}}

	u.SetSpend("s1", alpha, listed, now)
	// The reporter's report: the instance is gone, so its hours count.
	resp := u.Report("host-a", []hostapi.UsageScope{{Scope: "s1", Agent: "claude", Directory: "/home/someone/api", WeekUSD: 3, Hours: listed}}, noneLive, now)
	assert.Empty(t, resp.Refused)
	n, sources := rows(t, u, "s1", hour)
	assert.Equal(t, 1, n)
	assert.Equal(t, []string{"launcher"}, sources)

	// The instance again, and the reporter while it is connected: one row,
	// the instance's.
	u.SetSpend("s1", alpha, listed, now)
	u.Report("host-a", []hostapi.UsageScope{{Scope: "s1", Agent: "claude", Directory: "api", Hours: []instanceapi.SummaryHour{{Hour: hour, USD: 9, Models: []instanceapi.SummaryModelSpend{model("default", "m-a", 9, 30)}}}}}, func(string) bool { return true }, now)
	n, sources = rows(t, u, "s1", hour)
	assert.Equal(t, 1, n)
	assert.Equal(t, []string{"instance"}, sources)
	body, err := u.history("7d", "agent", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, 3.0, body.Totals.USD, "counted once")
	assert.Equal(t, []string{"host-a/api"}, keys(body.Series), "the instance's name, not the launcher's directory")
}

// A directory without a Tendyard instance is a scope of its own, by agent
// as "<dir> (outside Tendyard)", by machine under its machine.
func TestLauncherScopeOutsideTendyard(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)
	u, db := open(t, t.TempDir(), now)
	defer func() { require.NoError(t, db.Close()) }()
	hour := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	resp := u.Report("host-a", []hostapi.UsageScope{{
		Scope: "s9", Agent: "codex", Directory: "/tmp/scratch", DayUSD: 2, WeekUSD: 2, WeekTokens: tokens(10, 0, 0, 0),
		Hours: []instanceapi.SummaryHour{{Hour: hour, USD: 2, Tokens: tokens(10, 0, 0, 0), Models: []instanceapi.SummaryModelSpend{model("default", "gpt", 2, 10)}}},
	}}, noneLive, now)
	require.Len(t, resp.Backfill, 1, "a new scope's days are asked for")
	assert.Equal(t, "s9", resp.Backfill[0].Scope)
	assert.Equal(t, time.Date(2026, 12, 16, 13, 0, 0, 0, time.UTC), resp.Backfill[0].Before, "the 48 hours start there")

	byAgent, err := u.history("7d", "agent", time.UTC, now, nil)
	require.NoError(t, err)
	require.Len(t, byAgent.Series, 1)
	assert.Equal(t, "scratch (Codex, outside Tendyard)", byAgent.Series[0].Label)
	assert.True(t, byAgent.Series[0].Outside)
	assert.Equal(t, "host-a", byAgent.Series[0].Machine)
	byMachine, err := u.history("7d", "machine", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"host-a"}, keys(byMachine.Series))

	machines := u.Machines(now)
	require.Len(t, machines, 1)
	assert.Equal(t, now, machines[0].ReportedAt)
	require.Len(t, machines[0].Scopes, 1)
	assert.True(t, machines[0].Scopes[0].Outside)
	assert.Equal(t, "scratch", machines[0].Scopes[0].Directory, "the name, never the path")
	assert.Empty(t, u.Machines(now.Add(time.Hour))[0].Scopes, "stale figures leave")
	assert.Equal(t, now, u.Reported("host-a"))
}

// Two accounts' config directories are two scopes: both count.
func TestLauncherScopesOfTwoAccounts(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)
	u, db := open(t, t.TempDir(), now)
	defer func() { require.NoError(t, db.Close()) }()
	hour := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	scope := func(id string, usd float64) hostapi.UsageScope {
		return hostapi.UsageScope{Scope: id, Agent: "claude", Directory: "w", Hours: []instanceapi.SummaryHour{{Hour: hour, USD: usd, Models: []instanceapi.SummaryModelSpend{model("default", "m", usd, 1)}}}}
	}
	u.Report("host-a", []hostapi.UsageScope{scope("default-home", 1), scope("work-home", 2)}, noneLive, now)
	body, err := u.history("7d", "machine", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, 3.0, body.Totals.USD)
}

// A reporter can't report a scope the hub has of another machine.
func TestLauncherRefusedAnotherMachinesScope(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)
	u, db := open(t, t.TempDir(), now)
	defer func() { require.NoError(t, db.Close()) }()
	hour := time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)
	u.SetSpend("s1", alpha, []instanceapi.SummaryHour{{Hour: hour, USD: 3, Models: []instanceapi.SummaryModelSpend{model("default", "m", 3, 1)}}}, now)
	resp := u.Report("host-b", []hostapi.UsageScope{{
		Scope: "s1", Agent: "claude", Directory: "x",
		Hours: []instanceapi.SummaryHour{{Hour: hour, USD: 99, Models: []instanceapi.SummaryModelSpend{model("default", "m", 99, 1)}}},
		Days:  []instanceapi.SpendHistoryDay{{Date: "2026-12-01", USD: 50}},
	}}, noneLive, now)
	assert.Equal(t, []string{"s1"}, resp.Refused)
	body, err := u.history("30d", "", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, 3.0, body.Totals.USD)
	_, sources := rows(t, u, "s1", hour)
	assert.Equal(t, []string{"instance"}, sources)
}

// A reporter's days fill in before the hub's own hours, once, and never
// replace an hour the hub recorded.
func TestLauncherBackfillDoesNotOverwrite(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)
	u, db := open(t, t.TempDir(), now)
	defer func() { require.NoError(t, db.Close()) }()
	hour := time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)
	hours := []instanceapi.SummaryHour{{Hour: hour, USD: 3, Models: []instanceapi.SummaryModelSpend{model("default", "m", 3, 1)}}}
	resp := u.Report("host-a", []hostapi.UsageScope{{Scope: "s1", Agent: "claude", Directory: "w", Hours: hours}}, noneLive, now)
	require.Len(t, resp.Backfill, 1)
	before := resp.Backfill[0].Before
	days := []instanceapi.SpendHistoryDay{
		{Date: "2026-12-10", USD: 5, Models: []instanceapi.SummaryModelSpend{model("default", "m", 5, 1)}},
		// A day after the hub's hours begin: not the reporter's to say.
		{Date: "2026-12-18", USD: 100, Models: []instanceapi.SummaryModelSpend{model("default", "m", 100, 1)}},
	}
	resp = u.Report("host-a", []hostapi.UsageScope{{Scope: "s1", Agent: "claude", Directory: "w", Hours: hours, Days: days}}, noneLive, now)
	assert.Empty(t, resp.Backfill, "kept")
	assert.Equal(t, "2026-12-16", before.Format(time.DateOnly))
	body, err := u.history("30d", "", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, 8.0, body.Totals.USD, "the day before and the hub's own hour")
	n, sources := rows(t, u, "s1", hour)
	assert.Equal(t, 1, n)
	assert.Equal(t, []string{"launcher"}, sources)

	// Days sent again change nothing.
	u.Report("host-a", []hostapi.UsageScope{{Scope: "s1", Agent: "claude", Directory: "w", Hours: hours, Days: []instanceapi.SpendHistoryDay{{Date: "2026-12-10", USD: 50}}}}, noneLive, now)
	body, err = u.history("30d", "", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, 8.0, body.Totals.USD)

	// An instance's scope the hub backfilled isn't asked for again.
	u.SetSpend("s2", alpha, hours, now)
	u.mu.Lock()
	u.scopes["s2"].backfilled = true
	u.mu.Unlock()
	resp = u.Report("host-a", []hostapi.UsageScope{{Scope: "s2", Agent: "claude", Directory: "w"}}, noneLive, now)
	assert.Empty(t, resp.Backfill)
}

// The machine's last report outlives the hub.
func TestLauncherReportedIsKept(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)
	dir := t.TempDir()
	u, db := open(t, dir, now)
	u.Report("host-a", nil, noneLive, now)
	require.NoError(t, u.Close())
	require.NoError(t, db.Close())
	u, db = open(t, dir, now)
	defer func() { require.NoError(t, db.Close()) }()
	assert.Equal(t, now, u.Reported("host-a"))
	assert.True(t, u.Reported("host-b").IsZero())
}

func TestDirectoryName(t *testing.T) {
	assert.Equal(t, "app", directoryName("/home/someone/app"))
	assert.Equal(t, "app", directoryName(`C:\work\app`))
	assert.Equal(t, "", directoryName("/"))
	assert.Equal(t, "", directoryName(""))
}
