package activity

import (
	"cmp"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// The year in review (GET /api/wrapped): the hub's activity of a year,
// summed up for the page's card. The days and their totals are those of
// GET /api/activity (activity.totals); the agents and projects come from
// the usage history's breakdown (usage.Breakdown), the dispatch's from its
// counts (dispatch.go).

const (
	// wrappedProjects is how many projects the year in review lists.
	wrappedProjects = 5
	// wrappedFirstYear is the earliest year GET /api/wrapped takes.
	wrappedFirstYear = 1970
)

// wrappedBody is GET /api/wrapped.
type wrappedBody struct {
	Year           int                       `json:"year" doc:"The year."`
	TimeZone       string                    `json:"time_zone" doc:"The time zone of the days."`
	From           string                    `json:"from" doc:"The first day counted, as YYYY-MM-DD: January 1st, or the day the hub began keeping its activity if later. Empty when no day of the year is counted."`
	To             string                    `json:"to" doc:"The last day counted, as YYYY-MM-DD: December 31st, or today in the current year. Empty when no day of the year is counted."`
	Since          string                    `json:"since" doc:"The first day the hub kept its activity, as GET /api/activity has it."`
	BreakdownSince string                    `json:"breakdown_since" doc:"The first day of the breakdown by agent, project and dispatch, as YYYY-MM-DD; empty before the hub recorded any."`
	WorkSeconds    int64                     `json:"work_seconds" doc:"How long the agents worked in the days counted, each one's time added up."`
	USD            float64                   `json:"usd" doc:"What the agents' sessions spent in the days counted, API-equivalent at list prices."`
	Tokens         instanceapi.SummaryTokens `json:"tokens" doc:"The tokens of the calls usd adds up."`
	ActiveDays     int                       `json:"active_days" doc:"The days with work."`
	LongestStreak  wrappedStreak             `json:"longest_streak" doc:"The longest run of days with work, the earliest of equal ones."`
	CurrentStreak  int                       `json:"current_streak" doc:"The days with work in a row up to today, or up to yesterday while today has none; 0 for a year past."`
	BestMonth      *wrappedBestMonth         `json:"best_month" doc:"The month with the most work, the earliest of equal ones; null without work."`
	BestWeekday    *wrappedBestWeekday       `json:"best_weekday" doc:"The day of the week with the most work, the earliest of equal ones from Sunday; null without work."`
	BusiestDay     *wrappedDay               `json:"busiest_day" doc:"The day with the most work, the earliest of equal ones; null without work."`
	Months         []wrappedMonth            `json:"months" nullable:"false" doc:"Each month's totals, January first: always 12."`
	Weekdays       []wrappedWeekday          `json:"weekdays" nullable:"false" doc:"Each day of the week's work, Sunday first: always 7."`
	Days           []wrappedDay              `json:"days" nullable:"false" doc:"Each day counted, from from to to."`
	Agents         []wrappedAgent            `json:"agents" nullable:"false" doc:"Each agent type's work and spend from the breakdown, the most work first."`
	Projects       []wrappedProject          `json:"projects" nullable:"false" doc:"The projects (instances by name) with the most work from the breakdown, at most 5."`
	Instances      int                       `json:"instances" doc:"How many projects worked in the breakdown's days."`
	Dispatch       wrappedDispatch           `json:"dispatch" doc:"What the issue dispatch did in the breakdown's days."`
}

// TransformSchema has the best month, weekday and day null without work:
// huma doesn't make a field of a type it names nullable.
func (wrappedBody) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	for _, name := range []string{"best_month", "best_weekday", "busiest_day"} {
		if field := s.Properties[name]; field != nil && field.Ref != "" {
			s.Properties[name] = &huma.Schema{Description: field.Description, AnyOf: []*huma.Schema{{Ref: field.Ref}, {Type: "null"}}}
		}
	}
	return s
}

// wrappedStreak is a run of days with work.
type wrappedStreak struct {
	Days int    `json:"days" doc:"How many days in a row; 0 for none."`
	From string `json:"from" doc:"Its first day, as YYYY-MM-DD; empty for none."`
	To   string `json:"to" doc:"Its last day, as YYYY-MM-DD; empty for none."`
}

// wrappedBestMonth is the month with the most work.
type wrappedBestMonth struct {
	Month       int   `json:"month" minimum:"1" maximum:"12" doc:"The month, 1 for January."`
	WorkSeconds int64 `json:"work_seconds" doc:"Its work."`
}

// wrappedBestWeekday is the day of the week with the most work.
type wrappedBestWeekday struct {
	Weekday     int   `json:"weekday" minimum:"0" maximum:"6" doc:"The day of the week, 0 for Sunday."`
	WorkSeconds int64 `json:"work_seconds" doc:"Its work."`
}

// wrappedDay is a day's work.
type wrappedDay struct {
	Date        string `json:"date" doc:"The day, as YYYY-MM-DD."`
	WorkSeconds int64  `json:"work_seconds" doc:"Its work."`
}

