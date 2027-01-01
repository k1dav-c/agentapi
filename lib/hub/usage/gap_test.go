package usage

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// day is a day of GET /spend/history with usd under the model m.
func day(date string, usd float64) instanceapi.SpendHistoryDay {
	return instanceapi.SpendHistoryDay{Date: date, USD: usd, Tokens: tokens(int(usd), 0, 0, 0), Models: []instanceapi.SummaryModelSpend{model("default", "m", usd, int(usd))}}
}

// dayTotals is the history's USD of each day of the last n days to now.
func dayTotals(t *testing.T, u *Usage, now time.Time, n int) map[string]float64 {
	t.Helper()
	days, _, err := u.Days(time.UTC, now.AddDate(0, 0, -(n-1)), n, now, nil)
	require.NoError(t, err)
	out := map[string]float64{}
	for _, d := range days {
		if d.USD != 0 {
			out[d.Date] = d.USD
		}
	}
	return out
}

// A scope the hub hears of again after more than the 24 hours a summary
// lists has a gap: from the hour it last heard of it to the first hour the
// new summary lists. The hub reads the gap's days from the instance and
// keeps them; the hour it last heard of, which it recorded only up to
// then, takes the logs' figure.
func TestGapFill(t *testing.T) {
	first := time.Date(2026, 12, 10, 9, 20, 0, 0, time.UTC)
	dir := t.TempDir()
	u, db := open(t, dir, first)
	nine := first.Truncate(time.Hour)
	u.SetSpend("s1", alpha, []instanceapi.SummaryHour{{Hour: nine, USD: 1, Tokens: tokens(1, 0, 0, 0)}}, first)
	u.mu.Lock()
	u.scopes["s1"].backfilled = true
	u.mu.Unlock()
	require.NoError(t, db.Close())

	// The hub was down three days.
	back := time.Date(2026, 12, 13, 15, 20, 0, 0, time.UTC)
	u, db = open(t, dir, back)
	defer func() { require.NoError(t, db.Close()) }()
	u.SetSpend("s1", alpha, []instanceapi.SummaryHour{{Hour: back.Truncate(time.Hour), USD: 2, Tokens: tokens(2, 0, 0, 0)}}, back)
	covers := back.Truncate(time.Hour).Add(-24 * time.Hour)
	assert.Equal(t, []string{"s1"}, u.toFill(back))

	var asked [][2]time.Time
	fetch := func(_ context.Context, id string, from, before time.Time) (instanceapi.SpendHistory, error) {
		asked = append(asked, [2]time.Time{from, before})
		return instanceapi.SpendHistory{Scope: "s1", From: &from, Days: []instanceapi.SpendHistoryDay{
			day("2026-12-10", 4), // 09:00 whole, and after
			day("2026-12-11", 8),
			day("2026-12-12", 16), // up to 15:00
		}}, nil
	}
	for _, scope := range u.toFill(back) {
		u.fill(context.Background(), scope, fetch, back)
	}
	require.Len(t, asked, 1)
	assert.Equal(t, [2]time.Time{nine, covers}, asked[0])
	assert.Empty(t, u.toFill(back.Add(2*time.Hour)), "filled")
	assert.Equal(t, map[string]float64{"2026-12-10": 4, "2026-12-11": 8, "2026-12-12": 16, "2026-12-13": 2}, dayTotals(t, u, back, 7),
		"the hour at 09:00 is the logs' figure, not 1 and 4")

	// Heard again within the day: no gap.
	u.SetSpend("s1", alpha, nil, back.Add(3*time.Hour))
	assert.Empty(t, u.toFill(back.Add(5*time.Hour)))
}

// An instance before 6.2 doesn't take from: its days count every call of
// the day, so only the days wholly in the gap are kept, and the hours the
// hub recorded stay.
func TestGapFillOlderInstance(t *testing.T) {
	first := time.Date(2026, 12, 10, 9, 20, 0, 0, time.UTC)
	u, db := open(t, t.TempDir(), first)
	defer func() { require.NoError(t, db.Close()) }()
	u.SetSpend("s1", alpha, []instanceapi.SummaryHour{{Hour: first.Truncate(time.Hour), USD: 1}}, first)
	back := time.Date(2026, 12, 13, 15, 20, 0, 0, time.UTC)
	u.SetSpend("s1", alpha, nil, back)
	for _, scope := range u.toFill(back) {
		u.fill(context.Background(), scope, func(context.Context, string, time.Time, time.Time) (instanceapi.SpendHistory, error) {
			return instanceapi.SpendHistory{Scope: "s1", Days: []instanceapi.SpendHistoryDay{
				day("2026-12-09", 100), day("2026-12-10", 4), day("2026-12-11", 8), day("2026-12-12", 16), day("2026-12-13", 32),
			}}, nil
		}, back)
	}
	assert.Equal(t, map[string]float64{"2026-12-10": 1, "2026-12-11": 8}, dayTotals(t, u, back, 7))
}

