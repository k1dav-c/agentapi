package activity

import (
	"fmt"
	"slices"
	"time"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/instanceapi"
)

// A hub's year, as events, for the test that Activity and the year in
// review answer the same since they read the usage history as they did
// from the activity ledger of 6.1 (testdata/ledger-*.json were written by
// that ledger from these events).

// scenarioInstance is an instance of the scenario.
type scenarioInstance struct {
	id, name string
	agent    instanceapi.AgentType
}

var scenarioInstances = []scenarioInstance{
	{"inst-a", "alpha", instanceapi.AgentTypeClaude},
	{"inst-b", "beta", instanceapi.AgentTypeCodex},
	{"inst-c", "", instanceapi.AgentTypePi},
	{"inst-d", "delta", instanceapi.AgentType("x-agent")},
}

// scenarioScope is a spend scope of the scenario and the instance that
// reports it, from from until until.
type scenarioScope struct {
	scope       string
	instance    int
	from, until time.Time
}

const (
	eventWork = iota
	eventSpend
	eventBoard
)

// scenarioEvent is what the hub hears at at.
type scenarioEvent struct {
	at   time.Time
	kind int
	// instance is the index of the instance of a span or a summary.
	instance   int
	start, end time.Time
	scope      string
	hours      []instanceapi.SummaryHour
	board      map[string]jobRound
}

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

var (
	// scenarioStart is when the hub started; scenarioMid and scenarioEnd
	// are when the test reads it.
	scenarioStart = mustTime("2026-02-01T00:20:00Z")
	scenarioMid   = mustTime("2026-07-15T12:40:00Z")
	scenarioEnd   = mustTime("2026-12-19T10:30:00Z")
	// scenarioOutages are when the hub didn't run: summaries and spans
	// don't reach it.
	scenarioOutages = [][2]time.Time{
		{mustTime("2026-03-10T05:00:00Z"), mustTime("2026-03-10T20:00:00Z")},
		{mustTime("2026-06-01T00:00:00Z"), mustTime("2026-06-04T12:00:00Z")},
	}
	scenarioScopes = []scenarioScope{
		{"scope-1", 0, scenarioStart, scenarioEnd},
		{"scope-2", 1, scenarioStart, mustTime("2026-10-01T00:00:00Z")},
		{"scope-3", 2, mustTime("2026-05-01T00:00:00Z"), scenarioEnd},
	}
)

// scenarioOngoing is since when each instance works at the end.
func scenarioOngoing(at time.Time) map[string]time.Time {
	if !at.Equal(scenarioEnd) {
		return map[string]time.Time{}
	}
	return map[string]time.Time{"inst-a": mustTime("2026-12-19T09:10:00Z"), "inst-c": mustTime("2026-12-19T10:00:00Z")}
}

func down(at time.Time) bool {
	for _, o := range scenarioOutages {
		if !at.Before(o[0]) && at.Before(o[1]) {
			return true
		}
	}
	return false
}

// hourSpend is what scope n spent in the hour at, whole: dyadic amounts, so
// sums in any order are exact.
func hourSpend(n int, at time.Time) (instanceapi.SummaryHour, bool) {
	h := int(at.Unix() / 3600)
	if (h+n)%3 == 0 || at.Before(scenarioStart.Truncate(time.Hour)) {
		return instanceapi.SummaryHour{}, false
	}
	tokens := instanceapi.SummaryTokens{Input: 1000 * (h%5 + 1), Output: 200 * (h%3 + 1), CacheWrite: 400 * (n + 1), CacheRead: 5000 * (h % 4)}
	tokens.Total = tokens.Input + tokens.Output + tokens.CacheWrite + tokens.CacheRead
	return instanceapi.SummaryHour{Hour: at, USD: float64(h%7+1)*0.125 + float64(n)*0.5, Tokens: tokens}, true
}

// summaryHours are the 25 hours a summary of scope n at now lists: the
// hour under way at half its figure.
func summaryHours(n int, now time.Time) []instanceapi.SummaryHour {
	var hours []instanceapi.SummaryHour
	current := now.Truncate(time.Hour)
	for at := current.Add(-24 * time.Hour); !at.After(current); at = at.Add(time.Hour) {
		h, ok := hourSpend(n, at)
		if !ok {
			continue
		}
		if at.Equal(current) {
			h.USD /= 2
			h.Tokens = instanceapi.SummaryTokens{Input: h.Tokens.Input / 2, Output: h.Tokens.Output / 2, CacheWrite: h.Tokens.CacheWrite / 2, CacheRead: h.Tokens.CacheRead / 2}
			h.Tokens.Total = h.Tokens.Input + h.Tokens.Output + h.Tokens.CacheWrite + h.Tokens.CacheRead
		}
		hours = append(hours, h)
	}
	return hours
}

