package activity

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	_ "time/tzdata"

	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// The activity: what the agents did each day, for the page's heatmap (GET
// /api/activity), from the usage history (lib/hub/usage): each day's work
// and spend in the time zone asked for, each hour in the day it starts in.

const (
	// maxActivityDays is the most days GET /api/activity answers: 53 weeks.
	maxActivityDays = 371
)

// activityBody is GET /api/activity: the totals of each day of the last
// days in the time zone asked for, the earliest first, and since, the
// first day the hub kept the activity, before which a day's zeros mean
// nothing.
type activityBody struct {
	Days     []activityDay `json:"days" nullable:"false"`
	Since    string        `json:"since" doc:"The first day the hub kept its activity, as YYYY-MM-DD in the time zone asked for: the days before it aren't counted."`
	TimeZone string        `json:"time_zone" doc:"The time zone of the days."`
}

// activityDay is a day's totals, as the hub saw them.
type activityDay struct {
	Date        string                    `json:"date" doc:"The day, as YYYY-MM-DD."`
	WorkSeconds int64                     `json:"work_seconds" doc:"How long the agents worked that day, as the hub saw it, each one's time added up."`
	USD         float64                   `json:"usd" doc:"What the agents' sessions spent that day, API-equivalent at list prices; each scope once, the sessions machines' usage reporters find outside Tendyard included. AgentAPIs before 4.2 don't count."`
	Tokens      instanceapi.SummaryTokens `json:"tokens" doc:"The tokens of the calls usd adds up."`
}

// days is the totals of the days days to now in loc, with the spans of
// work going on (working) up to now.
func (a *Activity) days(loc *time.Location, days int, now time.Time, working map[string]usage.Working) (activityBody, error) {
	year, month, day := now.In(loc).Date()
	first := time.Date(year, month, day-(days-1), 0, 0, 0, 0, loc)
	totals, since, err := a.totals(loc, first, days, now, working)
	return activityBody{Days: totals, Since: since.In(loc).Format(time.DateOnly), TimeZone: loc.String()}, err
}

// totals is the totals of the days days from the day of first in loc, as
// days has them, and since when the hub keeps them.
func (a *Activity) totals(loc *time.Location, first time.Time, days int, now time.Time, working map[string]usage.Working) ([]activityDay, time.Time, error) {
	figures, since, err := a.usage.Days(loc, first, days, now, working)
	if err != nil {
		return nil, since, err
	}
	list := make([]activityDay, len(figures))
	for n, f := range figures {
		list[n] = activityDay{Date: f.Date, WorkSeconds: f.WorkSeconds, USD: f.USD, Tokens: f.Tokens}
	}
	return list, since, nil
}

// timeZone is the time zone ?tz= names in query (an IANA name such as
// Asia/Taipei; UTC by default); it answers 400 for one it doesn't take.
func timeZone(w http.ResponseWriter, query url.Values) (*time.Location, bool) {
	tz := query.Get("tz")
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

// getActivity answers GET /api/activity: the totals of each day of the
// last days (?days=, maxActivityDays by default and at most) in the time
// zone ?tz= names (timeZone).
func (a *Activity) getActivity(w http.ResponseWriter, r *http.Request, ongoing usage.Ongoing) {
	query := r.URL.Query()
	loc, ok := timeZone(w, query)
	if !ok {
		return
	}
	days := maxActivityDays
	if given := query.Get("days"); given != "" {
		n, err := strconv.Atoi(given)
		if err != nil || n < 1 || n > maxActivityDays {
			jsonapi.WriteStatus(w, http.StatusBadRequest, fmt.Sprintf("days must be from 1 to %d", maxActivityDays))
			return
		}
		days = n
	}
	now, working := ongoing()
	body, err := a.days(loc, days, now, working)
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusInternalServerError, fmt.Sprintf("read the usage history: %v", err))
		return
	}
	jsonapi.Write(w, http.StatusOK, body)
}
