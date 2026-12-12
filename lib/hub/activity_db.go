package hub

import (
	"database/sql"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/hubdb"
)

// The activity in the database: a row for each hour (activity_hours), each
// scope's hour that may still change (activity_recent), each instance's
// counted end (activity_counted), each key's UTC day of the breakdown
// (activity_by), whose each scope is (activity_scopes) and where the
// dispatch's counter stands on each job (activity_jobs); when it started
// in meta. The activity writes the rows that changed, all of them in one
// transaction, so a count and where it counted to go together.

// The activity's meta keys.
const (
	metaActivityStarted = "activity_started"
	metaActivityBySince = "activity_by_since"
	metaActivityJobs    = "activity_jobs_tracked"
)

// byDay is a row of the breakdown: key's UTC day.
type byDay struct {
	key string
	day int64
}

// activityDirty is what of the activity the database is behind on: the
// rows to write again, or delete when the activity no longer has them.
type activityDirty struct {
	hours   map[int64]struct{}
	recent  map[string]struct{}
	counted map[string]struct{}
	by      map[byDay]struct{}
	scopes  map[string]struct{}
	jobs    map[string]struct{}
	meta    bool
}

func newActivityDirty() activityDirty {
	return activityDirty{
		hours: map[int64]struct{}{}, recent: map[string]struct{}{}, counted: map[string]struct{}{},
		by: map[byDay]struct{}{}, scopes: map[string]struct{}{}, jobs: map[string]struct{}{},
	}
}

// merge adds what o is behind on.
func (d *activityDirty) merge(o activityDirty) {
	for k := range o.hours {
		d.hours[k] = struct{}{}
	}
	for k := range o.recent {
		d.recent[k] = struct{}{}
	}
	for k := range o.counted {
		d.counted[k] = struct{}{}
	}
	for k := range o.by {
		d.by[k] = struct{}{}
	}
	for k := range o.scopes {
		d.scopes[k] = struct{}{}
	}
	for k := range o.jobs {
		d.jobs[k] = struct{}{}
	}
	d.meta = d.meta || o.meta
}

// statement is a write, made under a.mu and run after.
type statement struct {
	query string
	args  []any
}

// spendArgs are the columns of a spend: usd, input, output, cache_write,
// cache_read.
func spendArgs(s activitySpend) []any {
	return []any{s.usd, s.tokens.Input, s.tokens.Output, s.tokens.CacheWrite, s.tokens.CacheRead}
}

// Persist writes the rows of the activity that changed, in tx (a
// hubdb.Part).
func (a *activity) Persist(tx *sql.Tx) (func(bool), error) {
	a.mu.Lock()
	dirty := a.dirty
	a.dirty = newActivityDirty()
	statements := a.statementsLocked(dirty)
	a.mu.Unlock()
	done := func(committed bool) {
		if !committed {
			a.mu.Lock()
			a.dirty.merge(dirty)
			a.mu.Unlock()
		}
	}
	for _, st := range statements {
		if _, err := tx.Exec(st.query, st.args...); err != nil {
			return done, err
		}
	}
	return done, nil
}

