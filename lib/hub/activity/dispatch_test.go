package activity

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/hubdb"
)

// A job's round counts once when it starts, once when its pull request
// opens and once when it ends done with one.
func TestCountJob(t *testing.T) {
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
			c := emptyCounts()
			c.countJob(tc.before, tc.after, now)
			got := [3]int64{c.count(byIssues, now), c.count(byPullRequests, now), c.count(byMerged, now)}
			assert.Equal(t, tc.want, got)
		})
	}
}

// The counts keep a year and a day, and count in the day of the time zone
// their UTC day's noon falls in.
func TestCountsDays(t *testing.T) {
	now := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	c := emptyCounts()
	c.mu.Lock()
	c.addLocked(byIssues, now)
	c.mu.Unlock()
	assert.Equal(t, map[string]int64{byIssues: 1}, c.sums(time.UTC, "2026-11-03", "2026-11-03"))
	// Kiritimati is UTC+14: a UTC day's noon is 02:00 the next day there.
	kiritimati, err := time.LoadLocation("Pacific/Kiritimati")
	require.NoError(t, err)
	assert.Empty(t, c.sums(kiritimati, "2026-11-03", "2026-11-03"))
	assert.Equal(t, map[string]int64{byIssues: 1}, c.sums(kiritimati, "2026-11-04", "2026-11-04"))

	later := now.Add(countsKeep + 24*time.Hour)
	c.mu.Lock()
	c.addLocked(byMerged, later)
	c.mu.Unlock()
	assert.Len(t, c.counts, 1, "the year-old days went")
}

// A dispatch count and where the counter stands commit together: a hub
// killed before it wrote them counts the round again from the board, once;
// one killed after counts it never again; the first count on a database
// only notes where the jobs stand.
func TestCountJobsCrash(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	open := func() (*Counts, *hubdb.DB) {
		db, err := openDB(dir)
		require.NoError(t, err)
		c, err := newCounts(db)
		require.NoError(t, err)
		return c, db
	}
	started := map[string]jobRound{"o/r#1": {round: 1, state: dispatch.JobWorking}}
	opened := map[string]jobRound{"o/r#1": {round: 1, state: dispatch.JobWorking, pr: "https://github.com/o/r/pull/2"}}
	counts := func(c *Counts) [2]int64 {
		return [2]int64{c.count(byIssues, now), c.count(byPullRequests, now)}
	}

	// The first count notes where the jobs stand.
	c, db := open()
	c.countJobs(started, now)
	assert.Equal(t, [2]int64{}, counts(c))
	require.NoError(t, c.Close())
	require.NoError(t, db.Kill())

	// The pull request counts, but the hub is killed before it is written.
	c, db = open()
	c.countJobs(opened, now)
	assert.Equal(t, [2]int64{0, 1}, counts(c))
	require.NoError(t, db.Kill())

	// So the next start counts it from the board, and writes it.
	c, db = open()
	assert.Equal(t, [2]int64{}, counts(c))
	c.countJobs(opened, now)
	assert.Equal(t, [2]int64{0, 1}, counts(c))
	require.NoError(t, c.Close())
	require.NoError(t, db.Kill())

	// And the one after doesn't count it again; a new round counts.
	c, db = open()
	c.countJobs(opened, now)
	assert.Equal(t, [2]int64{0, 1}, counts(c))
	c.countJobs(map[string]jobRound{"o/r#1": {round: 2, state: dispatch.JobWorking}}, now)
	assert.Equal(t, [2]int64{1, 1}, counts(c))
	require.NoError(t, errors.Join(c.Close(), db.Close()))
}
