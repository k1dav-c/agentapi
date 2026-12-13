package hub

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/instanceapi"
)

// byRow is the breakdown's row of key on the UTC day of at, zero when
// missing.
func byRow(a *activity, key string, at time.Time) activityRow {
	a.mu.Lock()
	defer a.mu.Unlock()
	if row := a.by[key][dayOfUTC(at.Unix())]; row != nil {
		return *row
	}
	return activityRow{}
}

// An instance's work goes to its agent and project, split by UTC day;
// an agent the hub doesn't know is other, and an instance without a name
// is its ID.
func TestActivityByWork(t *testing.T) {
	clock := workClock(t) // 2026-11-03 09:00 UTC
	s, err := newTrackedStore("", slog.New(slog.DiscardHandler), clock)
	require.NoError(t, err)
	_, _ = s.update("dev:1", true, func(i *Instance) {
		i.URL, i.AgentType, i.Name = "http://dev:1", instanceapi.AgentTypeClaude, "checkout-api"
	})
	_, _ = s.update("dev:2", true, func(i *Instance) { i.URL, i.AgentType = "http://dev:2", "aider" })
	assert.True(t, s.activity.bySince.IsZero(), "nothing recorded yet")

	summarize(t, s.store, "dev:1", workingSummary)
	summarize(t, s.store, "dev:2", workingSummary)
	clock.Advance(15 * time.Hour) // to 00:00 the next day
	clock.Advance(30 * time.Minute)
	summarize(t, s.store, "dev:1", idleSummary)
	summarize(t, s.store, "dev:2", idleSummary)

	day1, day2 := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)
	assert.Equal(t, int64(15*3600), byRow(s.activity, "agent/claude", day1).work)
	assert.Equal(t, int64(1800), byRow(s.activity, "agent/claude", day2).work)
	assert.Equal(t, int64(15*3600), byRow(s.activity, "project/checkout-api", day1).work)
	assert.Equal(t, int64(1800), byRow(s.activity, "agent/other", day2).work)
	assert.Equal(t, int64(1800), byRow(s.activity, "project/dev:2", day2).work)
	assert.Equal(t, clock.Now(), s.activity.bySince, "since the first row")

	// Forgetting one at work counts its work too.
	summarize(t, s.store, "dev:1", workingSummary)
	clock.Advance(time.Minute)
	require.True(t, s.remove("dev:1"))
	assert.Equal(t, int64(1860), byRow(s.activity, "agent/claude", day2).work)
}

// A scope's spend goes to the agent and project of the instance that last
// set its hours, once the hours are final, and after a restart too.
func TestActivityBySpend(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 3, 9, 30, 0, 0, time.UTC)
	nine := now.Truncate(time.Hour)
	a, closeA, err := openActivity(dir, now)
	require.NoError(t, err)
	codex := activityWho{id: "a", agent: "agent/codex", project: "project/web"}
	a.setSpend("s1", activityWho{id: "b", agent: "agent/claude", project: "project/old"}, []instanceapi.SummaryHour{spendHour(nine, 1, 1)}, now)
	a.setSpend("s1", codex, []instanceapi.SummaryHour{spendHour(nine, 2, 2)}, now)
	assert.Zero(t, byRow(a, "agent/codex", nine).usd, "not final yet")
	require.NoError(t, closeA())

	later := now.Add(activityRecent + time.Hour)
	read, closeRead, err := openActivity(dir, later)
	require.NoError(t, err)
	assert.InDelta(t, 2.0, byRow(read, "agent/codex", nine).usd, 1e-9)
	assert.InDelta(t, 2.0, byRow(read, "project/web", nine).usd, 1e-9)
	assert.Zero(t, byRow(read, "agent/claude", nine).usd)
	assert.Empty(t, read.scopes, "forgotten with the scope's hours")
	assert.Equal(t, later, read.bySince)
	require.NoError(t, closeRead())
}

