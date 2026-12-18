package usage

import (
	"cmp"
	"database/sql"
	"encoding/csv"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"time"

	_ "time/tzdata"

	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// GET /api/usage/history: the usage of each day of a range, in a time
// zone, split by one dimension, as JSON or CSV. An hour counts in the day
// it starts in, in the time zone; a UTC day of the folded days in the day
// its noon falls in there.

// WireTypes are the bodies of the usage's routes, for the hub's schema.
var WireTypes = []reflect.Type{reflect.TypeFor[usageHistory](), reflect.TypeFor[machineUsageBody]()}

// Working is an instance at work: since when, and who it is.
type Working struct {
	Since   time.Time
	Subject Subject
}

// Ongoing is the hub's clock now and the instances at work, by ID.
type Ongoing func() (time.Time, map[string]Working)

// Mount adds the usage's routes for signed-in browsers, with the work
// going on as ongoing has it.
func (u *Usage) Mount(r chi.Router, ongoing Ongoing) {
	r.Get("/api/usage/history", func(w http.ResponseWriter, r *http.Request) { u.getHistory(w, r, ongoing) })
	r.Get("/api/usage/machines", func(w http.ResponseWriter, _ *http.Request) {
		now, _ := ongoing()
		u.getMachines(w, now)
	})
}

// The ranges and splits the history takes.
var (
	ranges = []string{"7d", "30d", "90d", "365d", "month", "year"}
	splits = []string{"agent", "type", "machine", "provider", "model", "group"}
)

// UsageFigures are what was spent and worked, as the history sends them.
type UsageFigures struct {
	USD         float64                   `json:"usd" doc:"API-equivalent cost in USD at list prices; each scope once."`
	Tokens      instanceapi.SummaryTokens `json:"tokens" doc:"The tokens of the calls usd adds up."`
	WorkSeconds int64                     `json:"work_seconds" doc:"How long the agents worked, as the hub saw it, each one's time added up. Not split by provider or model."`
}

func (f *UsageFigures) add(o figures) {
	f.USD += o.usd
	f.Tokens.Input += int(o.input)
	f.Tokens.Output += int(o.output)
	f.Tokens.CacheWrite += int(o.cacheWrite)
	f.Tokens.CacheRead += int(o.cacheRead)
	f.Tokens.Total = f.Tokens.Input + f.Tokens.Output + f.Tokens.CacheWrite + f.Tokens.CacheRead
}

func (f *UsageFigures) round() {
	f.USD = math.Round(f.USD*1e6) / 1e6
}

// usageHistory is GET /api/usage/history.
type usageHistory struct {
	Range    string        `json:"range" doc:"The range: 7d, 30d, 90d or 365d (the last days, today included), month (this month) or year (this year)."`
	By       string        `json:"by,omitempty" doc:"What series split the days: agent, type, machine, provider, model or group; missing for none."`
	TimeZone string        `json:"time_zone" doc:"The time zone of the days."`
	From     string        `json:"from" doc:"The first day, YYYY-MM-DD."`
	To       string        `json:"to" doc:"The last day, today, YYYY-MM-DD."`
	Since    string        `json:"since" doc:"The first day the hub has any usage of, YYYY-MM-DD in the time zone; empty when it has none."`
	Totals   UsageFigures  `json:"totals" doc:"The figures of the whole range."`
	Series   []usageSeries `json:"series" nullable:"false" doc:"The series of by, the most spent first, then the most tokens, then the most work; none without by."`
	Days     []usageDay    `json:"days" nullable:"false" doc:"Each day of the range, the earliest first."`
}

// usageSeries is a series of the split: what one agent, machine,
// provider, … did over the range.
type usageSeries struct {
	Key     string `json:"key" doc:"What identifies the series: the agent's machine and name (machine/name), the agent type, the machine, the provider's ID (default for the agent's own), the model or the group; empty when not reported (no group, a model an older instance didn't say)."`
	Label   string `json:"label" doc:"The series' name: the agent's name, the agent type's display name, else the key."`
	Machine string `json:"machine,omitempty" doc:"The agent's machine, for by=agent."`
	Outside bool   `json:"outside,omitempty" doc:"For by=agent: sessions run outside Tendyard in a directory of the machine, which its launcher reported (the key is machine/outside/agent/directory)."`
	UsageFigures
}

// usageDay is a day's figures.
type usageDay struct {
	Date string `json:"date" doc:"The day, YYYY-MM-DD."`
	UsageFigures
	Series []usagePoint `json:"series,omitempty" doc:"The day's figures of each series with any, by key."`
}

// usagePoint is a series' figures of a day.
type usagePoint struct {
	Key string `json:"key" doc:"The series' key."`
	UsageFigures
}

// seriesOf is the series of by a scope's split (s), or an instance's work
// (s nil), counts in: its key, label and machine. fallback names an agent
// without a name.
func seriesOf(by string, machine, name, group, agent, fallback string, s *split) (key, label, host string) {
	switch by {
	case "agent":
		name = cmp.Or(name, fallback)
		return machine + "/" + name, name, machine
	case "type":
		for _, a := range instanceapi.Agents() {
			if string(a.Type) == agent {
				return agent, a.DisplayName, ""
			}
		}
		return agent, agent, ""
	case "machine":
		return machine, machine, ""
	case "group":
		return group, group, ""
	case "provider":
		if s != nil {
			return s.provider, s.provider, ""
		}
	case "model":
		if s != nil {
			return s.model, s.model, ""
		}
	}
	return "", "", ""
}

// outsideLabel names the sessions an agent ran outside Tendyard in a
// directory.
func outsideLabel(dir, agent string) string {
	_, label, _ := seriesOf("type", "", "", "", agent, "", nil)
	return fmt.Sprintf("%s (%s, outside Tendyard)", cmp.Or(dir, "?"), label)
}

// history is the usage of the range rangeName in loc at now, split by by.
func (u *Usage) history(rangeName, by string, loc *time.Location, now time.Time, working map[string]Working) (usageHistory, error) {
	if err := u.marker.Flush(); err != nil {
		return usageHistory{}, err
	}
	year, month, day := now.In(loc).Date()
	var first time.Time
	switch rangeName {
	case "month":
		first = time.Date(year, month, 1, 0, 0, 0, 0, loc)
	case "year":
		first = time.Date(year, 1, 1, 0, 0, 0, 0, loc)
	default:
		n, _ := strconv.Atoi(rangeName[:len(rangeName)-1])
		first = time.Date(year, month, day-(n-1), 0, 0, 0, 0, loc)
	}
	end := time.Date(year, month, day+1, 0, 0, 0, 0, loc)
	body := usageHistory{
		Range: rangeName, By: by, TimeZone: loc.String(),
		From: first.Format(time.DateOnly), To: time.Date(year, month, day, 0, 0, 0, 0, loc).Format(time.DateOnly),
		Series: []usageSeries{}, Days: []usageDay{},
	}
	index := map[string]int{}
	for d := first; d.Before(end); d = time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, loc) {
		index[d.Format(time.DateOnly)] = len(body.Days)
		body.Days = append(body.Days, usageDay{Date: d.Format(time.DateOnly)})
	}
	series := map[string]*usageSeries{}
	points := make([]map[string]*usagePoint, len(body.Days))
	// count adds to the day of date and the totals, and with inSeries, to
	// the series key.
	outside := map[string]bool{}
	count := func(date string, inSeries bool, key, label, machine string, add func(*UsageFigures)) {
		n, ok := index[date]
		if !ok {
			return
		}
		add(&body.Days[n].UsageFigures)
		add(&body.Totals)
		if by == "" || !inSeries {
			return
		}
		s, ok := series[key]
		if !ok {
			s = &usageSeries{Key: key, Label: label, Machine: machine, Outside: outside[key]}
			series[key] = s
		}
		add(&s.UsageFigures)
		if points[n] == nil {
			points[n] = map[string]*usagePoint{}
		}
		p, ok := points[n][key]
		if !ok {
			p = &usagePoint{Key: key}
			points[n][key] = p
		}
		add(&p.UsageFigures)
	}
	hourDate := func(at int64) string { return time.Unix(at, 0).In(loc).Format(time.DateOnly) }
	dayDate := func(day int64) string { return time.Unix(day+12*3600, 0).In(loc).Format(time.DateOnly) }
	splitsWork := by != "provider" && by != "model"

	u.mu.Lock()
	scopes := make(map[string]scopeInfo, len(u.scopes))
	for k, v := range u.scopes {
		scopes[k] = *v
	}
	instances := make(map[string]instanceInfo, len(u.instances))
	for k, v := range u.instances {
		instances[k] = *v
	}
	u.mu.Unlock()

	q := u.db.SQL()
	spend := func(query string, at func(int64) string, args ...any) error {
		rows, err := q.Query(query, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var scope string
			var t int64
			var s split
			var f figures
			if err := rows.Scan(&scope, &t, &s.provider, &s.model, &f.usd, &f.input, &f.output, &f.cacheWrite, &f.cacheRead); err != nil {
				_ = rows.Close()
				return err
			}
			sc := scopes[scope]
			key, label, machine := seriesOf(by, sc.machine, sc.name, sc.group, sc.agent, sc.instanceID, &s)
			if by == "agent" && sc.instanceID == "" && sc.source == sourceLauncher {
				// No instance ever reported it: sessions outside Tendyard,
				// by agent and directory.
				key, label = sc.machine+"/outside/"+sc.agent+"/"+sc.name, outsideLabel(sc.name, sc.agent)
				outside[key] = true
			}
			count(at(t), true, key, label, machine, func(u *UsageFigures) { u.add(f) })
		}
		return hubdb.CloseRows(rows)
	}
	work := func(query string, at func(int64) string, args ...any) error {
		rows, err := q.Query(query, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			var t, seconds int64
			if err := rows.Scan(&id, &t, &seconds); err != nil {
				_ = rows.Close()
				return err
			}
			i := instances[id]
			key, label, machine := seriesOf(by, i.machine, i.name, i.group, i.agent, id, nil)
			count(at(t), splitsWork, key, label, machine, func(f *UsageFigures) { f.WorkSeconds += seconds })
		}
		return hubdb.CloseRows(rows)
	}
	from, to := first.Unix(), end.Unix()
	if err := spend("SELECT scope, at, provider, model, usd, input, output, cache_write, cache_read FROM usage_hours WHERE at >= ? AND at < ?", hourDate, from, to); err != nil {
		return body, err
	}
	if err := spend(`SELECT scope, day, provider, model, sum(usd), sum(input), sum(output), sum(cache_write), sum(cache_read) FROM usage_days
WHERE day >= ? AND day < ? GROUP BY scope, day, provider, model`, dayDate, from-2*86400, to+86400); err != nil {
		return body, err
	}
	if err := work("SELECT instance_id, at, seconds FROM usage_work_hours WHERE at >= ? AND at < ?", hourDate, from, to); err != nil {
		return body, err
	}
	if err := work("SELECT instance_id, day, seconds FROM usage_work_days WHERE day >= ? AND day < ?", dayDate, from-2*86400, to+86400); err != nil {
		return body, err
	}
	// The spans going on, from where the hub counted each instance.
	for id, w := range working {
		since := w.Since.Unix()
		if i, ok := instances[id]; ok {
			since = max(since, i.counted)
		}
		s := w.Subject
		key, label, machine := seriesOf(by, s.Machine, s.Name, s.Group, agentOf(s), id, nil)
		for start := max(since, from); start < min(now.Unix(), to); {
			at := start - start%3600
			next := min(at+3600, now.Unix())
			seconds := next - start
			count(hourDate(start), splitsWork, key, label, machine, func(f *UsageFigures) { f.WorkSeconds += seconds })
			start = next
		}
	}
	var earliest sql.NullInt64
	if err := q.QueryRow(`SELECT min(t) FROM (SELECT min(at) AS t FROM usage_hours UNION ALL SELECT min(day) FROM usage_days
UNION ALL SELECT min(at) FROM usage_work_hours UNION ALL SELECT min(day) FROM usage_work_days)`).Scan(&earliest); err != nil {
		return body, err
	}
	if earliest.Valid {
		body.Since = time.Unix(earliest.Int64, 0).In(loc).Format(time.DateOnly)
	}

	for n := range body.Days {
		d := &body.Days[n]
		d.round()
		for _, p := range points[n] {
			p.round()
			d.Series = append(d.Series, *p)
		}
		slices.SortFunc(d.Series, func(a, b usagePoint) int { return cmp.Compare(a.Key, b.Key) })
	}
	for _, s := range series {
		s.round()
		body.Series = append(body.Series, *s)
	}
	slices.SortFunc(body.Series, func(a, b usageSeries) int {
		return cmp.Or(cmp.Compare(b.USD, a.USD), cmp.Compare(b.Tokens.Total, a.Tokens.Total), cmp.Compare(b.WorkSeconds, a.WorkSeconds), cmp.Compare(a.Key, b.Key))
	})
	body.Totals.round()
	return body, nil
}

