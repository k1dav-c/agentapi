package usage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"time"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// The usage history in the database (migration 2 of lib/hubdb): the scopes
// and instances it records (usage_scopes, usage_instances), their hours
// (usage_hours, usage_work_hours) and days (usage_days, usage_work_days).
// The hours and the instances' work are written as they change; the fold
// runs in the same transaction as the writes, once an hour.

// read takes the scopes and instances the database keeps.
func (u *Usage) read(db *hubdb.DB) error {
	q := db.SQL()
	if err := hubdb.Each(q, "SELECT scope, source, instance_id, machine, agent, name, grp, recorded_from, backfilled, updated, heard, gaps FROM usage_scopes", func(scan func(...any) error) error {
		var scope, gaps string
		var sc scopeInfo
		if err := scan(&scope, &sc.source, &sc.instanceID, &sc.machine, &sc.agent, &sc.name, &sc.group, &sc.recordedFrom, &sc.backfilled, &sc.updated, &sc.heard, &gaps); err != nil {
			return err
		}
		if gaps != "" {
			// Windows that don't parse are only not filled.
			_ = json.Unmarshal([]byte(gaps), &sc.gaps)
		}
		u.scopes[scope] = &sc
		return nil
	}); err != nil {
		return fmt.Errorf("the hub's database %s: read the usage history: %w", db.Path(), err)
	}
	if err := hubdb.Each(q, "SELECT instance_id, machine, agent, name, grp, counted, updated FROM usage_instances", func(scan func(...any) error) error {
		var id string
		var i instanceInfo
		err := scan(&id, &i.machine, &i.agent, &i.name, &i.group, &i.counted, &i.updated)
		u.instances[id] = &i
		return err
	}); err != nil {
		return fmt.Errorf("the hub's database %s: read the usage history: %w", db.Path(), err)
	}
	if err := hubdb.Each(q, "SELECT machine, reported FROM usage_machines", func(scan func(...any) error) error {
		var name string
		m := &machineInfo{scopes: map[string]machineScope{}}
		err := scan(&name, &m.reported)
		u.machines[name] = m
		return err
	}); err != nil {
		return fmt.Errorf("the hub's database %s: read the usage history: %w", db.Path(), err)
	}
	// The launchers' latest figures, which count for machineFresh after
	// their report (Machines leaves out the older).
	if err := hubdb.Each(q, `SELECT machine, scope, agent, name, reported,
day_usd, day_input, day_output, day_cache_write, day_cache_read,
week_usd, week_input, week_output, week_cache_write, week_cache_read FROM usage_machine_scopes`, func(scan func(...any) error) error {
		var machine, scope string
		var s machineScope
		err := scan(&machine, &scope, &s.agent, &s.name, &s.reported,
			&s.day.usd, &s.day.input, &s.day.output, &s.day.cacheWrite, &s.day.cacheRead,
			&s.week.usd, &s.week.input, &s.week.output, &s.week.cacheWrite, &s.week.cacheRead)
		if m, ok := u.machines[machine]; ok && err == nil {
			m.scopes[scope] = s
		}
		return err
	}); err != nil {
		return fmt.Errorf("the hub's database %s: read the usage history: %w", db.Path(), err)
	}
	return nil
}

// readStarted takes when the hub began keeping its activity, and keeps now
// as that on a database without it.
func (u *Usage) readStarted(db *hubdb.DB, now time.Time) error {
	read := func(key string) (time.Time, error) {
		value, err := hubdb.GetMeta(db.SQL(), key)
		if err != nil || value == "" {
			return time.Time{}, err
		}
		return time.Parse(time.RFC3339, value)
	}
	started, err := read(metaStarted)
	if err != nil {
		return fmt.Errorf("the hub's database %s: read the usage history: %w", db.Path(), err)
	}
	if u.bySince, err = read(metaBySince); err != nil {
		return fmt.Errorf("the hub's database %s: read the usage history: %w", db.Path(), err)
	}
	if !started.IsZero() {
		u.started = started
		return nil
	}
	return db.Update(func(tx *sql.Tx) error { return hubdb.PutMeta(tx, metaStarted, u.started.Format(time.RFC3339)) })
}

