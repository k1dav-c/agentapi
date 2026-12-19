package activity

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/hubdb"
)

// The dispatch's counts, for the year in review: by UTC day, the rounds of
// the dispatch's jobs that started (dispatch/issues), opened a pull
// request (dispatch/pull_requests) and ended done with one
// (dispatch/merged). They live in dispatch_counts, and where the counter
// stands on each job in dispatch_jobs, written in one transaction, so a
// count and where it counted to go together.

const (
	// The dispatch's keys.
	byIssues       = "dispatch/issues"
	byPullRequests = "dispatch/pull_requests"
	byMerged       = "dispatch/merged"
	// countsKeep is how long the counts are kept: a year and a day.
	countsKeep = 366 * 24 * time.Hour
	// metaJobsTracked says the counter ran on this database.
	metaJobsTracked = "dispatch_jobs_tracked"
	// countsPersistInterval is how long the counter gathers its changes
	// before it writes them.
	countsPersistInterval = time.Second
)

// jobRound is what the dispatch's counter last saw of a job.
type jobRound struct {
	round int
	state dispatch.JobState
	pr    string
}

// keyDay is a count's row: key's UTC day.
type keyDay struct {
	key string
	day int64
}

// Counts are the dispatch's counts. Its lock guards all of its state.
type Counts struct {
	mu     sync.Mutex
	counts map[keyDay]int64
	// jobs is what the counter last counted of each job, and jobsTracked
	// whether it began: a job the board has that it doesn't know started
	// since (countJobs).
	jobs        map[string]jobRound
	jobsTracked bool
	// dirtyCounts, dirtyJobs and dirtyMeta are what the database is behind
	// on; marker has them written, nil keeps none.
	dirtyCounts map[keyDay]struct{}
	dirtyJobs   map[string]struct{}
	dirtyMeta   bool
	marker      *hubdb.Marker
	// notify is told of a change (Activity.Notify).
	notify func()
}

func emptyCounts() *Counts {
	return &Counts{counts: map[keyDay]int64{}, jobs: map[string]jobRound{}, dirtyCounts: map[keyDay]struct{}{}, dirtyJobs: map[string]struct{}{}}
}

// newCounts returns the counts kept in db (nil keeps none).
func newCounts(db *hubdb.DB) (*Counts, error) {
	c := emptyCounts()
	if db == nil {
		return c, nil
	}
	q := db.SQL()
	tracked, err := hubdb.GetMeta(q, metaJobsTracked)
	if err != nil {
		return nil, err
	}
	c.jobsTracked = tracked == "true"
	if err := hubdb.Each(q, "SELECT key, day, count FROM dispatch_counts", func(scan func(...any) error) error {
		var k keyDay
		var n int64
		err := scan(&k.key, &k.day, &n)
		c.counts[k] = n
		return err
	}); err != nil {
		return nil, fmt.Errorf("the hub's database %s: read the dispatch's counts: %w", db.Path(), err)
	}
	if err := hubdb.Each(q, "SELECT job, round, state, pr FROM dispatch_jobs", func(scan func(...any) error) error {
		var key, state string
		var job jobRound
		err := scan(&key, &job.round, &state, &job.pr)
		job.state = dispatch.JobState(state)
		c.jobs[key] = job
		return err
	}); err != nil {
		return nil, fmt.Errorf("the hub's database %s: read the dispatch's counts: %w", db.Path(), err)
	}
	c.marker = db.Register("the dispatch's counts", c, countsPersistInterval)
	return c, nil
}

// changedLocked has the database write what it is behind on soon, and
// tells of the change. Caller holds c.mu.
func (c *Counts) changedLocked() {
	if c.marker != nil {
		c.marker.Mark()
	}
	if c.notify != nil {
		c.notify()
	}
}

