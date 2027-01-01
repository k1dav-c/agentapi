package collector

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/coder/agentapi/lib/insights"
	"github.com/coder/agentapi/lib/orgstats"
)

// WireTypes are the collector's bodies, for the schema its page's types
// come from (lib/hub's).
var WireTypes = []reflect.Type{
	reflect.TypeFor[StatsBody](),
	reflect.TypeFor[StatsPerson](),
	reflect.TypeFor[StatsPersonChange](),
	reflect.TypeFor[StatsPersonKey](),
	reflect.TypeFor[StatsSignIn](),
	reflect.TypeFor[StatsSession](),
}

// Ranges are the ranges the page shows, in days.
var Ranges = map[string]int{"7d": 7, "30d": 30, "90d": 90}

// StatsFigures are what one or more people's agents did.
type StatsFigures struct {
	USD         float64 `json:"usd" doc:"API-equivalent cost in USD, at list prices."`
	Tokens      int64   `json:"tokens" doc:"The tokens of every kind."`
	WorkSeconds int64   `json:"work_seconds"`
	Completed   int64   `json:"completed"`
	Failed      int64   `json:"failed"`
	Limited     int64   `json:"limited"`
	HandedOut   int64   `json:"handed_out"`
}

func (f *StatsFigures) add(o StatsFigures) {
	f.USD += o.USD
	f.Tokens += o.Tokens
	f.WorkSeconds += o.WorkSeconds
	f.Completed += o.Completed
	f.Failed += o.Failed
	f.Limited += o.Limited
	f.HandedOut += o.HandedOut
}

func (f *StatsFigures) round() { f.USD = math.Round(f.USD*10_000) / 10_000 }

func (f StatsFigures) zero() bool { return f == StatsFigures{} }

// StatsDay is a day of everyone's.
type StatsDay struct {
	Day    string `json:"day"`
	Active int    `json:"active" doc:"How many people were active."`
	StatsFigures
}

// StatsSplit is what counts under an agent type or a model.
type StatsSplit struct {
	Key    string `json:"key"`
	People int    `json:"people" doc:"How many people it is of."`
	StatsFigures
}

// StatsFeature is a page's feature's use.
type StatsFeature struct {
	Name    string           `json:"name"`
	Surface insights.Surface `json:"surface"`
	Count   int64            `json:"count"`
	People  int              `json:"people" doc:"How many people used it."`
}

// StatsPerson is a person and what they did in the range.
type StatsPerson struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	ReportedAt *time.Time `json:"reported_at,omitempty" doc:"When their hub last reported; missing for never, or since they erased their reports."`
	ActiveDays int        `json:"active_days" doc:"The days an agent of theirs worked or a page was used."`
	StatsFigures
	Phone    int64          `json:"phone" doc:"What they did on a phone's pages."`
	Desktop  int64          `json:"desktop"`
	Agents   []StatsSplit   `json:"agents" nullable:"false"`
	Models   []StatsSplit   `json:"models" nullable:"false"`
	Features []StatsFeature `json:"features" nullable:"false" doc:"What they used, the most used first."`
}

// StatsBody is GET /api/stats.
type StatsBody struct {
	Organization string `json:"organization"`
	Range        string `json:"range" enum:"7d,30d,90d"`
	From         string `json:"from" doc:"The first UTC day, YYYY-MM-DD."`
	To           string `json:"to" doc:"The last."`
	KeepDays     int    `json:"keep_days" doc:"How long the collector keeps a day."`
	StatsFigures
	Active   int            `json:"active" doc:"How many people were active in the range."`
	Days     []StatsDay     `json:"days" nullable:"false" doc:"Each day of the range."`
	People   []StatsPerson  `json:"people" nullable:"false" doc:"Everyone who may report, by name."`
	Agents   []StatsSplit   `json:"agents" nullable:"false"`
	Models   []StatsSplit   `json:"models" nullable:"false"`
	Features []StatsFeature `json:"features" nullable:"false" doc:"The pages' features, those most people use first."`
	Unused   []StatsFeature `json:"unused" nullable:"false" doc:"The pages' features nobody used in the range."`
}

