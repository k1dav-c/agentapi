package hub

import (
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
)

// The store's changes as the activity (lib/hub/activity) takes them,
// read back through its routes; its own tests are in its package.

// dayOf is the day date of body; it fails the test when body hasn't it.
func dayOf(t *testing.T, body activityDays, date string) activityDay {
	t.Helper()
	for _, day := range body.Days {
		if day.Date == date {
			return day
		}
	}
	require.Failf(t, "no such day", "%s", date)
	return activityDay{}
}

func spendHour(at time.Time, usd float64, input int) instanceapi.SummaryHour {
	return instanceapi.SummaryHour{Hour: at, USD: usd, Tokens: instanceapi.SummaryTokens{Input: input, Total: input}}
}

// spendSummary is a summary of scope that lists hours.
func spendSummary(status instanceapi.AgentStatus, scope string, hours ...instanceapi.SummaryHour) instanceapi.SummaryBody {
	return instanceapi.SummaryBody{Status: status, Attention: instanceapi.AttentionNone, Spend: &instanceapi.SummarySpend{Scope: scope, Hours: hours}}
}

// The work time of each span that ends goes into the hours it covers; the
// span going on counts up to the request.
func TestActivityWork(t *testing.T) {
	clock := workClock(t) // 09:00 UTC
	s, err := newTrackedStore(filepath.Join(t.TempDir(), "instances.json"), slog.New(slog.DiscardHandler), clock)
	require.NoError(t, err)
	_, _ = s.update("dev:1", true, func(i *Instance) { i.URL = "http://dev:1" })
	clock.Advance(50 * time.Minute)
	summarize(t, s.store, "dev:1", workingSummary)
	clock.Advance(20 * time.Minute)
	summarize(t, s.store, "dev:1", idleSummary)
	today := dayOf(t, s.activityDays(time.UTC, 7), "2026-11-03")
	assert.Equal(t, int64(1200), today.WorkSeconds)

	// Going on: counted as of the request, and once it ends, once.
	summarize(t, s.store, "dev:1", workingSummary)
	clock.Advance(5 * time.Minute)
	assert.Equal(t, int64(1500), dayOf(t, s.activityDays(time.UTC, 7), "2026-11-03").WorkSeconds)
	summarize(t, s.store, "dev:1", idleSummary)
	assert.Equal(t, int64(1500), dayOf(t, s.activityDays(time.UTC, 7), "2026-11-03").WorkSeconds)

	// Two instances add up.
	_, _ = s.update("dev:2", true, func(i *Instance) { i.URL = "http://dev:2" })
	summarize(t, s.store, "dev:1", workingSummary)
	summarize(t, s.store, "dev:2", workingSummary)
	clock.Advance(time.Minute)
	assert.Equal(t, int64(1620), dayOf(t, s.activityDays(time.UTC, 7), "2026-11-03").WorkSeconds)

	// Forgetting one at work keeps what it did.
	require.True(t, s.remove("dev:2"))
	assert.Equal(t, int64(1620), dayOf(t, s.activityDays(time.UTC, 7), "2026-11-03").WorkSeconds)
}

// A hub that starts again on its database counts no work twice: the work
// the instances' logs have that the activity doesn't, and nothing else.
func TestActivityWorkRestart(t *testing.T) {
	clock := workClock(t)
	path := filepath.Join(t.TempDir(), "instances.json")
	s, err := newTrackedStore(path, slog.New(slog.DiscardHandler), clock)
	require.NoError(t, err)
	_, _ = s.update("dev:1", true, func(i *Instance) { i.URL = "http://dev:1" })
	summarize(t, s.store, "dev:1", workingSummary)
	clock.Advance(10 * time.Minute)
	summarize(t, s.store, "dev:1", idleSummary)
	summarize(t, s.store, "dev:1", workingSummary)
	clock.Advance(5 * time.Minute)
	// Killed: the span going on ends where the hub last heard of the
	// instance, which these summaries don't say, so it doesn't count.
	require.NoError(t, s.flush())
	require.NoError(t, s.kill())

	again, err := newTrackedStore(path, slog.New(slog.DiscardHandler), clock)
	require.NoError(t, err)
	worked := dayOf(t, again.activityDays(time.UTC, 1), "2026-11-03").WorkSeconds
	assert.Equal(t, int64(600), worked)
	require.NoError(t, again.close())

	third, err := newTrackedStore(path, slog.New(slog.DiscardHandler), clock)
	require.NoError(t, err)
	assert.Equal(t, worked, dayOf(t, third.activityDays(time.UTC, 1), "2026-11-03").WorkSeconds)
	require.NoError(t, third.close())
}