// Persist writes the counts and jobs that changed, in tx (a hubdb.Part).
func (c *Counts) Persist(tx *sql.Tx) (func(bool), error) {
	type statement struct {
		query string
		args  []any
	}
	var out []statement
	add := func(query string, args ...any) { out = append(out, statement{query, args}) }
	c.mu.Lock()
	counts, jobs, meta := c.dirtyCounts, c.dirtyJobs, c.dirtyMeta
	c.dirtyCounts, c.dirtyJobs, c.dirtyMeta = map[keyDay]struct{}{}, map[string]struct{}{}, false
	for k := range counts {
		if n, ok := c.counts[k]; ok {
			add("INSERT INTO dispatch_counts (key, day, count) VALUES (?, ?, ?) ON CONFLICT (key, day) DO UPDATE SET count = excluded.count", k.key, k.day, n)
		} else {
			add("DELETE FROM dispatch_counts WHERE key = ? AND day = ?", k.key, k.day)
		}
	}
	for key := range jobs {
		if job, ok := c.jobs[key]; ok {
			add("INSERT INTO dispatch_jobs (job, round, state, pr) VALUES (?, ?, ?, ?) ON CONFLICT (job) DO UPDATE SET round = excluded.round, state = excluded.state, pr = excluded.pr",
				key, job.round, string(job.state), job.pr)
		} else {
			add("DELETE FROM dispatch_jobs WHERE job = ?", key)
		}
	}
	if meta {
		add("INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value", metaJobsTracked, strconv.FormatBool(c.jobsTracked))
	}
	c.mu.Unlock()
	done := func(committed bool) {
		if committed {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		for k := range counts {
			c.dirtyCounts[k] = struct{}{}
		}
		for k := range jobs {
			c.dirtyJobs[k] = struct{}{}
		}
		c.dirtyMeta = c.dirtyMeta || meta
	}
	for _, st := range out {
		if _, err := tx.Exec(st.query, st.args...); err != nil {
			return done, err
		}
	}
	return done, nil
}

// Close writes what the database is behind on.
func (c *Counts) Close() error {
	return c.marker.Flush()
}

// addLocked counts one under key at now, and forgets the days older than
// countsKeep. Caller holds c.mu.
func (c *Counts) addLocked(key string, now time.Time) {
	keep := now.Add(-countsKeep).Unix()
	for k := range c.counts {
		if k.day+86400 <= keep {
			delete(c.counts, k)
			c.dirtyCounts[k] = struct{}{}
		}
	}
	at := now.Unix()
	k := keyDay{key: key, day: at - ((at%86400)+86400)%86400}
	c.counts[k]++
	c.dirtyCounts[k] = struct{}{}
	c.changedLocked()
}

// countJobLocked counts, at now, what a job did from before (zero for a
// job new to the board) to now: a round that started, its pull request
// opened, the round done with a pull request. Each round's counts once: a
// new round starts with no pull request. Caller holds c.mu.
func (c *Counts) countJobLocked(before, after jobRound, now time.Time) {
	newRound := after.round != before.round
	if newRound {
		c.addLocked(byIssues, now)
	}
	if after.pr != "" && (before.pr == "" || newRound) {
		c.addLocked(byPullRequests, now)
	}
	if after.state == dispatch.JobDone && after.pr != "" && (before.state != dispatch.JobDone || newRound) {
		c.addLocked(byMerged, now)
	}
}

// countJobs counts, at now, what the jobs (the board's, by key) did since
// the counter last counted them, and keeps where each stands: the counts
// and where they count to are written in one transaction, so a hub that
// stops at any moment counts each round once, from where the database has
// it. A job the board has that the counter doesn't know started since,
// unless the counter never ran on this database: then the jobs only tell
// it where they stand.
func (c *Counts) countJobs(jobs map[string]jobRound, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tracked := c.jobsTracked
	if !tracked {
		c.jobsTracked = true
		c.dirtyMeta = true
	}
	for key, after := range jobs {
		before, known := c.jobs[key]
		if before == after && known {
			continue
		}
		if tracked {
			c.countJobLocked(before, after, now)
		}
		c.jobs[key] = after
		c.dirtyJobs[key] = struct{}{}
	}
	for key := range c.jobs {
		if _, ok := jobs[key]; !ok {
			delete(c.jobs, key)
			c.dirtyJobs[key] = struct{}{}
		}
	}
	c.changedLocked()
}

// jobRounds is where the board's jobs stand, for the counter.
func jobRounds(board dispatch.Board) map[string]jobRound {
	jobs := make(map[string]jobRound, len(board.Jobs))
	for _, job := range board.Jobs {
		jobs[job.Key] = jobRound{round: job.Round, state: job.State, pr: job.PRURL}
	}
	return jobs
}

// CountIssues follows the dispatch's jobs until ctx ends and counts what
// they do (countJobs), from where the database last counted them: what
// they did while the hub didn't run, or after the count it last wrote,
// counts too, once.
func (c *Counts) CountIssues(ctx context.Context, d *dispatch.Service, clock quartz.Clock) {
	changed, cancel := d.Subscribe()
	defer cancel()
	for {
		c.countJobs(jobRounds(d.Board()), clock.Now())
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
	}
}

// sums are the counts of each key over the days from to to (YYYY-MM-DD in
// loc): a UTC day counts in the day of loc its noon falls in.
func (c *Counts) sums(loc *time.Location, from, to string) map[string]int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	sums := map[string]int64{}
	for k, n := range c.counts {
		if date := time.Unix(k.day+12*3600, 0).In(loc).Format(time.DateOnly); date >= from && date <= to {
			sums[k.key] += n
		}
	}
	return sums
}