// split adds up figures by key and who they are of.
type split map[string]map[string]*StatsFigures

func (s split) add(key, person string, f StatsFigures) {
	if f.zero() {
		return
	}
	if s[key] == nil {
		s[key] = map[string]*StatsFigures{}
	}
	if s[key][person] == nil {
		s[key][person] = &StatsFigures{}
	}
	s[key][person].add(f)
}

// list is the split of one person, or of everyone (""), the most spent
// first.
func (s split) list(person string) []StatsSplit {
	out := []StatsSplit{}
	for key, people := range s {
		row := StatsSplit{Key: key}
		for id, f := range people {
			if person == "" || id == person {
				row.add(*f)
				row.People++
			}
		}
		if row.People > 0 {
			row.round()
			out = append(out, row)
		}
	}
	slices.SortFunc(out, func(a, b StatsSplit) int {
		return cmp.Or(cmp.Compare(b.USD, a.USD), cmp.Compare(b.WorkSeconds, a.WorkSeconds), cmp.Compare(a.Key, b.Key))
	})
	return out
}

type featureKey struct {
	name    string
	surface insights.Surface
}

// stats are the figures of rangeName as of now.
func (c *Collector) stats(rangeName string, now time.Time) (StatsBody, error) {
	n := Ranges[rangeName]
	first := now.UTC().AddDate(0, 0, 1-n)
	body := StatsBody{
		Organization: c.config.Organization, Range: rangeName, From: insights.Day(first), To: insights.Day(now), KeepDays: c.config.KeepDays,
		Days: make([]StatsDay, n), People: []StatsPerson{}, Features: []StatsFeature{}, Unused: []StatsFeature{},
	}
	index := map[string]int{}
	for i := range n {
		body.Days[i].Day = insights.Day(first.AddDate(0, 0, i))
		index[body.Days[i].Day] = i
	}
	people, err := c.store.people()
	if err != nil {
		return body, err
	}
	byID := map[string]*StatsPerson{}
	for _, p := range people {
		s := StatsPerson{ID: p.id, Name: p.name, CreatedAt: time.Unix(p.createdAt, 0).UTC()}
		if p.reportedAt != 0 {
			at := time.Unix(p.reportedAt, 0).UTC()
			s.ReportedAt = &at
		}
		byID[p.id] = &s
	}
	agents, models := split{}, split{}
	features := map[featureKey]map[string]int64{}
	if err := c.store.eachDay(body.From, body.To, func(id string, day orgstats.Day) {
		p, at := byID[id], index[day.Day]
		if p == nil {
			return
		}
		var total StatsFigures
		count := func(agent insights.Agent, f StatsFigures) {
			agents.add(string(agent), id, f)
			total.add(f)
		}
		for _, u := range day.Usage {
			f := StatsFigures{USD: u.USD, Tokens: u.Input + u.Output + u.CacheWrite + u.CacheRead}
			count(u.Agent, f)
			models.add(cmp.Or(u.Model, "unknown"), id, f)
		}
		for _, w := range day.Work {
			count(w.Agent, StatsFigures{WorkSeconds: w.Seconds})
		}
		for _, t := range day.Tasks {
			count(t.Agent, StatsFigures{Completed: t.Completed, Failed: t.Failed, Limited: t.Limited, HandedOut: t.HandedOut})
		}
		used := false
		for _, f := range day.Features {
			if f.Surface == insights.SurfaceInstance {
				continue
			}
			used = true
			switch f.Device {
			case insights.DevicePhone:
				p.Phone += f.Count
			case insights.DeviceDesktop:
				p.Desktop += f.Count
			}
			if !insights.IsFeature(string(f.Name), f.Surface) {
				continue
			}
			k := featureKey{string(f.Name), f.Surface}
			if features[k] == nil {
				features[k] = map[string]int64{}
			}
			features[k][id] += f.Count
		}
		p.add(total)
		body.Days[at].add(total)
		if used || !total.zero() {
			p.ActiveDays++
			body.Days[at].Active++
		}
	}); err != nil {
		return body, err
	}
	for i := range body.Days {
		body.add(body.Days[i].StatsFigures)
		body.Days[i].round()
	}
	body.round()
	body.Agents, body.Models = agents.list(""), models.list("")
	for k, by := range features {
		all := StatsFeature{Name: k.name, Surface: k.surface, People: len(by)}
		for id, n := range by {
			all.Count += n
			byID[id].Features = append(byID[id].Features, StatsFeature{Name: k.name, Surface: k.surface, Count: n, People: 1})
		}
		body.Features = append(body.Features, all)
	}
	sortFeatures(body.Features)
	for _, f := range insights.Features() {
		if features[featureKey{f.Name, f.Surface}] == nil {
			body.Unused = append(body.Unused, StatsFeature{Name: f.Name, Surface: f.Surface})
		}
	}
	for _, p := range people {
		s := byID[p.id]
		s.round()
		s.Agents, s.Models = agents.list(p.id), models.list(p.id)
		if s.Features == nil {
			s.Features = []StatsFeature{}
		}
		sortFeatures(s.Features)
		if s.ActiveDays > 0 {
			body.Active++
		}
		body.People = append(body.People, *s)
	}
	return body, nil
}

