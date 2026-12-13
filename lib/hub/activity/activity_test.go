package activity

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
)

func spendHour(at time.Time, usd float64, input int) instanceapi.SummaryHour {
	return instanceapi.SummaryHour{Hour: at, USD: usd, Tokens: instanceapi.SummaryTokens{Input: input, Total: input}}
}

// A span of work goes into the hours it covers.
func TestActivityWorkSplitsHours(t *testing.T) {
	start := time.Date(2026, 11, 3, 9, 50, 0, 0, time.UTC)
	a := emptyActivity(start)
	a.AddWork(Who{id: "dev:1"}, start, start.Add(20*time.Minute), start.Add(20*time.Minute))
	assert.Equal(t, int64(600), a.hours[time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC).Unix()].work)
	assert.Equal(t, int64(600), a.hours[time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC).Unix()].work)
}

// The days are those of the time zone asked for: an hour counts in the
// day it starts in there.
func TestActivityTimeZone(t *testing.T) {
	a := emptyActivity(time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC))
	now := time.Date(2026, 11, 3, 20, 30, 0, 0, time.UTC)
	a.SetSpend("s", Who{}, []instanceapi.SummaryHour{
		spendHour(time.Date(2026, 11, 3, 15, 0, 0, 0, time.UTC), 1, 1),
		spendHour(time.Date(2026, 11, 3, 16, 0, 0, 0, time.UTC), 2, 2),
	}, now)
	taipei, err := time.LoadLocation("Asia/Taipei")
	require.NoError(t, err)
	body := a.days(taipei, 3, now, nil)
	assert.Equal(t, "Asia/Taipei", body.TimeZone)
	require.Len(t, body.Days, 3)
	assert.Equal(t, []string{"2026-11-02", "2026-11-03", "2026-11-04"}, []string{body.Days[0].Date, body.Days[1].Date, body.Days[2].Date})
	assert.InDelta(t, 1.0, body.Days[1].USD, 1e-9, "15:00 UTC is 23:00 in Taipei")
	assert.InDelta(t, 2.0, body.Days[2].USD, 1e-9, "16:00 UTC is midnight")
	assert.Equal(t, "2026-11-03", body.Since)
}

// The activity keeps a year and a day; the scopes it keeps apart are
// bounded.
func TestActivityPrune(t *testing.T) {
	start := time.Date(2025, 11, 1, 0, 0, 0, 0, time.UTC)
	a := emptyActivity(start)
	a.AddWork(Who{id: "dev:1"}, start, start.Add(time.Hour), start)
	a.SetSpend("s", Who{}, []instanceapi.SummaryHour{spendHour(start, 1, 1)}, start)
	later := start.Add(activityKeep + 2*time.Hour)
	a.AddWork(Who{id: "dev:1"}, later.Add(-time.Hour), later, later)
	assert.Len(t, a.hours, 1, "the year-old hours went")
	assert.Empty(t, a.recent)

	for n := range maxActivityScopes + 5 {
		a.SetSpend(string(rune('a'+n%26))+time.Duration(n).String(), Who{}, []instanceapi.SummaryHour{spendHour(later.Truncate(time.Hour), 1, 1)}, later)
	}
	assert.Len(t, a.recent, maxActivityScopes)
}

// The activity in the database: read back the same; an hour that became
// final while the hub didn't run adds up when it starts again; an
// activity.json that doesn't parse is moved aside and not imported.
func TestActivityFile(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 3, 9, 30, 0, 0, time.UTC)
	a, closeA, err := openActivity(dir, now)
	require.NoError(t, err)
	a.AddWork(Who{id: "dev:1"}, now.Add(-2*time.Hour), now, now)
	a.SetSpend("s", Who{}, []instanceapi.SummaryHour{spendHour(now.Truncate(time.Hour), 1.25, 40)}, now)
	a.SetSpend("old", Who{}, []instanceapi.SummaryHour{spendHour(now.Add(-47*time.Hour).Truncate(time.Hour), 2, 2)}, now)
	require.NoError(t, closeA())

	read, closeRead, err := openActivity(dir, now)
	require.NoError(t, err)
	assert.Equal(t, a.days(time.UTC, 3, now, nil), read.days(time.UTC, 3, now, nil))
	assert.Equal(t, a.counted["dev:1"].Unix(), read.counted["dev:1"].Unix())
	assert.Equal(t, a.started, read.started)
	require.NoError(t, closeRead())

	// Read two days on: the old scope's hour is final.
	later, closeLater, err := openActivity(dir, now.Add(24*time.Hour))
	require.NoError(t, err)
	assert.NotContains(t, later.recent, "old")
	require.Contains(t, later.hours, now.Add(-47*time.Hour).Truncate(time.Hour).Unix())
	assert.InDelta(t, 2.0, later.hours[now.Add(-47*time.Hour).Truncate(time.Hour).Unix()].usd, 1e-9)
	require.NoError(t, closeLater())

	damaged := t.TempDir()
	path := filepath.Join(damaged, "activity.json")
	require.NoError(t, os.WriteFile(path, []byte("{nope"), 0o600))
	fresh, closeFresh, err := openActivity(damaged, now)
	require.NoError(t, err)
	assert.Empty(t, fresh.hours)
	matches, err := filepath.Glob(path + ".corrupt-*")
	require.NoError(t, err)
	assert.Len(t, matches, 1)
	require.NoError(t, closeFresh())
}
