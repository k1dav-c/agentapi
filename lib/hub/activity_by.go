package hub

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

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

// activityWho is the instance work or spend is of, as the breakdown's
// keys: its ID, agent/<type> and project/<name>. A part left empty isn't
// recorded.
type activityWho struct {
	id      string
	agent   string
	project string
}

// whoOf is who i is to the activity.
func whoOf(i *Instance) activityWho {
	agent := "other"
	if slices.ContainsFunc(instanceapi.Agents(), func(a instanceapi.Agent) bool { return a.Type == i.AgentType }) {
		agent = string(i.AgentType)
	}
	return activityWho{id: i.ID, agent: "agent/" + agent, project: "project/" + cmp.Or(i.Name, i.ID)}
}

// activityScopeWho is a scope's activityWho in activity.json.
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
func (a *activity) rowLocked(key string, at int64, now time.Time) *activityRow {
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
	}
	day := dayOfUTC(at)
	row, ok := rows[day]
	if !ok {
		row = &activityRow{}
		rows[day] = row
	}
	return row
}

// addByLocked adds work seconds and usd at at to who's agent and project.
// Caller holds a.mu.
func (a *activity) addByLocked(who activityWho, at, work int64, usd float64, now time.Time) {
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

// addCount counts one under key at now.
func (a *activity) addCount(key string, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.foldLocked(now)
	if row := a.rowLocked(key, now.Unix(), now); row != nil {
		row.count++
		a.changedLocked()
	}
}

// pruneByLocked forgets the breakdown's days older than keep, and whose
// the scopes no longer in recent are, and reports whether it forgot any
// day. Caller holds a.mu.
func (a *activity) pruneByLocked(keep time.Time) bool {
	changed := false
	for key, rows := range a.by {
		for day := range rows {
			if day+86400 <= keep.Unix() {
				delete(rows, day)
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
		}
	}
	return changed
}

// loadBy takes the breakdown file keeps.
func (a *activity) loadBy(file activityFile) {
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
		a.scopes[scope] = activityWho{agent: who.Agent, project: who.Project}
	}
}

// snapshotBy puts the breakdown in file. Caller holds a.mu.
func (a *activity) snapshotBy(file *activityFile) {
	file.BySince = a.bySince
	if len(a.by) > 0 {
		file.By = make(map[string][][4]float64, len(a.by))
	}
	for key, rows := range a.by {
		list := make([][4]float64, 0, len(rows))
		for _, day := range slices.Sorted(maps.Keys(rows)) {
			row := rows[day]
			list = append(list, [4]float64{float64(day), float64(row.work), row.usd, float64(row.count)})
		}
		file.By[key] = list
	}
	if len(a.scopes) > 0 {
		file.Scopes = make(map[string]activityScopeWho, len(a.scopes))
	}
	for scope, who := range a.scopes {
		file.Scopes[scope] = activityScopeWho{Agent: who.agent, Project: who.project}
	}
}

// breakdown is the sums of each key over the days from to to (YYYY-MM-DD
// in loc), and the day the breakdown started in loc ("" before it did).
// A row counts in the day of loc its UTC day's noon falls in: the rows
// are UTC days, which a time zone's days straddle.
func (a *activity) breakdown(loc *time.Location, from, to string) (map[string]activityRow, string) {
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

// countJob counts in the activity, at now, what a job did from before
// (zero for a job new to the board) to now: a round that started, its
// pull request opened, the round done with a pull request. Each round's
// counts once: a new round starts with no pull request.
func (a *activity) countJob(before, after jobRound, now time.Time) {
	newRound := after.round != before.round
	if newRound {
		a.addCount(byIssues, now)
	}
	if after.pr != "" && (before.pr == "" || newRound) {
		a.addCount(byPullRequests, now)
	}
	if after.state == dispatch.JobDone && after.pr != "" && (before.state != dispatch.JobDone || newRound) {
		a.addCount(byMerged, now)
	}
}

// countIssues follows the dispatch's jobs until ctx ends and counts what
// they do in the activity (countJob). The jobs the board has when it
// starts are where it counts from: a hub that starts again counts nothing
// twice, and the dispatch changes only within the hub.
func (h *Hub) countIssues(ctx context.Context, d *dispatch.Service) {
	changed, cancel := d.Subscribe()
	defer cancel()
	seen := map[string]jobRound{}
	for _, job := range d.Board().Jobs {
		seen[job.Key] = jobRound{round: job.Round, state: job.State, pr: job.PRURL}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
		jobs := d.Board().Jobs
		next := make(map[string]jobRound, len(jobs))
		now := h.store.clock.Now()
		for _, job := range jobs {
			after := jobRound{round: job.Round, state: job.State, pr: job.PRURL}
			next[job.Key] = after
			h.store.activity.countJob(seen[job.Key], after, now)
		}
		seen = next
	}
}