// The breakdown keeps at most maxActivityKeys keys, but always the
// agents' and the dispatch's, and forgets what is a year old.
func TestActivityByBounds(t *testing.T) {
	now := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	a := emptyActivity(now)
	for n := range maxActivityKeys + 5 {
		id := fmt.Sprintf("dev:%d", n)
		a.addWork(activityWho{id: id, project: "project/" + id}, now, now.Add(time.Minute), now)
	}
	assert.Len(t, a.by, maxActivityKeys)
	a.addWork(activityWho{id: "x", agent: "agent/pi", project: "project/x"}, now, now.Add(time.Minute), now)
	a.addCount(byIssues, now)
	assert.Len(t, a.by, maxActivityKeys+2)
	assert.NotContains(t, a.by, "project/x")
	assert.Equal(t, int64(1), byRow(a, byIssues, now).count)

	later := now.Add(activityKeep + 24*time.Hour)
	a.addCount(byMerged, later)
	assert.Len(t, a.by, 1, "the year-old days went, and their keys")
	assert.Equal(t, int64(1), byRow(a, byMerged, later).count)
}

// The database keeps the breakdown; activity.json of a hub before it
// imports.
func TestActivityByFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "activity.json")
	now := time.Date(2026, 11, 3, 9, 30, 0, 0, time.UTC)
	require.NoError(t, os.WriteFile(path, []byte(`{"version":1,"started":"2026-11-01T00:00:00Z","hours":[[1762160400,60,1,1,0,0,0]]}`), 0o600))
	a, closeA, err := openActivity(dir, now)
	require.NoError(t, err)
	assert.Len(t, a.hours, 1)
	assert.Empty(t, a.by)
	who := activityWho{id: "dev:1", agent: "agent/claude", project: "project/api"}
	a.addWork(who, now.Add(-time.Hour), now, now)
	a.setSpend("s", who, []instanceapi.SummaryHour{spendHour(now.Truncate(time.Hour), 1, 1)}, now)
	a.addCount(byPullRequests, now)
	require.NoError(t, closeA())

	read, closeRead, err := openActivity(dir, now)
	require.NoError(t, err)
	assert.Equal(t, a.by, read.by)
	assert.Equal(t, a.scopes, read.scopes)
	assert.Equal(t, a.bySince, read.bySince)
	assert.Equal(t, a.hours, read.hours)
	require.NoError(t, closeRead())
}

// A job's round counts once when it starts, once when its pull request
// opens and once when it ends done with one.
func TestActivityCountJob(t *testing.T) {
	now := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	pr := "https://github.com/o/r/pull/2"
	for _, tc := range []struct {
		name          string
		before, after jobRound
		want          [3]int64 // issues, pull requests, merged
	}{
		{"new job", jobRound{}, jobRound{round: 1, state: dispatch.JobStarting}, [3]int64{1, 0, 0}},
		{"working", jobRound{round: 1, state: dispatch.JobStarting}, jobRound{round: 1, state: dispatch.JobWorking}, [3]int64{}},
		{"pull request", jobRound{round: 1, state: dispatch.JobWorking}, jobRound{round: 1, state: dispatch.JobReview, pr: pr}, [3]int64{0, 1, 0}},
		{"pull request again", jobRound{round: 1, state: dispatch.JobReview, pr: pr}, jobRound{round: 1, state: dispatch.JobReview, pr: pr + "0"}, [3]int64{}},
		{"done with it", jobRound{round: 1, state: dispatch.JobReview, pr: pr}, jobRound{round: 1, state: dispatch.JobDone, pr: pr}, [3]int64{0, 0, 1}},
		{"done without", jobRound{round: 1, state: dispatch.JobWorking}, jobRound{round: 1, state: dispatch.JobDone}, [3]int64{}},
		{"still done", jobRound{round: 1, state: dispatch.JobDone, pr: pr}, jobRound{round: 1, state: dispatch.JobDone, pr: pr}, [3]int64{}},
		{"stopped offline", jobRound{round: 1, state: dispatch.JobStopped, pr: pr}, jobRound{round: 1, state: dispatch.JobDone, pr: pr}, [3]int64{0, 0, 1}},
		{"next round", jobRound{round: 1, state: dispatch.JobDone, pr: pr}, jobRound{round: 2, state: dispatch.JobStarting}, [3]int64{1, 0, 0}},
		{"switched agents", jobRound{round: 2, state: dispatch.JobWorking}, jobRound{round: 2, state: dispatch.JobStarting}, [3]int64{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := emptyActivity(now)
			a.countJob(tc.before, tc.after, now)
			got := [3]int64{byRow(a, byIssues, now).count, byRow(a, byPullRequests, now).count, byRow(a, byMerged, now).count}
			assert.Equal(t, tc.want, got)
		})
	}
}

