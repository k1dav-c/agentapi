package usage

import (
	"cmp"
	"database/sql"
	"math"
	"slices"
	"time"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// Reading the history: every figure that counts in a range of days of a
// time zone, for GET /api/usage/history, the Activity card and the year in
// review. An hour counts in the day it starts in, in the time zone; a UTC
// day of the folded or backfilled days in the day its noon falls in there.
//
// The rows imported from the activity ledger (sourceImport) are the
// hub's totals of each hour before the history, with no scope: each of
// their figures counts only for what it has more than the history's own
// rows, first of the same hour, then of the same UTC day's day rows
// (backfilled, gap-filled or folded). Where the history has the hour, its
// rows stand; where it has nothing, the ledger's hour counts whole; where
// both have some (the history began, or backfilled, within the ledger's
// year), the larger counts.

// amounts are a row's figures: spend and work.
type amounts struct {
	figures
	work int64
}

func (a *amounts) add(o amounts) {
	a.figures.add(o.figures)
	a.work += o.work
}

// row is a figure that counts: a scope's spend of a split, or an
// instance's work, in the day date of the time zone.
type row struct {
	date string
	// utcDay is the start of the row's UTC day; hour, of its hour, for a
	// row of an hour (else -1).
	utcDay, hour int64
	spend        bool
	// scope and sc are a spend's; id and inst a work's (subject, for a
	// span going on).
	scope    string
	sc       scopeInfo
	split    split
	id       string
	inst     instanceInfo
	subject  *Subject
	imported bool
	amounts
}

// scaled is a of the import's figures of a day, less what the history's
// own rows of the day have of each (nat), shared out over the day's
// import rows (whole, the day's sum of them): a row's share of what is
// left.
func scaled(a, whole, nat amounts) amounts {
	part := func(v, all, own float64) float64 {
		switch {
		case own <= 0:
			return v
		case own >= all:
			return 0
		}
		return v * (all - own) / all
	}
	ints := func(v, all, own int64) int64 {
		return int64(math.Round(part(float64(v), float64(all), float64(own))))
	}
	return amounts{
		figures: figures{
			usd:        part(a.usd, whole.usd, nat.usd),
			input:      ints(a.input, whole.input, nat.input),
			output:     ints(a.output, whole.output, nat.output),
			cacheWrite: ints(a.cacheWrite, whole.cacheWrite, nat.cacheWrite),
			cacheRead:  ints(a.cacheRead, whole.cacheRead, nat.cacheRead),
		},
		work: ints(a.work, whole.work, nat.work),
	}
}

// snapshot is a copy of the scopes and instances, to read without the
// lock.
func (u *Usage) snapshot() (map[string]scopeInfo, map[string]instanceInfo) {
	u.mu.Lock()
	defer u.mu.Unlock()
	scopes := make(map[string]scopeInfo, len(u.scopes))
	for k, v := range u.scopes {
		scopes[k] = *v
	}
	instances := make(map[string]instanceInfo, len(u.instances))
	for k, v := range u.instances {
		instances[k] = *v
	}
	return scopes, instances
}

// scan calls visit with every row that counts in the days of loc from
// first's to end's (exclusive), with the spans going on (working) up to
// now: the history's own rows, then the import's, each its share of what
// the history's rows of its UTC day don't have.
func (u *Usage) scan(loc *time.Location, first, end, now time.Time, working map[string]Working, visit func(row)) error {
	from, to := first.Format(time.DateOnly), end.Format(time.DateOnly)
	in := func(date string) bool { return date >= from && date < to }
	hourDate := func(at int64) string { return time.Unix(at, 0).In(loc).Format(time.DateOnly) }
	dayDate := func(day int64) string { return time.Unix(day+12*3600, 0).In(loc).Format(time.DateOnly) }
	// Whole UTC days around the range, so each day's own rows are all
	// read for the import's.
	lo, hi := utcDay(first)-86400, utcDay(end)+2*86400

	// The history's own figures: of each hour, of each UTC day's day rows,
	// and of each UTC day in all.
	nativeHours, nativeDays, nativeAll := map[int64]amounts{}, map[int64]amounts{}, map[int64]amounts{}
	addTo := func(m map[int64]amounts, k int64, a amounts) {
		n := m[k]
		n.add(a)
		m[k] = n
	}
	var imported []row
	emit := func(r row) {
		if r.imported {
			imported = append(imported, r)
			return
		}
		if r.hour >= 0 {
			addTo(nativeHours, r.hour, r.amounts)
		} else {
			addTo(nativeDays, r.utcDay, r.amounts)
		}
		addTo(nativeAll, r.utcDay, r.amounts)
		if in(r.date) {
			visit(r)
		}
	}

	scopes, instances := u.snapshot()
	if u.db != nil {
		if err := u.marker.Flush(); err != nil {
			return err
		}
		q := u.db.SQL()
		spend := func(query string, hourly bool) error {
			rows, err := q.Query(query, lo, hi)
			if err != nil {
				return err
			}
			for rows.Next() {
				r := row{spend: true}
				var t int64
				var source string
				if err := rows.Scan(&r.scope, &t, &r.split.provider, &r.split.model, &source, &r.usd, &r.input, &r.output, &r.cacheWrite, &r.cacheRead); err != nil {
					_ = rows.Close()
					return err
				}
				r.sc, r.imported = scopes[r.scope], source == sourceImport
				if hourly {
					r.date, r.utcDay, r.hour = hourDate(t), t-t%86400, t
				} else {
					r.date, r.utcDay, r.hour = dayDate(t), t, -1
				}
				emit(r)
			}
			return hubdb.CloseRows(rows)
		}
		work := func(query string, hourly bool) error {
			rows, err := q.Query(query, lo, hi)
			if err != nil {
				return err
			}
			for rows.Next() {
				var r row
				var t int64
				if err := rows.Scan(&r.id, &t, &r.work); err != nil {
					_ = rows.Close()
					return err
				}
				r.inst, r.imported = instances[r.id], r.id == importInstance
				if hourly {
					r.date, r.utcDay, r.hour = hourDate(t), t-t%86400, t
				} else {
					r.date, r.utcDay, r.hour = dayDate(t), t, -1
				}
				emit(r)
			}
			return hubdb.CloseRows(rows)
		}
		for _, step := range []func() error{
			func() error {
				return spend("SELECT scope, at, provider, model, source, usd, input, output, cache_write, cache_read FROM usage_hours WHERE at >= ? AND at < ?", true)
			},
			func() error {
				return spend(`SELECT scope, day, provider, model, source, sum(usd), sum(input), sum(output), sum(cache_write), sum(cache_read) FROM usage_days
WHERE day >= ? AND day < ? GROUP BY scope, day, provider, model, source`, false)
			},
			func() error {
				return work("SELECT instance_id, at, seconds FROM usage_work_hours WHERE at >= ? AND at < ?", true)
			},
			func() error {
				return work("SELECT instance_id, day, seconds FROM usage_work_days WHERE day >= ? AND day < ?", false)
			},
		} {
			if err := step(); err != nil {
				return err
			}
		}
	}
	// The spans going on, from where the hub counted each instance.
	for _, id := range slices.Sorted(func(yield func(string) bool) {
		for id := range working {
			if !yield(id) {
				return
			}
		}
	}) {
		w := working[id]
		since := w.Since.Unix()
		if i, ok := instances[id]; ok {
			since = max(since, i.counted)
		}
		subject := w.Subject
		for start := max(since, lo); start < min(now.Unix(), hi); {
			at := start - start%3600
			next := min(at+3600, now.Unix())
			emit(row{date: hourDate(start), utcDay: at - at%86400, hour: at, id: id, inst: instances[id], subject: &subject, amounts: amounts{work: next - start}})
			start = next
		}
	}
	// The import's rows: what is left of each hour, then of each day.
	wholeHours := map[int64]amounts{}
	for _, r := range imported {
		if r.hour >= 0 {
			addTo(wholeHours, r.hour, r.amounts)
		}
	}
	wholeDays := map[int64]amounts{}
	for n, r := range imported {
		if r.hour >= 0 {
			imported[n].amounts = scaled(r.amounts, wholeHours[r.hour], nativeHours[r.hour])
		}
		addTo(wholeDays, r.utcDay, imported[n].amounts)
	}
	for _, r := range imported {
		if !in(r.date) {
			continue
		}
		own := nativeDays[r.utcDay]
		if r.hour < 0 {
			own = nativeAll[r.utcDay]
		}
		r.amounts = scaled(r.amounts, wholeDays[r.utcDay], own)
		visit(r)
	}
	return nil
}

// earliest is the start of the first hour or day the history has a row
// of, all of them or, with own, its own (not the import's); zero for none.
func (u *Usage) earliest(own bool) (time.Time, error) {
	if u.db == nil {
		return time.Time{}, nil
	}
	query := `SELECT min(t) FROM (SELECT min(at) AS t FROM usage_hours UNION ALL SELECT min(day) FROM usage_days
UNION ALL SELECT min(at) FROM usage_work_hours UNION ALL SELECT min(day) FROM usage_work_days)`
	if own {
		query = `SELECT min(t) FROM (SELECT min(at) AS t FROM usage_hours WHERE source != 'activity-import'
UNION ALL SELECT min(day) FROM usage_days WHERE source != 'activity-import'
UNION ALL SELECT min(at) FROM usage_work_hours WHERE instance_id != ''
UNION ALL SELECT min(day) FROM usage_work_days WHERE instance_id != '')`
	}
	var t sql.NullInt64
	if err := u.db.SQL().QueryRow(query).Scan(&t); err != nil || !t.Valid {
		return time.Time{}, err
	}
	return time.Unix(t.Int64, 0), nil
}

// DayFigures are a day's figures, for the Activity card.
type DayFigures struct {
	Date string
	UsageFigures
}

func (f *UsageFigures) addAmounts(a amounts) {
	f.add(a.figures)
	f.WorkSeconds += a.work
}

// Days are the figures of the n days from first's in loc, with the spans
// going on (working) up to now, and since when the hub keeps them: when it
// began keeping its activity, or its first row if earlier.
func (u *Usage) Days(loc *time.Location, first time.Time, n int, now time.Time, working map[string]Working) ([]DayFigures, time.Time, error) {
	year, month, day := first.In(loc).Date()
	days := make([]DayFigures, n)
	index := make(map[string]int, n)
	for k := range n {
		date := time.Date(year, month, day+k, 0, 0, 0, 0, loc).Format(time.DateOnly)
		days[k].Date = date
		index[date] = k
	}
	since := u.started
	if earliest, err := u.earliest(false); err != nil {
		return nil, since, err
	} else if !earliest.IsZero() && earliest.Before(since) {
		since = earliest
	}
	start := time.Date(year, month, day, 0, 0, 0, 0, loc)
	end := time.Date(year, month, day+n, 0, 0, 0, 0, loc)
	err := u.scan(loc, start, end, now, working, func(r row) {
		if k, ok := index[r.date]; ok {
			days[k].addAmounts(r.amounts)
		}
	})
	for k := range days {
		days[k].round()
	}
	return days, since, err
}

// Breakdown keys: the agent type (agent/<type>, other for one the hub
// doesn't know) and the project (project/<name>, the instance's ID when it
// has none) a row counts under, for the year in review.
func agentKey(agent string) string {
	if slices.ContainsFunc(instanceapi.Agents(), func(a instanceapi.Agent) bool { return string(a.Type) == agent }) {
		return "agent/" + agent
	}
	return "agent/other"
}

func projectKey(name, id string) string { return "project/" + cmp.Or(name, id) }

// keysOf are the breakdown keys r counts under; none for the import's.
func keysOf(r row) []string {
	switch {
	case r.imported:
		return nil
	case r.spend:
		return []string{agentKey(r.sc.agent), projectKey(r.sc.name, r.sc.instanceID)}
	case r.subject != nil:
		return []string{agentKey(agentOf(*r.subject)), projectKey(r.subject.Name, r.id)}
	}
	return []string{agentKey(r.inst.agent), projectKey(r.inst.name, r.id)}
}

// Breakdown is the work and spend of each agent type and project
// (agentKey, projectKey) over the days of loc from from to to
// (YYYY-MM-DD), with the spans going on up to now, and since when the hub
// has it ("" for never): the history's rows, and the ledger's breakdown
// (usage_import_by) of each UTC day for what they don't have.
func (u *Usage) Breakdown(loc *time.Location, from, to string, now time.Time, working map[string]Working) (map[string]UsageFigures, string, error) {
	sums := map[string]UsageFigures{}
	bySince := u.bySince
	if own, err := u.earliest(true); err != nil {
		return nil, "", err
	} else if !own.IsZero() && (bySince.IsZero() || own.Before(bySince)) {
		bySince = own
	}
	since := ""
	if !bySince.IsZero() {
		since = bySince.In(loc).Format(time.DateOnly)
	}
	first, err := time.ParseInLocation(time.DateOnly, from, loc)
	if err != nil {
		return sums, since, nil
	}
	last, err := time.ParseInLocation(time.DateOnly, to, loc)
	if err != nil {
		return sums, since, nil
	}
	end := time.Date(last.Year(), last.Month(), last.Day()+1, 0, 0, 0, 0, loc)
	type keyDay struct {
		key string
		day int64
	}
	native := map[keyDay]amounts{}
	if err := u.scan(loc, first, end, now, working, func(r row) {
		for _, key := range keysOf(r) {
			s := sums[key]
			s.addAmounts(r.amounts)
			sums[key] = s
			n := native[keyDay{key, r.utcDay}]
			n.add(r.amounts)
			native[keyDay{key, r.utcDay}] = n
		}
	}); err != nil {
		return nil, since, err
	}
	if u.db != nil {
		dayDate := func(day int64) string { return time.Unix(day+12*3600, 0).In(loc).Format(time.DateOnly) }
		if err := hubdb.Each(u.db.SQL(), "SELECT key, day, work, usd FROM usage_import_by WHERE day >= ? AND day < ?", func(scan func(...any) error) error {
			var key string
			var a amounts
			var day int64
			if err := scan(&key, &day, &a.work, &a.usd); err != nil {
				return err
			}
			if date := dayDate(day); date < from || date > to {
				return nil
			}
			left := scaled(a, a, native[keyDay{key, day}])
			s := sums[key]
			s.addAmounts(left)
			sums[key] = s
			return nil
		}, utcDay(first)-86400, utcDay(end)+86400); err != nil {
			return nil, since, err
		}
	}
	for key, s := range sums {
		s.round()
		sums[key] = s
	}
	return sums, since, nil
}