// wrappedMonth is a month's totals.
type wrappedMonth struct {
	WorkSeconds int64   `json:"work_seconds" doc:"Its work."`
	USD         float64 `json:"usd" doc:"Its spend."`
}

// wrappedWeekday is a day of the week's work over the year.
type wrappedWeekday struct {
	WorkSeconds int64 `json:"work_seconds" doc:"Its work."`
}

// wrappedAgent is an agent type's year.
type wrappedAgent struct {
	Agent       string  `json:"agent" doc:"The agent type: claude, codex, pi, agy, custom, or other for one the hub doesn't know."`
	WorkSeconds int64   `json:"work_seconds" doc:"Its instances' work."`
	USD         float64 `json:"usd" doc:"Its instances' spend."`
}

// wrappedProject is a project's year.
type wrappedProject struct {
	Name        string  `json:"name" doc:"The instances' name, or the ID of one without."`
	WorkSeconds int64   `json:"work_seconds" doc:"Its work."`
	USD         float64 `json:"usd" doc:"Its spend."`
}

// wrappedDispatch is what the issue dispatch did.
type wrappedDispatch struct {
	Issues       int64 `json:"issues" doc:"The jobs that started work on an issue (each round once)."`
	PullRequests int64 `json:"pull_requests" doc:"The pull requests the jobs opened."`
	Merged       int64 `json:"merged" doc:"The jobs that ended done with a pull request: a pull request closed, which the hub can't tell from merged, or a job stopped from the hub."`
}

// activityRow is a breakdown key's figures over the days counted.
type activityRow struct {
	work  int64
	usd   float64
	count int64
}

// wrappedInput is what summarizeYear sums up.
type wrappedInput struct {
	year     int
	timeZone string
	// today is the day it is in the time zone, as YYYY-MM-DD.
	today string
	// since and bySince are the first days of the activity and of the
	// breakdown ("" before it began).
	since, bySince string
	// days are the totals of the days counted, every one, in order.
	days []activityDay
	// by is the breakdown's sums over the days counted, by key.
	by map[string]activityRow
}

// summarizeYear is the year in review of in.
func summarizeYear(in wrappedInput) wrappedBody {
	body := wrappedBody{
		Year: in.year, TimeZone: in.timeZone, Since: in.since, BreakdownSince: in.bySince,
		Months: make([]wrappedMonth, 12), Weekdays: make([]wrappedWeekday, 7), Days: make([]wrappedDay, len(in.days)),
		Agents: []wrappedAgent{}, Projects: []wrappedProject{},
	}
	if n := len(in.days); n > 0 {
		body.From, body.To = in.days[0].Date, in.days[n-1].Date
	}
	run := wrappedStreak{}
	for n, day := range in.days {
		body.Days[n] = wrappedDay{Date: day.Date, WorkSeconds: day.WorkSeconds}
		body.WorkSeconds += day.WorkSeconds
		body.USD += day.USD
		body.Tokens.Input += day.Tokens.Input
		body.Tokens.Output += day.Tokens.Output
		body.Tokens.CacheWrite += day.Tokens.CacheWrite
		body.Tokens.CacheRead += day.Tokens.CacheRead
		body.Tokens.Total += day.Tokens.Total
		date, err := time.Parse(time.DateOnly, day.Date)
		if err != nil {
			continue
		}
		month := &body.Months[date.Month()-1]
		month.WorkSeconds += day.WorkSeconds
		month.USD += day.USD
		body.Weekdays[date.Weekday()].WorkSeconds += day.WorkSeconds
		if day.WorkSeconds <= 0 {
			run = wrappedStreak{}
			continue
		}
		body.ActiveDays++
		if run.Days == 0 {
			run.From = day.Date
		}
		run.Days++
		run.To = day.Date
		if run.Days > body.LongestStreak.Days {
			body.LongestStreak = run
		}
		if body.BusiestDay == nil || day.WorkSeconds > body.BusiestDay.WorkSeconds {
			body.BusiestDay = &wrappedDay{Date: day.Date, WorkSeconds: day.WorkSeconds}
		}
	}
	body.CurrentStreak = currentStreak(in.days, in.today)
	for n, month := range body.Months {
		body.Months[n].USD = roundUSD(month.USD)
		if month.WorkSeconds > 0 && (body.BestMonth == nil || month.WorkSeconds > body.BestMonth.WorkSeconds) {
			body.BestMonth = &wrappedBestMonth{Month: n + 1, WorkSeconds: month.WorkSeconds}
		}
	}
	for n, weekday := range body.Weekdays {
		if weekday.WorkSeconds > 0 && (body.BestWeekday == nil || weekday.WorkSeconds > body.BestWeekday.WorkSeconds) {
			body.BestWeekday = &wrappedBestWeekday{Weekday: n, WorkSeconds: weekday.WorkSeconds}
		}
	}
	body.USD = roundUSD(body.USD)

	for key, sum := range in.by {
		switch {
		case key == byIssues:
			body.Dispatch.Issues += sum.count
		case key == byPullRequests:
			body.Dispatch.PullRequests += sum.count
		case key == byMerged:
			body.Dispatch.Merged += sum.count
		case sum.work <= 0 && sum.usd <= 0:
		case strings.HasPrefix(key, "agent/"):
			body.Agents = append(body.Agents, wrappedAgent{Agent: strings.TrimPrefix(key, "agent/"), WorkSeconds: sum.work, USD: roundUSD(sum.usd)})
		case strings.HasPrefix(key, "project/"):
			body.Projects = append(body.Projects, wrappedProject{Name: strings.TrimPrefix(key, "project/"), WorkSeconds: sum.work, USD: roundUSD(sum.usd)})
			if sum.work > 0 {
				body.Instances++
			}
		}
	}
	slices.SortFunc(body.Agents, func(a, b wrappedAgent) int {
		return cmp.Or(cmp.Compare(b.WorkSeconds, a.WorkSeconds), cmp.Compare(b.USD, a.USD), strings.Compare(a.Agent, b.Agent))
	})
	slices.SortFunc(body.Projects, func(a, b wrappedProject) int {
		return cmp.Or(cmp.Compare(b.WorkSeconds, a.WorkSeconds), cmp.Compare(b.USD, a.USD), strings.Compare(a.Name, b.Name))
	})
	if len(body.Projects) > wrappedProjects {
		body.Projects = body.Projects[:wrappedProjects]
	}
	return body
}