// The breakdown's UTC days count in the day of the time zone their noon
// falls in.
func TestActivityBreakdown(t *testing.T) {
	now := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	a := emptyActivity(now)
	who := activityWho{id: "dev:1", agent: "agent/claude", project: "project/api"}
	a.addWork(who, time.Date(2026, 11, 2, 23, 0, 0, 0, time.UTC), time.Date(2026, 11, 3, 1, 0, 0, 0, time.UTC), now)
	a.addCount(byIssues, now)

	sums, since := a.breakdown(time.UTC, "2026-11-03", "2026-11-03")
	assert.Equal(t, "2026-11-03", since)
	assert.Equal(t, int64(3600), sums["agent/claude"].work)
	assert.Equal(t, int64(1), sums[byIssues].count)

	// Kiritimati is UTC+14: a UTC day's noon is 02:00 the next day there.
	kiritimati, err := time.LoadLocation("Pacific/Kiritimati")
	require.NoError(t, err)
	sums, since = a.breakdown(kiritimati, "2026-11-03", "2026-11-03")
	assert.Equal(t, "2026-11-03", since)
	assert.Equal(t, int64(3600), sums["agent/claude"].work, "the UTC day of Nov 2")
	assert.NotContains(t, sums, byIssues)

	empty := emptyActivity(now)
	sums, since = empty.breakdown(time.UTC, "2026-01-01", "2026-12-31")
	assert.Empty(t, sums)
	assert.Empty(t, since)
}

// A dispatch count and where the counter stands commit together: a hub
// killed before it wrote them counts the round again from the board, once;
// one killed after counts it never again; the first count on a database
// only notes where the jobs stand.
func TestActivityCountJobsCrash(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	open := func() (*activity, *Storage) { return openActivityStorage(t, dir, now) }
	started := map[string]jobRound{"o/r#1": {round: 1, state: dispatch.JobWorking}}
	opened := map[string]jobRound{"o/r#1": {round: 1, state: dispatch.JobWorking, pr: "https://github.com/o/r/pull/2"}}
	counts := func(a *activity) [2]int64 {
		return [2]int64{byRow(a, byIssues, now).count, byRow(a, byPullRequests, now).count}
	}

	// The first count notes where the jobs stand.
	a, storage := open()
	a.countJobs(started, now)
	assert.Equal(t, [2]int64{}, counts(a))
	require.NoError(t, a.flush())
	require.NoError(t, storage.db.Kill())

	// The pull request counts, but the hub is killed before it is written.
	a, storage = open()
	a.countJobs(opened, now)
	assert.Equal(t, [2]int64{0, 1}, counts(a))
	require.NoError(t, storage.db.Kill())

	// So the next start counts it from the board, and writes it.
	a, storage = open()
	assert.Equal(t, [2]int64{}, counts(a))
	a.countJobs(opened, now)
	assert.Equal(t, [2]int64{0, 1}, counts(a))
	require.NoError(t, a.flush())
	require.NoError(t, storage.db.Kill())

	// And the one after doesn't count it again; a new round counts.
	a, storage = open()
	a.countJobs(opened, now)
	assert.Equal(t, [2]int64{0, 1}, counts(a))
	a.countJobs(map[string]jobRound{"o/r#1": {round: 2, state: dispatch.JobWorking}}, now)
	assert.Equal(t, [2]int64{1, 1}, counts(a))
	require.NoError(t, errors.Join(a.close(), storage.Close()))
}