// A reporter's scope's gap is asked for in the report's answer, with from;
// the next report's days fill it.
func TestGapFillLauncher(t *testing.T) {
	first := time.Date(2026, 12, 10, 9, 20, 0, 0, time.UTC)
	u, db := open(t, t.TempDir(), first)
	defer func() { require.NoError(t, db.Close()) }()
	hours := func(at time.Time, usd float64) []instanceapi.SummaryHour {
		return []instanceapi.SummaryHour{{Hour: at.Truncate(time.Hour), USD: usd, Models: []instanceapi.SummaryModelSpend{model("default", "m", usd, 1)}}}
	}
	report := func(at time.Time, scope hostapi.UsageScope) hostapi.UsageReportResponse {
		scope.Scope, scope.Agent, scope.Directory = "s1", "claude", "w"
		return u.Report("host-a", []hostapi.UsageScope{scope}, noneLive, at)
	}
	resp := report(first, hostapi.UsageScope{Hours: hours(first, 1)})
	require.Len(t, resp.Backfill, 1)
	report(first, hostapi.UsageScope{Hours: hours(first, 1), Days: []instanceapi.SpendHistoryDay{}})

	// Four days on: more than the 48 hours a report lists.
	back := first.Add(4 * 24 * time.Hour)
	resp = report(back, hostapi.UsageScope{Hours: hours(back, 2)})
	require.Len(t, resp.Backfill, 1)
	gap := resp.Backfill[0]
	require.NotNil(t, gap.From)
	assert.Equal(t, first.Truncate(time.Hour), *gap.From)
	assert.Equal(t, back.Truncate(time.Hour).Add(-47*time.Hour), gap.Before)

	report(back, hostapi.UsageScope{Hours: hours(back, 2), DaysFrom: gap.From, Days: []instanceapi.SpendHistoryDay{day("2026-12-10", 4), day("2026-12-11", 8)}})
	resp = report(back, hostapi.UsageScope{Hours: hours(back, 2)})
	assert.Empty(t, resp.Backfill, "filled")
	assert.Equal(t, map[string]float64{"2026-12-10": 4, "2026-12-11": 8, "2026-12-14": 2}, dayTotals(t, u, back, 7))
}

// An instance before 6.1 answers 404: logged at Debug, with one Info line
// saying how many there are, and asked again only once its run or version
// changes, not every hour.
func TestTooOldInstance(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)
	var logs bytes.Buffer
	db, err := hubdb.Open(filepath.Join(t.TempDir(), hubdb.FileName), nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	u, err := New(db, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})), now)
	require.NoError(t, err)
	old := alpha
	old.Version = "6.0.0"
	u.SetSpend("s1", old, nil, now)
	other := beta
	other.Version = "5.24.0"
	u.SetSpend("s2", other, nil, now)
	fetches := 0
	fetch := func(context.Context, string, time.Time, time.Time) (instanceapi.SpendHistory, error) {
		fetches++
		return instanceapi.SpendHistory{}, ErrNoHistory
	}
	for _, scope := range u.toBackfill(now) {
		u.backfill(context.Background(), scope, fetch, now)
	}
	u.tellTooOld()
	assert.Equal(t, 2, fetches)
	assert.Empty(t, u.toBackfill(now.Add(3*time.Hour)), "not again hourly")
	assert.NotContains(t, logs.String(), "Couldn't read")
	assert.Contains(t, logs.String(), "2 instances are older than 6.1")
	u.tellTooOld()
	assert.Equal(t, 1, bytes.Count(logs.Bytes(), []byte("older than 6.1")), "said once")

	updated := old
	updated.Version, updated.ServerID = "6.2.0", "run-9"
	u.SetSpend("s1", updated, nil, now)
	assert.Equal(t, []string{"s1"}, u.toBackfill(now.Add(3*time.Hour)), "asked again once updated")
}

// The activity ledger's hours (lib/hubdb's migration that retired it) count only for
// what the history's own rows lack: of the same hour first, then of the
// same UTC day's day rows; nothing counts twice, and nothing is lost.
func TestImportCountsWhatHistoryLacks(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)
	u, db := open(t, t.TempDir(), now)
	defer func() { require.NoError(t, db.Close()) }()
	at := func(day, hour int) int64 { return time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC).Unix() }
	for _, r := range []struct {
		at  int64
		usd float64
	}{{at(17, 10), 5}, {at(17, 11), 3}, {at(15, 10), 6}, {at(14, 10), 6}, {at(13, 9), 2}} {
		_, err := db.SQL().Exec("INSERT INTO usage_hours (scope, at, provider, model, source, usd, input, output, cache_write, cache_read) VALUES ('', ?, '', '', 'activity-import', ?, 0, 0, 0, 0)", r.at, r.usd)
		require.NoError(t, err)
	}
	_, err := db.SQL().Exec("INSERT INTO usage_work_hours (instance_id, at, seconds) VALUES ('', ?, 3600)", at(17, 10))
	require.NoError(t, err)
	// The history has the hour at 11 on the 17th, and half the work at 10.
	u.SetSpend("s1", alpha, []instanceapi.SummaryHour{{Hour: time.Unix(at(17, 11), 0), USD: 3}}, now)
	u.AddWork(alpha, time.Unix(at(17, 10), 0), time.Unix(at(17, 10)+1800, 0), now)
	// And backfilled days: less than the ledger on the 15th, more on the 14th.
	u.mu.Lock()
	u.backfills["s1"] = []instanceapi.SpendHistoryDay{day("2026-12-15", 4), day("2026-12-14", 10)}
	u.changedLocked()
	u.mu.Unlock()

	assert.Equal(t, map[string]float64{"2026-12-13": 2, "2026-12-14": 10, "2026-12-15": 6, "2026-12-17": 8}, dayTotals(t, u, now, 7))
	days, since, err := u.Days(time.UTC, time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC), 1, now, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(3600), days[0].WorkSeconds, "the ledger's hour, not 3600 and 1800")
	assert.Equal(t, "2026-12-13", since.UTC().Format(time.DateOnly))

	// The usage history counts the same, the ledger's hours under Not reported.
	body, err := u.history("7d", "agent", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, 26.0, body.Totals.USD)
	assert.Contains(t, keys(body.Series), "")
}