// statementsLocked are the writes of what dirty names, as the activity has
// it. Caller holds a.mu.
func (a *activity) statementsLocked(dirty activityDirty) []statement {
	var out []statement
	add := func(query string, args ...any) { out = append(out, statement{query, args}) }
	for at := range dirty.hours {
		if hour, ok := a.hours[at]; ok {
			add(`INSERT INTO activity_hours (at, work, usd, input, output, cache_write, cache_read) VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (at) DO UPDATE SET work = excluded.work, usd = excluded.usd, input = excluded.input, output = excluded.output,
cache_write = excluded.cache_write, cache_read = excluded.cache_read`, append([]any{at, hour.work}, spendArgs(hour.activitySpend)...)...)
		} else {
			add("DELETE FROM activity_hours WHERE at = ?", at)
		}
	}
	for scope := range dirty.recent {
		add("DELETE FROM activity_recent WHERE scope = ?", scope)
		for at, spend := range a.recent[scope] {
			add("INSERT INTO activity_recent (scope, at, usd, input, output, cache_write, cache_read) VALUES (?, ?, ?, ?, ?, ?, ?)",
				append([]any{scope, at}, spendArgs(spend)...)...)
		}
	}
	for id := range dirty.counted {
		if end, ok := a.counted[id]; ok {
			add("INSERT INTO activity_counted (instance_id, end) VALUES (?, ?) ON CONFLICT (instance_id) DO UPDATE SET end = excluded.end", id, end.Unix())
		} else {
			add("DELETE FROM activity_counted WHERE instance_id = ?", id)
		}
	}
	for key := range dirty.by {
		if row, ok := a.by[key.key][key.day]; ok {
			add(`INSERT INTO activity_by (key, day, work, usd, count) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (key, day) DO UPDATE SET work = excluded.work, usd = excluded.usd, count = excluded.count`, key.key, key.day, row.work, row.usd, row.count)
		} else {
			add("DELETE FROM activity_by WHERE key = ? AND day = ?", key.key, key.day)
		}
	}
	for scope := range dirty.scopes {
		if who, ok := a.scopes[scope]; ok {
			add("INSERT INTO activity_scopes (scope, agent, project) VALUES (?, ?, ?) ON CONFLICT (scope) DO UPDATE SET agent = excluded.agent, project = excluded.project",
				scope, who.agent, who.project)
		} else {
			add("DELETE FROM activity_scopes WHERE scope = ?", scope)
		}
	}
	for key := range dirty.jobs {
		if job, ok := a.jobs[key]; ok {
			add("INSERT INTO activity_jobs (job, round, state, pr) VALUES (?, ?, ?, ?) ON CONFLICT (job) DO UPDATE SET round = excluded.round, state = excluded.state, pr = excluded.pr",
				key, job.round, string(job.state), job.pr)
		} else {
			add("DELETE FROM activity_jobs WHERE job = ?", key)
		}
	}
	if dirty.meta {
		meta := func(key, value string) {
			add("INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value", key, value)
		}
		meta(metaActivityStarted, a.started.UTC().Format(time.RFC3339))
		if !a.bySince.IsZero() {
			meta(metaActivityBySince, a.bySince.UTC().Format(time.RFC3339))
		}
		meta(metaActivityJobs, strconv.FormatBool(a.jobsTracked))
	}
	return out
}

// markAllLocked has the database write the whole activity. Caller holds
// a.mu.
func (a *activity) markAllLocked() {
	for at := range a.hours {
		a.dirty.hours[at] = struct{}{}
	}
	for scope := range a.recent {
		a.dirty.recent[scope] = struct{}{}
	}
	for id := range a.counted {
		a.dirty.counted[id] = struct{}{}
	}
	for key, rows := range a.by {
		for day := range rows {
			a.dirty.by[byDay{key, day}] = struct{}{}
		}
	}
	for scope := range a.scopes {
		a.dirty.scopes[scope] = struct{}{}
	}
	for key := range a.jobs {
		a.dirty.jobs[key] = struct{}{}
	}
	a.dirty.meta = true
}

// newActivity returns the activity kept in db (nil keeps none), at now.
func newActivity(db *hubdb.DB, now time.Time) (*activity, error) {
	a := emptyActivity(now)
	if db == nil {
		return a, nil
	}
	if err := a.read(db.SQL()); err != nil {
		return nil, fmt.Errorf("the hub's database %s: read the activity: %w", db.Path(), err)
	}
	a.dirty = newActivityDirty()
	started, err := hubdb.GetMeta(db.SQL(), metaActivityStarted)
	if err != nil {
		return nil, err
	}
	if started == "" {
		a.dirty.meta = true
	}
	a.foldLocked(now)
	a.marker = db.Register("the hub's activity", a, activityPersistInterval)
	a.changedLocked()
	return a, nil
}