// timeZone is the time zone ?tz= names (UTC by default); it answers 400
// for one it doesn't take.
func timeZone(w http.ResponseWriter, tz string) (*time.Location, bool) {
	if tz == "" {
		return time.UTC, true
	}
	loc, err := time.LoadLocation(tz)
	if err != nil || tz == "Local" {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "tz must name a time zone, such as Asia/Taipei")
		return nil, false
	}
	return loc, true
}

// getHistory answers GET /api/usage/history?range=&by=&tz=&format=.
func (u *Usage) getHistory(w http.ResponseWriter, r *http.Request, ongoing Ongoing) {
	query := r.URL.Query()
	loc, ok := timeZone(w, query.Get("tz"))
	if !ok {
		return
	}
	rangeName := cmp.Or(query.Get("range"), "30d")
	if !slices.Contains(ranges, rangeName) {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "range must be 7d, 30d, 90d, 365d, month or year")
		return
	}
	by := query.Get("by")
	if by != "" && !slices.Contains(splits, by) {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "by must be agent, type, machine, provider, model or group")
		return
	}
	format := query.Get("format")
	if format != "" && format != "json" && format != "csv" {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "format must be json or csv")
		return
	}
	if u.db == nil {
		jsonapi.WriteStatus(w, http.StatusNotFound, "this hub keeps no usage history: it has no database")
		return
	}
	now, working := ongoing()
	body, err := u.history(rangeName, by, loc, now, working)
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusInternalServerError, fmt.Sprintf("read the usage history: %v", err))
		return
	}
	if format == "csv" {
		writeCSV(w, body)
		return
	}
	jsonapi.Write(w, http.StatusOK, body)
}