// pending is what a write takes from the usage: what it writes, given
// back if it doesn't commit.
type pending struct {
	hours          map[scopeHour]hourRows
	work           map[instanceHour]int64
	backfills      map[string][]instanceapi.SpendHistoryDay
	gapFills       map[string][]gapFill
	scopes         map[string]scopeInfo
	instances      map[string]instanceInfo
	fold           bool
	foldNow        time.Time
	now            time.Time
	dirtyScopes    map[string]struct{}
	dirtyInstances map[string]struct{}
	machines       map[string]int64
	// machineScopes are the dirty machines' scopes, whose rows replace
	// theirs.
	machineScopes map[string]map[string]machineScope
	dirtyMachines map[string]struct{}
}

// take is what to write now; it leaves the usage with nothing to write.
// Caller holds u.mu.
func (u *Usage) takeLocked() pending {
	p := pending{
		hours: u.hours, work: u.work, backfills: u.backfills, gapFills: u.gapFills, fold: u.fold, foldNow: u.foldNow, now: u.now,
		dirtyScopes: u.dirtyScopes, dirtyInstances: u.dirtyInstances,
		scopes: map[string]scopeInfo{}, instances: map[string]instanceInfo{},
		machines: map[string]int64{}, machineScopes: map[string]map[string]machineScope{}, dirtyMachines: u.dirtyMachines,
	}
	for name := range u.dirtyMachines {
		if m, ok := u.machines[name]; ok {
			p.machines[name] = m.reported
			p.machineScopes[name] = maps.Clone(m.scopes)
		}
	}
	for scope := range u.dirtyScopes {
		if sc, ok := u.scopes[scope]; ok {
			p.scopes[scope] = *sc
		}
	}
	for id := range u.dirtyInstances {
		if i, ok := u.instances[id]; ok {
			p.instances[id] = *i
		}
	}
	u.hours, u.work, u.backfills = map[scopeHour]hourRows{}, map[instanceHour]int64{}, map[string][]instanceapi.SpendHistoryDay{}
	u.gapFills = map[string][]gapFill{}
	u.dirtyScopes, u.dirtyInstances, u.dirtyMachines = map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}
	u.fold = false
	return p
}

// giveBackLocked keeps what p didn't write for the next write: what
// changed since stays as it is now. Caller holds u.mu.
func (u *Usage) giveBackLocked(p pending) {
	for k, v := range p.hours {
		if _, ok := u.hours[k]; !ok {
			u.hours[k] = v
		}
	}
	for k, v := range p.work {
		u.work[k] += v
	}
	for k, v := range p.backfills {
		if _, ok := u.backfills[k]; !ok {
			u.backfills[k] = v
		}
	}
	for k, v := range p.gapFills {
		u.gapFills[k] = append(v, u.gapFills[k]...)
	}
	maps.Copy(u.dirtyScopes, p.dirtyScopes)
	maps.Copy(u.dirtyInstances, p.dirtyInstances)
	maps.Copy(u.dirtyMachines, p.dirtyMachines)
	if p.fold {
		u.fold, u.foldNow = true, p.foldNow
	}
}

// Persist writes what changed, in tx (a hubdb.Part).
func (u *Usage) Persist(tx *sql.Tx) (func(bool), error) {
	u.mu.Lock()
	p := u.takeLocked()
	u.mu.Unlock()
	done := func(committed bool) {
		if !committed {
			u.mu.Lock()
			u.giveBackLocked(p)
			u.mu.Unlock()
		}
	}
	return done, p.write(tx)
}

// spendColumns are the columns of figures.
func spendArgs(f figures) []any {
	return []any{f.usd, f.input, f.output, f.cacheWrite, f.cacheRead}
}