// scenarioEvents are the scenario's events up to until, in order.
func scenarioEvents(until time.Time) []scenarioEvent {
	var events []scenarioEvent
	// A summary of each scope every hour at 20 past.
	for at := scenarioStart; !at.After(until); at = at.Add(time.Hour) {
		if down(at) {
			continue
		}
		for n, s := range scenarioScopes {
			if at.Before(s.from) || !at.Before(s.until) {
				continue
			}
			events = append(events, scenarioEvent{at: at, kind: eventSpend, instance: s.instance, scope: s.scope, hours: summaryHours(n, at)})
		}
	}
	// Spans of work: most days, each instance, some across midnight in
	// some time zones, some across UTC midnight.
	day := scenarioStart.Truncate(24 * time.Hour)
	for d := 0; day.Add(time.Duration(d) * 24 * time.Hour).Before(until); d++ {
		date := day.Add(time.Duration(d) * 24 * time.Hour)
		for k := range scenarioInstances {
			if (d*3+k)%4 == 0 {
				continue
			}
			start := date.Add(8*time.Hour + time.Duration(k)*2*time.Hour + time.Duration(d%60)*time.Minute + time.Duration(k*7)*time.Second)
			end := start.Add(30*time.Minute + time.Duration((d*7+k*13)%300)*time.Minute)
			events = append(events, scenarioEvent{at: end, kind: eventWork, instance: k, start: start, end: end})
		}
		if d%10 == 0 {
			start := date.Add(22 * time.Hour)
			events = append(events, scenarioEvent{at: start.Add(5 * time.Hour), kind: eventWork, instance: 0, start: start, end: start.Add(5 * time.Hour)})
		}
	}
	// The dispatch: a job every 5 days that opens a pull request a day
	// later and is done two days after; every third goes a second round.
	jobs := map[string]jobRound{}
	type step struct {
		at  time.Time
		job string
		set func(*jobRound)
	}
	var steps []step
	for n := 0; scenarioStart.Add(time.Duration(n) * 5 * 24 * time.Hour).Before(until); n++ {
		at := scenarioStart.Add(time.Duration(n)*5*24*time.Hour + 3*time.Hour)
		job := fmt.Sprintf("org/repo#%d", n)
		steps = append(steps,
			step{at, job, func(j *jobRound) { *j = jobRound{round: 1, state: dispatch.JobWorking} }},
			step{at.Add(24 * time.Hour), job, func(j *jobRound) { j.pr = "https://example.com/pr/" + job }},
			step{at.Add(72 * time.Hour), job, func(j *jobRound) { j.state = dispatch.JobDone }},
		)
		if n%3 == 0 {
			steps = append(steps,
				step{at.Add(96 * time.Hour), job, func(j *jobRound) { *j = jobRound{round: 2, state: dispatch.JobWorking} }},
				step{at.Add(100 * time.Hour), job, func(j *jobRound) { j.pr = "https://example.com/pr2/" + job; j.state = dispatch.JobDone }},
			)
		}
		steps = append(steps, step{at.Add(200 * time.Hour), job, nil})
	}
	slices.SortStableFunc(steps, func(a, b step) int { return a.at.Compare(b.at) })
	for _, s := range steps {
		if s.at.After(until) {
			break
		}
		if s.set == nil {
			delete(jobs, s.job)
		} else {
			j := jobs[s.job]
			s.set(&j)
			jobs[s.job] = j
		}
		if down(s.at) {
			continue
		}
		board := make(map[string]jobRound, len(jobs))
		for k, v := range jobs {
			board[k] = v
		}
		events = append(events, scenarioEvent{at: s.at, kind: eventBoard, board: board})
	}
	events = slices.DeleteFunc(events, func(e scenarioEvent) bool {
		return e.at.After(until) || down(e.at) || (e.kind == eventWork && (down(e.start) || down(e.end)))
	})
	slices.SortStableFunc(events, func(a, b scenarioEvent) int { return a.at.Compare(b.at) })
	return events
}

// scenarioZones are the time zones the test reads the days in.
var scenarioZones = []string{"UTC", "Asia/Taipei", "America/Los_Angeles"}