// read takes what the database keeps.
func (a *activity) read(db *sql.DB) error {
	meta := func(key string) (time.Time, error) {
		value, err := hubdb.GetMeta(db, key)
		if err != nil || value == "" {
			return time.Time{}, err
		}
		return time.Parse(time.RFC3339, value)
	}
	started, err := meta(metaActivityStarted)
	if err != nil {
		return err
	}
	if !started.IsZero() {
		a.started = started
	}
	if a.bySince, err = meta(metaActivityBySince); err != nil {
		return err
	}
	tracked, err := hubdb.GetMeta(db, metaActivityJobs)
	if err != nil {
		return err
	}
	a.jobsTracked = tracked == "true"
	scanSpend := func(scan func(dest ...any) error, head ...any) (activitySpend, error) {
		var s activitySpend
		err := scan(append(head, &s.usd, &s.tokens.Input, &s.tokens.Output, &s.tokens.CacheWrite, &s.tokens.CacheRead)...)
		s.tokens.Total = s.tokens.Input + s.tokens.Output + s.tokens.CacheWrite + s.tokens.CacheRead
		return s, err
	}
	if err := each(db, "SELECT at, work, usd, input, output, cache_write, cache_read FROM activity_hours", func(scan func(...any) error) error {
		var at, work int64
		spend, err := scanSpend(scan, &at, &work)
		a.hours[at] = &activityHour{work: work, activitySpend: spend}
		return err
	}); err != nil {
		return err
	}
	if err := each(db, "SELECT scope, at, usd, input, output, cache_write, cache_read FROM activity_recent", func(scan func(...any) error) error {
		var scope string
		var at int64
		spend, err := scanSpend(scan, &scope, &at)
		if a.recent[scope] == nil {
			a.recent[scope] = map[int64]activitySpend{}
		}
		a.recent[scope][at] = spend
		return err
	}); err != nil {
		return err
	}
	if err := each(db, "SELECT instance_id, end FROM activity_counted", func(scan func(...any) error) error {
		var id string
		var end int64
		err := scan(&id, &end)
		a.counted[id] = time.Unix(end, 0)
		return err
	}); err != nil {
		return err
	}
	if err := each(db, "SELECT key, day, work, usd, count FROM activity_by", func(scan func(...any) error) error {
		var key string
		var day int64
		var row activityRow
		err := scan(&key, &day, &row.work, &row.usd, &row.count)
		if a.by[key] == nil {
			a.by[key] = map[int64]*activityRow{}
		}
		a.by[key][day] = &row
		return err
	}); err != nil {
		return err
	}
	if err := each(db, "SELECT scope, agent, project FROM activity_scopes", func(scan func(...any) error) error {
		var scope string
		var who activityWho
		err := scan(&scope, &who.agent, &who.project)
		a.scopes[scope] = who
		return err
	}); err != nil {
		return err
	}
	return each(db, "SELECT job, round, state, pr FROM activity_jobs", func(scan func(...any) error) error {
		var key, state string
		var job jobRound
		err := scan(&key, &job.round, &state, &job.pr)
		job.state = dispatch.JobState(state)
		a.jobs[key] = job
		return err
	})
}

// each calls row with the scan of each row query returns.
func each(db *sql.DB, query string, row func(scan func(...any) error) error) error {
	rows, err := db.Query(query)
	if err != nil {
		return err
	}
	for rows.Next() {
		if err := row(rows.Scan); err != nil {
			_ = rows.Close()
			return err
		}
	}
	return closeRows(rows)
}

// importActivity imports activity.json of a hub before the database
// (activityPolicy): one that doesn't parse is moved aside and the hub
// starts a new activity.
func importActivity(tx *sql.Tx, path string, logger *slog.Logger, now time.Time) (bool, error) {
	a, ok := readActivityFile(path, logger, now)
	if !ok {
		return false, nil
	}
	a.mu.Lock()
	a.markAllLocked()
	a.mu.Unlock()
	_, err := a.Persist(tx)
	return err == nil, err
}