func sortFeatures(features []StatsFeature) {
	slices.SortFunc(features, func(a, b StatsFeature) int {
		return cmp.Or(cmp.Compare(b.People, a.People), cmp.Compare(b.Count, a.Count), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Surface, b.Surface))
	})
}

// writeCSV writes the range's days, a row for each person's agent type and
// model, work, tasks and feature of a day.
func (c *Collector) writeCSV(w io.Writer, from, to string) error {
	people, err := c.store.people()
	if err != nil {
		return err
	}
	names := map[string]string{}
	for _, p := range people {
		names[p.id] = safeCell(p.name)
	}
	out := csv.NewWriter(w)
	if err := out.Write([]string{
		"day", "person", "kind", "agent", "name", "surface", "device", "result", "variant", "error",
		"count", "usd", "input", "output", "cache_write", "cache_read", "work_seconds", "completed", "failed", "limited", "handed_out",
	}); err != nil {
		return err
	}
	n := func(v int64) string { return strconv.FormatInt(v, 10) }
	if err := c.store.eachDay(from, to, func(id string, d orgstats.Day) {
		who := names[id]
		for _, u := range d.Usage {
			_ = out.Write([]string{d.Day, who, "usage", string(u.Agent), u.Model, "", "", "", "", "", "", fmt.Sprintf("%.4f", u.USD), n(u.Input), n(u.Output), n(u.CacheWrite), n(u.CacheRead), "", "", "", "", ""})
		}
		for _, x := range d.Work {
			_ = out.Write([]string{d.Day, who, "work", string(x.Agent), "", "", "", "", "", "", "", "", "", "", "", "", n(x.Seconds), "", "", "", ""})
		}
		for _, t := range d.Tasks {
			_ = out.Write([]string{d.Day, who, "tasks", string(t.Agent), "", "", "", "", "", "", "", "", "", "", "", "", "", n(t.Completed), n(t.Failed), n(t.Limited), n(t.HandedOut)})
		}
		for _, f := range d.Features {
			_ = out.Write([]string{d.Day, who, "feature", string(f.Agent), string(f.Name), string(f.Surface), string(f.Device), string(f.Result), f.Variant, string(f.Error), n(f.Count), "", "", "", "", "", "", "", "", "", ""})
		}
	}); err != nil {
		return err
	}
	out.Flush()
	return out.Error()
}

// safeCell is a name for a spreadsheet, which reads one that starts so as
// a formula.
func safeCell(s string) string {
	if s != "" && slices.Contains([]byte("=+-@\t\r"), s[0]) {
		return "'" + s
	}
	return s
}