// write writes p in tx.
func (p pending) write(tx *sql.Tx) error {
	exec := func(query string, args ...any) error {
		_, err := tx.Exec(query, args...)
		return err
	}
	for scope := range p.dirtyScopes {
		sc, ok := p.scopes[scope]
		if !ok {
			if err := exec("DELETE FROM usage_scopes WHERE scope = ?", scope); err != nil {
				return err
			}
			continue
		}
		gaps := ""
		if len(sc.gaps) > 0 {
			data, _ := json.Marshal(sc.gaps)
			gaps = string(data)
		}
		if err := exec(`INSERT INTO usage_scopes (scope, source, instance_id, machine, agent, name, grp, recorded_from, backfilled, updated, heard, gaps) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (scope) DO UPDATE SET source = excluded.source, instance_id = excluded.instance_id, machine = excluded.machine, agent = excluded.agent,
name = excluded.name, grp = excluded.grp, recorded_from = excluded.recorded_from, backfilled = excluded.backfilled, updated = excluded.updated,
heard = excluded.heard, gaps = excluded.gaps`,
			scope, sc.source, sc.instanceID, sc.machine, sc.agent, sc.name, sc.group, sc.recordedFrom, sc.backfilled, sc.updated, sc.heard, gaps); err != nil {
			return err
		}
	}
	for id := range p.dirtyInstances {
		i, ok := p.instances[id]
		if !ok {
			continue
		}
		if err := exec(`INSERT INTO usage_instances (instance_id, machine, agent, name, grp, counted, updated) VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (instance_id) DO UPDATE SET machine = excluded.machine, agent = excluded.agent, name = excluded.name, grp = excluded.grp,
counted = excluded.counted, updated = excluded.updated`, id, i.machine, i.agent, i.name, i.group, i.counted, i.updated); err != nil {
			return err
		}
	}
	for name := range p.dirtyMachines {
		reported, ok := p.machines[name]
		if !ok {
			continue
		}
		if err := exec(`INSERT INTO usage_machines (machine, reported) VALUES (?, ?)
ON CONFLICT (machine) DO UPDATE SET reported = excluded.reported`, name, reported); err != nil {
			return err
		}
		if err := exec("DELETE FROM usage_machine_scopes WHERE machine = ?", name); err != nil {
			return err
		}
		for scope, s := range p.machineScopes[name] {
			if err := exec(`INSERT INTO usage_machine_scopes (machine, scope, agent, name, reported,
day_usd, day_input, day_output, day_cache_write, day_cache_read,
week_usd, week_input, week_output, week_cache_write, week_cache_read) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				append(append([]any{name, scope, s.agent, s.name, s.reported}, spendArgs(s.day)...), spendArgs(s.week)...)...); err != nil {
				return err
			}
		}
	}
	if len(p.dirtyMachines) > 0 && !p.now.IsZero() {
		// Figures no longer counted: a machine whose launcher stopped.
		if err := exec("DELETE FROM usage_machine_scopes WHERE reported < ?", p.now.Unix()-int64(machineFresh/time.Second)); err != nil {
			return err
		}
	}
	for key, rows := range p.hours {
		if err := exec("DELETE FROM usage_hours WHERE scope = ? AND at = ?", key.scope, key.at); err != nil {
			return err
		}
		for s, f := range rows.splits {
			if err := exec("INSERT INTO usage_hours (scope, at, provider, model, source, usd, input, output, cache_write, cache_read) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
				append([]any{key.scope, key.at, s.provider, s.model, rows.source}, spendArgs(f)...)...); err != nil {
				return err
			}
		}
	}
	for key, seconds := range p.work {
		if err := exec(`INSERT INTO usage_work_hours (instance_id, at, seconds) VALUES (?, ?, ?)
ON CONFLICT (instance_id, at) DO UPDATE SET seconds = seconds + excluded.seconds`, key.id, key.at, seconds); err != nil {
			return err
		}
	}
	for scope, days := range p.backfills {
		if err := writeBackfill(exec, scope, days, p.now); err != nil {
			return err
		}
	}
	for scope, fills := range p.gapFills {
		for _, g := range fills {
			if err := writeGap(exec, scope, g, p.now); err != nil {
				return err
			}
		}
	}
	if p.fold {
		return fold(exec, p.foldNow)
	}
	return nil
}

// gapFill is what the logs say of a gap: the days with calls, and whether
// they count only the window's hours (exact), as instances since 6.2
// count them. The days of an older one count every call of the day, so
// only the days wholly in the window are kept.
type gapFill struct {
	gap
	days  []instanceapi.SpendHistoryDay
	exact bool
}

// writeGap keeps the days of g, with source gap. Exact days replace the
// scope's hours of the window: the hour the hub last heard of, which it
// recorded only up to then.
func writeGap(exec func(string, ...any) error, scope string, g gapFill, now time.Time) error {
	if g.exact {
		if err := exec("DELETE FROM usage_hours WHERE scope = ? AND at >= ? AND at < ?", scope, g.From, g.Before); err != nil {
			return err
		}
	}
	for _, d := range g.days {
		day, err := time.Parse(time.DateOnly, d.Date)
		if err != nil {
			continue
		}
		if !g.exact && (day.Unix() < g.From || day.Unix()+86400 > g.Before) {
			continue
		}
		if !now.IsZero() && day.Unix() < utcDay(now)-keepDays*86400 {
			continue
		}
		if err := writeDay(exec, scope, day.Unix(), sourceGap, d); err != nil {
			return err
		}
	}
	return nil
}

// writeDay adds d's figures to scope's rows of day with source.
func writeDay(exec func(string, ...any) error, scope string, day int64, source string, d instanceapi.SpendHistoryDay) error {
	splits := map[split]figures{}
	for _, m := range d.Models {
		f := splits[split{m.Provider, m.Model}]
		f.add(figuresOf(m.USD, m.Tokens))
		splits[split{m.Provider, m.Model}] = f
	}
	if len(splits) == 0 {
		splits[split{}] = figuresOf(d.USD, d.Tokens)
	}
	for s, f := range splits {
		if err := exec(`INSERT INTO usage_days (scope, day, provider, model, source, usd, input, output, cache_write, cache_read) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (scope, day, provider, model, source) DO UPDATE SET usd = usd + excluded.usd, input = input + excluded.input, output = output + excluded.output,
cache_write = cache_write + excluded.cache_write, cache_read = cache_read + excluded.cache_read`,
			append([]any{scope, day, s.provider, s.model, source}, spendArgs(f)...)...); err != nil {
			return err
		}
	}
	return nil
}

// writeBackfill replaces scope's backfilled days with days, those the hub
// keeps.
func writeBackfill(exec func(string, ...any) error, scope string, days []instanceapi.SpendHistoryDay, now time.Time) error {
	if err := exec("DELETE FROM usage_days WHERE scope = ? AND source = ?", scope, sourceBackfill); err != nil {
		return err
	}
	for _, d := range days {
		day, err := time.Parse(time.DateOnly, d.Date)
		if err != nil {
			continue
		}
		if !now.IsZero() && day.Unix() < utcDay(now)-keepDays*86400 {
			continue
		}
		if err := writeDay(exec, scope, day.Unix(), sourceBackfill, d); err != nil {
			return err
		}
	}
	return nil
}

// utcDay is the start of now's UTC day, in Unix seconds.
func utcDay(now time.Time) int64 {
	return now.Unix() - ((now.Unix()%86400)+86400)%86400
}

// fold moves the hours of the whole UTC days older than hourlyDays into
// days, and forgets the days older than keepDays, as of now.
func fold(exec func(string, ...any) error, now time.Time) error {
	cutoff := utcDay(now) - hourlyDays*86400
	keep := utcDay(now) - keepDays*86400
	for _, query := range []string{
		`INSERT INTO usage_days (scope, day, provider, model, source, usd, input, output, cache_write, cache_read)
SELECT scope, at - at % 86400, provider, model, source, sum(usd), sum(input), sum(output), sum(cache_write), sum(cache_read)
FROM usage_hours WHERE at < ?1 GROUP BY scope, at - at % 86400, provider, model, source
ON CONFLICT (scope, day, provider, model, source) DO UPDATE SET usd = usd + excluded.usd, input = input + excluded.input,
output = output + excluded.output, cache_write = cache_write + excluded.cache_write, cache_read = cache_read + excluded.cache_read`,
		"DELETE FROM usage_hours WHERE at < ?1",
		`INSERT INTO usage_work_days (instance_id, day, seconds)
SELECT instance_id, at - at % 86400, sum(seconds) FROM usage_work_hours WHERE at < ?1 GROUP BY instance_id, at - at % 86400
ON CONFLICT (instance_id, day) DO UPDATE SET seconds = seconds + excluded.seconds`,
		"DELETE FROM usage_work_hours WHERE at < ?1",
	} {
		if err := exec(query, cutoff); err != nil {
			return err
		}
	}
	for _, query := range []string{
		"DELETE FROM usage_days WHERE day < ?1",
		"DELETE FROM usage_work_days WHERE day < ?1",
		"DELETE FROM usage_hours WHERE at < ?1",
		"DELETE FROM usage_work_hours WHERE at < ?1",
	} {
		if err := exec(query, keep); err != nil {
			return err
		}
	}
	return nil
}
