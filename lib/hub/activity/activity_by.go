package activity

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/instanceapi"
)

// The activity's breakdown: beside the hours' totals, the hub keeps rows
// by UTC day under keys that say what they are of, for the year in review
// (GET /api/wrapped):
//
//   - agent/<agent type>: the work seconds and USD of the instances that
//     run it (claude, codex, pi, agy, custom; other for one the hub
//     doesn't know).
//   - project/<name>: those of the instances of that name (their ID when
//     they have none).
//   - dispatch/issues, dispatch/pull_requests, dispatch/merged: in count,
//     the rounds of the dispatch's jobs that started, opened a pull
//     request, and ended done with one.
//
// Work goes in as the totals' does; spend once its hours are final, to the
// agent and project of the instance that last set the scope's hours.

const (
	// maxActivityKeys bounds the breakdown's keys: past it, a new project
	// isn't kept until old ones are a year old. The agents' and the
	// dispatch's keys, a few, are always kept.
	maxActivityKeys = 500
	// The breakdown's dispatch keys.
	byIssues       = "dispatch/issues"
	byPullRequests = "dispatch/pull_requests"
	byMerged       = "dispatch/merged"
)

// activityRow is a key's figures of a day.
type activityRow struct {
	work  int64
	usd   float64
	count int64
}

// Who is the instance work or spend is of, as the breakdown's
// keys: its ID, agent/<type> and project/<name>. A part left empty isn't
// recorded.
type Who struct {
	id      string
	agent   string
	project string
}

// WhoOf is who the instance id, of the agent type agentType and named
// name, is to the activity.
func WhoOf(id, name string, agentType instanceapi.AgentType) Who {
	agent := "other"
	if slices.ContainsFunc(instanceapi.Agents(), func(a instanceapi.Agent) bool { return a.Type == agentType }) {
		agent = string(agentType)
	}
	return Who{id: id, agent: "agent/" + agent, project: "project/" + cmp.Or(name, id)}
}

// activityScopeWho is a scope's Who in activity.json.
type activityScopeWho struct {
	Agent   string `json:"agent,omitempty"`
	Project string `json:"project,omitempty"`
}

// alwaysKept reports whether key is kept past maxActivityKeys.
func alwaysKept(key string) bool {
	return strings.HasPrefix(key, "agent/") || strings.HasPrefix(key, "dispatch/")
}

// dayOfUTC is the start of the UTC day of at, both in Unix seconds.
func dayOfUTC(at int64) int64 {
	return at - ((at%86400)+86400)%86400
}

// rowLocked is key's row of the UTC day of at, made when missing; nil when
// the breakdown has no room for a new key. Caller holds a.mu.
func (a *Activity) rowLocked(key string, at int64, now time.Time) *activityRow {
	rows, ok := a.by[key]
	if !ok {
		if len(a.by) >= maxActivityKeys && !alwaysKept(key) {
			return nil
		}
		rows = map[int64]*activityRow{}
		a.by[key] = rows
	}
	if a.bySince.IsZero() {
		a.bySince = now.UTC().Truncate(time.Second)
		a.dirty.meta = true
	}
	day := dayOfUTC(at)
	row, ok := rows[day]
	if !ok {
		row = &activityRow{}
		rows[day] = row
	}
	a.dirty.by[byDay{key: key, day: day}] = struct{}{}
	return row
}

// addByLocked adds work seconds and usd at at to who's agent and project.
// Caller holds a.mu.
func (a *Activity) addByLocked(who Who, at, work int64, usd float64, now time.Time) {
	if work == 0 && usd == 0 {
		return
	}
	for _, key := range []string{who.agent, who.project} {
		if key == "" {
			continue
		}
		if row := a.rowLocked(key, at, now); row != nil {
			row.work += work
			row.usd += usd
		}
	}
}

// addCountLocked counts one under key at now. Caller holds a.mu.
func (a *Activity) addCountLocked(key string, now time.Time) {
	a.foldLocked(now)
	if row := a.rowLocked(key, now.Unix(), now); row != nil {
		row.count++
		a.changedLocked()
	}
}