// writeCSV writes body as CSV: a row a day, or with by, a row for each
// series of each day with any.
func writeCSV(w http.ResponseWriter, body usageHistory) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="tendyard-usage-%s-%s.csv"`, body.From, body.To))
	out := csv.NewWriter(w)
	head := []string{"date"}
	if body.By != "" {
		head = append(head, body.By, "label")
	}
	head = append(head, "usd", "input_tokens", "output_tokens", "cache_write_tokens", "cache_read_tokens", "total_tokens", "work_seconds")
	_ = out.Write(head)
	labels := map[string]string{}
	for _, s := range body.Series {
		labels[s.Key] = s.Label
	}
	row := func(date string, series []string, f UsageFigures) {
		t := f.Tokens
		cells := append([]string{date}, series...)
		cells = append(cells, strconv.FormatFloat(f.USD, 'f', -1, 64), strconv.Itoa(t.Input), strconv.Itoa(t.Output),
			strconv.Itoa(t.CacheWrite), strconv.Itoa(t.CacheRead), strconv.Itoa(t.Total), strconv.FormatInt(f.WorkSeconds, 10))
		_ = out.Write(cells)
	}
	for _, d := range body.Days {
		if body.By == "" {
			row(d.Date, nil, d.UsageFigures)
			continue
		}
		for _, p := range d.Series {
			row(d.Date, []string{p.Key, labels[p.Key]}, p.UsageFigures)
		}
	}
	out.Flush()
}