// A scope's spend in an hour is what its latest summary says of it:
// growing within the hour, the same from two instances of one scope, and
// nothing from a summary without hours.
func TestActivitySpend(t *testing.T) {
	clock := workClock(t) // 09:00 UTC
	s, err := newTrackedStore(filepath.Join(t.TempDir(), "instances.json"), slog.New(slog.DiscardHandler), clock)
	require.NoError(t, err)
	for _, id := range []string{"a", "b", "c", "old"} {
		_, _ = s.update(id, true, func(i *Instance) { i.URL = "http://" + id })
	}
	eight, nine := time.Date(2026, 11, 3, 8, 0, 0, 0, time.UTC), time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	summarize(t, s.store, "a", spendSummary(instanceapi.AgentStatusStable, "s1", spendHour(eight, 1, 100), spendHour(nine, 0.5, 10)))
	summarize(t, s.store, "b", spendSummary(instanceapi.AgentStatusStable, "s1", spendHour(eight, 1, 100), spendHour(nine, 0.5, 10)))
	summarize(t, s.store, "c", spendSummary(instanceapi.AgentStatusStable, "s2", spendHour(nine, 2, 1000)))
	old := spendSummary(instanceapi.AgentStatusStable, "s3")
	old.Spend.DayUSD = 50
	summarize(t, s.store, "old", old)
	day := dayOf(t, s.activityDays(time.UTC, 1), "2026-11-03")
	assert.InDelta(t, 3.5, day.USD, 1e-9)
	assert.Equal(t, instanceapi.SummaryTokens{Input: 1110, Total: 1110}, day.Tokens)

	// The hour grows.
	summarize(t, s.store, "a", spendSummary(instanceapi.AgentStatusStable, "s1", spendHour(eight, 1, 100), spendHour(nine, 0.75, 20)))
	day = dayOf(t, s.activityDays(time.UTC, 1), "2026-11-03")
	assert.InDelta(t, 3.75, day.USD, 1e-9)
	assert.Equal(t, 1120, day.Tokens.Total)

	// Two days on, the hours are final: the totals stay, and a summary that
	// still lists them doesn't count them again.
	clock.Advance(49 * time.Hour)
	summarize(t, s.store, "b", spendSummary(instanceapi.AgentStatusStable, "s1", spendHour(eight, 1, 100), spendHour(nine, 0.9, 30)))
	day = dayOf(t, s.activityDays(time.UTC, 7), "2026-11-03")
	assert.InDelta(t, 3.75, day.USD, 1e-9)
	assert.Equal(t, "2026-11-03", s.activityDays(time.UTC, 7).Since)
}

// An instance's work goes to its agent and project; an agent the hub
// doesn't know is other, and an instance without a name is its ID. (How
// the breakdown splits it by UTC day: lib/hub/activity's tests.)
func TestActivityByWork(t *testing.T) {
	clock := workClock(t) // 2026-11-03 09:00 UTC
	s, err := newTrackedStore(filepath.Join(t.TempDir(), "instances.json"), slog.New(slog.DiscardHandler), clock)
	require.NoError(t, err)
	_, _ = s.update("dev:1", true, func(i *Instance) {
		i.URL, i.AgentType, i.Name = "http://dev:1", instanceapi.AgentTypeClaude, "checkout-api"
	})
	_, _ = s.update("dev:2", true, func(i *Instance) { i.URL, i.AgentType = "http://dev:2", "aider" })
	assert.Empty(t, s.wrapped(2026).BreakdownSince, "nothing recorded yet")

	summarize(t, s.store, "dev:1", workingSummary)
	summarize(t, s.store, "dev:2", workingSummary)
	clock.Advance(15 * time.Hour) // to 00:00 the next day
	clock.Advance(30 * time.Minute)
	summarize(t, s.store, "dev:1", idleSummary)
	summarize(t, s.store, "dev:2", idleSummary)

	year := s.wrapped(2026)
	assert.Equal(t, map[string]int64{"claude": 15*3600 + 1800, "other": 15*3600 + 1800}, year.agents())
	assert.Equal(t, map[string]int64{"checkout-api": 15*3600 + 1800, "dev:2": 15*3600 + 1800}, year.projects())
	assert.Equal(t, "2026-11-03", year.BreakdownSince, "since the first hour of work")

	// Forgetting one at work counts its work too.
	summarize(t, s.store, "dev:1", workingSummary)
	clock.Advance(time.Minute)
	require.True(t, s.remove("dev:1"))
	assert.Equal(t, int64(15*3600+1860), s.wrapped(2026).agents()["claude"])
}

// A summary whose spend didn't change reaches the usage history once an
// hour anyway: it notes the hours each scope's summaries came in, to find
// those they didn't.
func TestSpendHeardHourly(t *testing.T) {
	clock := workClock(t) // 09:00 UTC
	s, err := newTrackedStore(filepath.Join(t.TempDir(), "instances.json"), slog.New(slog.DiscardHandler), clock)
	require.NoError(t, err)
	var heard []time.Time
	s.onChange(func(c change) {
		if c.kind == changeSpend {
			heard = append(heard, c.at)
		}
	})
	_, _ = s.update("a", true, func(i *Instance) { i.URL = "http://a" })
	nine := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	same := spendSummary(instanceapi.AgentStatusStable, "s1", spendHour(nine, 1, 100))
	summarize(t, s.store, "a", same)
	clock.Advance(10 * time.Minute)
	summarize(t, s.store, "a", same)
	assert.Len(t, heard, 1, "unchanged within the hour")
	clock.Advance(time.Hour)
	summarize(t, s.store, "a", same)
	assert.Len(t, heard, 2, "unchanged, in another hour")
}