// pruneByLocked forgets the breakdown's days older than keep, and whose
// the scopes no longer in recent are, and reports whether it forgot any
// day. Caller holds a.mu.
func (a *Activity) pruneByLocked(keep time.Time) bool {
	changed := false
	for key, rows := range a.by {
		for day := range rows {
			if day+86400 <= keep.Unix() {
				delete(rows, day)
				a.dirty.by[byDay{key: key, day: day}] = struct{}{}
				changed = true
			}
		}
		if len(rows) == 0 {
			delete(a.by, key)
		}
	}
	for scope := range a.scopes {
		if _, ok := a.recent[scope]; !ok {
			delete(a.scopes, scope)
			a.dirty.scopes[scope] = struct{}{}
		}
	}
	return changed
}

// loadBy takes the breakdown file keeps.
func (a *Activity) loadBy(file activityFile) {
	if !file.BySince.IsZero() {
		a.bySince = file.BySince
	}
	for key, rows := range file.By {
		kept := make(map[int64]*activityRow, len(rows))
		for _, row := range rows {
			kept[dayOfUTC(int64(row[0]))] = &activityRow{work: int64(row[1]), usd: row[2], count: int64(row[3])}
		}
		a.by[key] = kept
	}
	for scope, who := range file.Scopes {
		a.scopes[scope] = Who{agent: who.Agent, project: who.Project}
	}
}

// breakdown is the sums of each key over the days from to to (YYYY-MM-DD
// in loc), and the day the breakdown started in loc ("" before it did).
// A row counts in the day of loc its UTC day's noon falls in: the rows
// are UTC days, which a time zone's days straddle.
func (a *Activity) breakdown(loc *time.Location, from, to string) (map[string]activityRow, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	sums := map[string]activityRow{}
	for key, rows := range a.by {
		for day, row := range rows {
			date := time.Unix(day+12*3600, 0).In(loc).Format(time.DateOnly)
			if date < from || date > to {
				continue
			}
			sum := sums[key]
			sum.work += row.work
			sum.usd += row.usd
			sum.count += row.count
			sums[key] = sum
		}
	}
	since := ""
	if !a.bySince.IsZero() {
		since = a.bySince.In(loc).Format(time.DateOnly)
	}
	return sums, since
}

// jobRound is what the dispatch's counter last saw of a job.
type jobRound struct {
	round int
	state dispatch.JobState
	pr    string
}

// countJobLocked counts in the activity, at now, what a job did from
// before (zero for a job new to the board) to now: a round that started,
// its pull request opened, the round done with a pull request. Each
// round's counts once: a new round starts with no pull request. Caller
// holds a.mu.
func (a *Activity) countJobLocked(before, after jobRound, now time.Time) {
	newRound := after.round != before.round
	if newRound {
		a.addCountLocked(byIssues, now)
	}
	if after.pr != "" && (before.pr == "" || newRound) {
		a.addCountLocked(byPullRequests, now)
	}
	if after.state == dispatch.JobDone && after.pr != "" && (before.state != dispatch.JobDone || newRound) {
		a.addCountLocked(byMerged, now)
	}
}

// countJobs counts, at now, what the jobs (the board's, by key) did since
// the activity last counted them, and keeps where each stands: the counts
// and where they count to are written in one transaction, so a hub that
// stops at any moment counts each round once, from where the database has
// it. A job the board has that the activity doesn't know started since,
// unless the counter never ran on this database (the first start after a
// hub before it, which counted from the board as it started): then the
// jobs only tell it where they stand.
func (a *Activity) countJobs(jobs map[string]jobRound, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	tracked := a.jobsTracked
	if !tracked {
		a.jobsTracked = true
		a.dirty.meta = true
	}
	for key, after := range jobs {
		before, known := a.jobs[key]
		if before == after && known {
			continue
		}
		if tracked {
			a.countJobLocked(before, after, now)
		}
		a.jobs[key] = after
		a.dirty.jobs[key] = struct{}{}
	}
	for key := range a.jobs {
		if _, ok := jobs[key]; !ok {
			delete(a.jobs, key)
			a.dirty.jobs[key] = struct{}{}
		}
	}
	a.changedLocked()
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
// they do in the activity (countJobs), from where the database last
// counted them: what they did while the hub didn't run, or after the
// count it last wrote, counts too, once.
func (a *Activity) CountIssues(ctx context.Context, d *dispatch.Service, clock quartz.Clock) {
	changed, cancel := d.Subscribe()
	defer cancel()
	for {
		a.countJobs(jobRounds(d.Board()), clock.Now())
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
	}
}
