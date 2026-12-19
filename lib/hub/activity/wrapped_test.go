package activity

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/instanceapi"
)

// yearDays is a day of activity for each of works, from first: the work
// seconds of each, and a dollar of spend on each day with work.
func yearDays(t *testing.T, first string, works ...int64) []activityDay {
	t.Helper()
	start, err := time.Parse(time.DateOnly, first)
	require.NoError(t, err)
	days := make([]activityDay, len(works))
	for n, work := range works {
		days[n] = activityDay{Date: start.AddDate(0, 0, n).Format(time.DateOnly), WorkSeconds: work}
		if work > 0 {
			days[n].USD = 1
			days[n].Tokens = instanceapi.SummaryTokens{Input: 10, Total: 10}
		}
	}
	return days
}

func TestSummarizeYear(t *testing.T) {
	for _, tc := range []struct {
		name  string
		in    wrappedInput
		check func(t *testing.T, body wrappedBody)
	}{
		{
			name: "empty hub",
			in:   wrappedInput{year: 2026, timeZone: "UTC", today: "2026-12-04", since: "2026-12-04", days: yearDays(t, "2026-12-04", 0)},
			check: func(t *testing.T, body wrappedBody) {
				assert.Equal(t, "2026-12-04", body.From)
				assert.Equal(t, "2026-12-04", body.To)
				assert.Empty(t, body.BreakdownSince)
				assert.Zero(t, body.WorkSeconds)
				assert.Zero(t, body.ActiveDays)
				assert.Equal(t, wrappedStreak{}, body.LongestStreak)
				assert.Zero(t, body.CurrentStreak)
				assert.Nil(t, body.BestMonth)
				assert.Nil(t, body.BestWeekday)
				assert.Nil(t, body.BusiestDay)
				assert.Len(t, body.Months, 12)
				assert.Len(t, body.Weekdays, 7)
				assert.Len(t, body.Days, 1)
				assert.NotNil(t, body.Agents)
				assert.NotNil(t, body.Projects)
				assert.Equal(t, wrappedDispatch{}, body.Dispatch)
			},
		},
		{
			name: "no day counted",
			in:   wrappedInput{year: 2025, timeZone: "UTC", today: "2026-12-04", since: "2026-11-03"},
			check: func(t *testing.T, body wrappedBody) {
				assert.Empty(t, body.From)
				assert.Empty(t, body.To)
				assert.NotNil(t, body.Days)
				assert.Empty(t, body.Days)
				assert.Len(t, body.Months, 12)
			},
		},
		{
			// 2026-11-01 is a Sunday.
			name: "streaks and bests",
			in:   wrappedInput{year: 2026, today: "2026-11-10", since: "2026-11-01", days: yearDays(t, "2026-11-01", 10, 20, 0, 5, 5, 5, 0, 100, 0, 1)},
			check: func(t *testing.T, body wrappedBody) {
				assert.Equal(t, "2026-11-01", body.From)
				assert.Equal(t, "2026-11-10", body.To)
				assert.Equal(t, int64(146), body.WorkSeconds)
				assert.InDelta(t, 7.0, body.USD, 1e-9)
				assert.Equal(t, 70, body.Tokens.Total)
				assert.Equal(t, 7, body.ActiveDays)
				assert.Equal(t, wrappedStreak{Days: 3, From: "2026-11-04", To: "2026-11-06"}, body.LongestStreak)
				assert.Equal(t, 1, body.CurrentStreak)
				require.NotNil(t, body.BusiestDay)
				assert.Equal(t, wrappedDay{Date: "2026-11-08", WorkSeconds: 100}, *body.BusiestDay)
				require.NotNil(t, body.BestMonth)
				assert.Equal(t, wrappedBestMonth{Month: 11, WorkSeconds: 146}, *body.BestMonth)
				assert.Equal(t, wrappedMonth{WorkSeconds: 146, USD: 7}, body.Months[10])
				assert.Zero(t, body.Months[0].WorkSeconds)
				// Sundays: Nov 1 (10) and Nov 8 (100).
				assert.Equal(t, int64(110), body.Weekdays[0].WorkSeconds)
				require.NotNil(t, body.BestWeekday)
				assert.Equal(t, wrappedBestWeekday{Weekday: 0, WorkSeconds: 110}, *body.BestWeekday)
				assert.Len(t, body.Days, 10)
			},
		},
		{
			name: "current streak up to yesterday",
			in:   wrappedInput{year: 2026, today: "2026-11-05", days: yearDays(t, "2026-11-01", 0, 1, 1, 1, 0)},
			check: func(t *testing.T, body wrappedBody) {
				assert.Equal(t, 3, body.CurrentStreak)
			},
		},
		{
			name: "current streak today",
			in:   wrappedInput{year: 2026, today: "2026-11-05", days: yearDays(t, "2026-11-01", 1, 0, 1, 1, 1)},
			check: func(t *testing.T, body wrappedBody) {
				assert.Equal(t, 3, body.CurrentStreak)
				assert.Equal(t, wrappedStreak{Days: 3, From: "2026-11-03", To: "2026-11-05"}, body.LongestStreak)
			},
		},
		{
			name: "a year past has no current streak",
			in:   wrappedInput{year: 2025, today: "2026-01-02", days: yearDays(t, "2025-12-30", 1, 1)},
			check: func(t *testing.T, body wrappedBody) {
				assert.Zero(t, body.CurrentStreak)
				assert.Equal(t, 2, body.LongestStreak.Days)
				assert.Equal(t, 12, body.BestMonth.Month)
			},
		},
		{
			name: "the earliest of equals",
			in:   wrappedInput{year: 2026, today: "2026-12-31", days: yearDays(t, "2026-11-30", 5, 5, 0, 5, 5)},
			check: func(t *testing.T, body wrappedBody) {
				assert.Equal(t, "2026-11-30", body.LongestStreak.From)
				assert.Equal(t, "2026-11-30", body.BusiestDay.Date)
				// November has 5, December 15.
				assert.Equal(t, 12, body.BestMonth.Month)
				// Mon 5, Tue 5, Thu 5, Fri 5.
				assert.Equal(t, 1, body.BestWeekday.Weekday)
			},
		},
		{
			name: "breakdown",
			in: wrappedInput{year: 2026, today: "2026-12-04", bySince: "2026-12-01", days: yearDays(t, "2026-12-01", 1), by: map[string]activityRow{
				"agent/claude": {work: 100, usd: 1.25}, "agent/codex": {work: 300, usd: 0.5}, "agent/pi": {usd: 0.1}, "agent/agy": {},
				"project/a": {work: 50}, "project/b": {work: 60}, "project/c": {work: 70}, "project/d": {work: 80}, "project/e": {work: 90},
				"project/f": {work: 10, usd: 3}, "project/g": {usd: 9}, "project/h": {},
				byIssues: {count: 14}, byPullRequests: {count: 9}, byMerged: {count: 7},
			}},
			check: func(t *testing.T, body wrappedBody) {
				assert.Equal(t, "2026-12-01", body.BreakdownSince)
				assert.Equal(t, []wrappedAgent{{Agent: "codex", WorkSeconds: 300, USD: 0.5}, {Agent: "claude", WorkSeconds: 100, USD: 1.25}, {Agent: "pi", USD: 0.1}}, body.Agents)
				names := make([]string, 0, len(body.Projects))
				for _, p := range body.Projects {
					names = append(names, p.Name)
				}
				assert.Equal(t, []string{"e", "d", "c", "b", "a"}, names)
				assert.Equal(t, 6, body.Instances, "a to f worked")
				assert.Equal(t, wrappedDispatch{Issues: 14, PullRequests: 9, Merged: 7}, body.Dispatch)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.check(t, summarizeYear(tc.in))
		})
	}
}