// currentStreak is the days with work in a row up to today, the last of
// days, or up to yesterday while today has none; 0 when days don't end
// today.
func currentStreak(days []activityDay, today string) int {
	last := len(days) - 1
	if last < 0 || days[last].Date != today {
		return 0
	}
	if days[last].WorkSeconds <= 0 {
		last--
	}
	streak := 0
	for n := last; n >= 0 && days[n].WorkSeconds > 0; n-- {
		streak++
	}
	return streak
}

// roundUSD rounds usd to a millionth, as GET /api/activity does.
func roundUSD(usd float64) float64 {
	return math.Round(usd*1e6) / 1e6
}

// wrapped is the year in review of year in loc at now, with the spans of
// work going on (working). Its days are those of January 1st to December
// 31st or today, from the first the hub kept.
func (a *Activity) wrapped(loc *time.Location, year int, now time.Time, working map[string]usage.Working) (wrappedBody, error) {
	local := now.In(loc)
	today := local.Format(time.DateOnly)
	last := time.Date(year, time.December, 31, 0, 0, 0, 0, loc)
	if year == local.Year() {
		last = time.Date(year, local.Month(), local.Day(), 0, 0, 0, 0, loc)
	}
	n := 0
	if last.Year() == year {
		n = last.YearDay()
	}
	days, earliest, err := a.totals(loc, time.Date(year, time.January, 1, 0, 0, 0, 0, loc), n, now, working)
	if err != nil {
		return wrappedBody{}, err
	}
	since := earliest.In(loc).Format(time.DateOnly)
	first := slices.IndexFunc(days, func(d activityDay) bool { return d.Date >= since })
	if first < 0 {
		first = len(days)
	}
	days = days[first:]
	in := wrappedInput{year: year, timeZone: loc.String(), today: today, since: since, days: days, by: map[string]activityRow{}}
	from, to := "", ""
	if len(days) > 0 {
		from, to = days[0].Date, days[len(days)-1].Date
	}
	// With no day counted, only when the breakdown began.
	sums, bySince, err := a.usage.Breakdown(loc, from, to, now, working)
	if err != nil {
		return wrappedBody{}, err
	}
	in.bySince = bySince
	if len(days) > 0 {
		for key, s := range sums {
			in.by[key] = activityRow{work: s.WorkSeconds, usd: s.USD}
		}
		for key, count := range a.Counts.sums(loc, from, to) {
			in.by[key] = activityRow{count: count}
		}
	}
	return summarizeYear(in), nil
}

// getWrapped answers GET /api/wrapped: the year in review of ?year= (the
// current one by default, none later) in the time zone ?tz= names
// (timeZone).
func (a *Activity) getWrapped(w http.ResponseWriter, r *http.Request, ongoing usage.Ongoing) {
	query := r.URL.Query()
	loc, ok := timeZone(w, query)
	if !ok {
		return
	}
	now, working := ongoing()
	year := now.In(loc).Year()
	if given := query.Get("year"); given != "" {
		n, err := strconv.Atoi(given)
		if err != nil || n < wrappedFirstYear || n > year {
			jsonapi.WriteStatus(w, http.StatusBadRequest, fmt.Sprintf("year must be from %d to %d", wrappedFirstYear, year))
			return
		}
		year = n
	}
	body, err := a.wrapped(loc, year, now, working)
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusInternalServerError, fmt.Sprintf("read the usage history: %v", err))
		return
	}
	jsonapi.Write(w, http.StatusOK, body)
}