// The year in review counts the days of /api/activity: from the first the
// hub kept or January 1st, to today or December 31st, in the time zone;
// its agents and projects count each hour in its day too.
func TestActivityWrapped(t *testing.T) {
	started := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	a, u, _, closeAll := openActivity(t, t.TempDir(), started)
	defer func() { require.NoError(t, closeAll()) }()
	dev1 := usage.Subject{ID: "dev:1", Name: "api", Agent: instanceapi.AgentTypeClaude}
	dev2 := usage.Subject{ID: "dev:2", Name: "web", Agent: instanceapi.AgentTypeCodex}
	// 16:00 UTC on Dec 31 is midnight Jan 1 in Taipei.
	u.AddWork(dev1, started, started.Add(time.Hour), started.Add(time.Hour))
	newYear := time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)
	u.AddWork(dev1, newYear.Add(-30*time.Minute), newYear.Add(30*time.Minute), newYear.Add(30*time.Minute))
	now := time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC)
	working := map[string]usage.Working{"dev:2": {Since: now.Add(-time.Hour), Subject: dev2}}
	wrapped := func(loc *time.Location, year int, working map[string]usage.Working) wrappedBody {
		body, err := a.wrapped(loc, year, now, working)
		require.NoError(t, err)
		return body
	}

	body := wrapped(time.UTC, 2026, working)
	assert.Equal(t, "2026-11-03", body.From)
	assert.Equal(t, "2026-12-31", body.To)
	assert.Equal(t, "2026-11-03", body.Since)
	assert.Equal(t, "2026-11-03", body.BreakdownSince)
	assert.Len(t, body.Days, 59)
	assert.Equal(t, int64(3600+3600), body.WorkSeconds)
	assert.Zero(t, body.CurrentStreak, "a year past")
	assert.Equal(t, []wrappedAgent{{Agent: "claude", WorkSeconds: 7200}}, body.Agents)
	assert.Equal(t, []wrappedProject{{Name: "api", WorkSeconds: 7200}}, body.Projects)

	taipei, err := time.LoadLocation("Asia/Taipei")
	require.NoError(t, err)
	body = wrapped(taipei, 2026, working)
	assert.Equal(t, "2026-12-31", body.To)
	assert.Equal(t, int64(3600+1800), body.WorkSeconds, "the half hour after midnight is 2027's")
	assert.Equal(t, int64(3600+1800), body.Agents[0].WorkSeconds, "and its agent's 2027's")

	body = wrapped(taipei, 2027, working)
	assert.Equal(t, "2027-01-01", body.From)
	assert.Equal(t, "2027-01-01", body.To)
	assert.Equal(t, int64(1800+3600), body.WorkSeconds, "with the work going on")
	assert.Equal(t, 1, body.CurrentStreak)
	assert.Equal(t, []wrappedAgent{{Agent: "codex", WorkSeconds: 3600}, {Agent: "claude", WorkSeconds: 1800}}, body.Agents)

	// Its days are those of /api/activity.
	activity, err := a.days(taipei, 60, now, working)
	require.NoError(t, err)
	assert.Equal(t, activity.Since, wrapped(taipei, 2026, working).Since)
	var total int64
	for _, day := range activity.Days {
		if day.Date >= "2026-01-01" && day.Date <= "2026-12-31" {
			total += day.WorkSeconds
		}
	}
	assert.Equal(t, total, wrapped(taipei, 2026, working).WorkSeconds)

	body = wrapped(time.UTC, 2025, nil)
	assert.Empty(t, body.From)
	assert.Empty(t, body.Days)
	assert.Equal(t, "2026-11-03", body.BreakdownSince)
}

// A whole year has every day, and a leap year's February 29th.
func TestActivityWrappedWholeYear(t *testing.T) {
	a, u, _, closeAll := openActivity(t, t.TempDir(), time.Date(2023, 6, 1, 0, 0, 0, 0, time.UTC))
	defer func() { require.NoError(t, closeAll()) }()
	at := time.Date(2023, 12, 31, 12, 0, 0, 0, time.UTC)
	u.AddWork(usage.Subject{ID: "dev:1"}, at, at.Add(time.Minute), at.Add(time.Minute))
	now := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
	body, err := a.wrapped(time.UTC, 2024, now, nil)
	require.NoError(t, err)
	assert.Equal(t, "2024-01-01", body.From)
	assert.Equal(t, "2024-03-01", body.To)
	assert.Len(t, body.Days, 31+29+1)
	body, err = a.wrapped(time.UTC, 2023, now, nil)
	require.NoError(t, err)
	assert.Equal(t, "2023-06-01", body.From)
	assert.Equal(t, "2023-12-31", body.To)
	assert.Equal(t, int64(60), body.WorkSeconds)
}
