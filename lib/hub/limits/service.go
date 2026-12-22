package limits

import (
	"cmp"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/jsonapi"
)

// WireTypes are the bodies of the limits' routes, for the hub's schema.
var WireTypes = []reflect.Type{
	reflect.TypeFor[accountLimitsBody](),
	reflect.TypeFor[accountLimitHistory](),
}

const (
	// defaultHistoryDays is how many days of samples the history answers
	// unless asked for another number; maxHistoryDays the most.
	defaultHistoryDays = 14
	maxHistoryDays     = 30
)

// accountLimitsBody is GET /api/accounts/limits.
type accountLimitsBody struct {
	Accounts []accountLimits `json:"accounts" nullable:"false" doc:"The subscription accounts the instances run on, closest to a limit first; those without a sample for a day (stale) last."`
}

// accountLimits is an account and its windows now.
type accountLimits struct {
	ID string `json:"id" doc:"The account's ID, as the instances' summaries have it (usage.account.id): the same on every machine."`
	Identity
	Names      []string             `json:"names" nullable:"false" doc:"The Tendyard accounts (agentapi account) it runs as on the machines, such as default or work; empty for an agent without accounts."`
	Instances  []accountLimitUser   `json:"instances" nullable:"false" doc:"The instances that last reported it, by machine and name."`
	Machines   []string             `json:"machines" nullable:"false" doc:"The machines those instances run on, by name."`
	LastSeen   *time.Time           `json:"last_seen,omitempty" doc:"When a connected instance last reported the account."`
	ObservedAt *time.Time           `json:"observed_at,omitempty" doc:"When an instance last reported any of its windows: its latest sample."`
	Stale      bool                 `json:"stale" doc:"No instance reported its windows for a day: they may be out of date."`
	Windows    []accountLimitWindow `json:"windows" nullable:"false" doc:"Its usage limits now, the fullest first."`
}

// accountLimitUser is an instance that runs on an account.
type accountLimitUser struct {
	ID        string    `json:"id" doc:"The instance's ID."`
	Name      string    `json:"name,omitempty" doc:"The instance's name."`
	Hostname  string    `json:"hostname,omitempty" doc:"The machine it runs on."`
	Account   string    `json:"account,omitempty" doc:"The Tendyard account it runs as there."`
	Connected bool      `json:"connected" doc:"The hub follows it now."`
	LastSeen  time.Time `json:"last_seen" doc:"When the hub last heard from it on this account."`
}

// accountLimitWindow is one of an account's usage limits now.
type accountLimitWindow struct {
	ID            string     `json:"id" doc:"Which limit, as the agent names it (RateLimit.id of the instances' summaries)."`
	Label         string     `json:"label" doc:"Name to show, e.g. 5-hour limit."`
	UsedPercent   *float64   `json:"used_percent,omitempty" doc:"How much of it is used, from 0 to 100, as last reported; missing when the agent doesn't say."`
	ResetsAt      *time.Time `json:"resets_at,omitempty" doc:"When it resets."`
	WindowSeconds int        `json:"window_seconds,omitempty" doc:"How long the window is: it started this long before resets_at. Missing when no instance said."`
	Status        string     `json:"status,omitempty" doc:"allowed, allowed_warning or rejected, for agents that say (Claude Code, Antigravity CLI)."`
	Reset         bool       `json:"reset" doc:"It reset since it was reported (resets_at passed): nothing of the new window is used yet, as far as the hub knows."`
	ObservedAt    time.Time  `json:"observed_at" doc:"When an instance last reported it."`
}

// accountLimitHistory is GET /api/accounts/limits/{id}.
type accountLimitHistory struct {
	ID      string                      `json:"id" doc:"The account's ID."`
	Days    int                         `json:"days" doc:"How many days back the samples go."`
	Windows []accountLimitWindowHistory `json:"windows" nullable:"false" doc:"Each window's samples, in the order GET /api/accounts/limits has the windows."`
}

// accountLimitWindowHistory is a window's samples.
type accountLimitWindowHistory struct {
	ID      string              `json:"id" doc:"Which limit."`
	Label   string              `json:"label" doc:"Name to show."`
	Samples []accountLimitPoint `json:"samples" nullable:"false" doc:"Its samples, the oldest first: one when its value changed, at most one every 10 minutes (the latest of them), and the last before the days asked for, where the line starts."`
}

// accountLimitPoint is a sample of a window.
type accountLimitPoint struct {
	ObservedAt  time.Time  `json:"observed_at" doc:"When the hub took it."`
	UsedPercent *float64   `json:"used_percent,omitempty" doc:"How much was used, from 0 to 100."`
	ResetsAt    *time.Time `json:"resets_at,omitempty" doc:"When that window reset: after it, until the next sample, nothing was used."`
	Status      string     `json:"status,omitempty" doc:"allowed, allowed_warning or rejected."`
}

// Mount adds the limits' routes for signed-in browsers, at the hub's
// clock now.
func (l *Limits) Mount(r chi.Router, now func() time.Time) {
	r.Get("/api/accounts/limits", func(w http.ResponseWriter, _ *http.Request) {
		jsonapi.Write(w, http.StatusOK, l.Current(now()))
	})
	r.Get("/api/accounts/limits/{id}", func(w http.ResponseWriter, r *http.Request) {
		days := defaultHistoryDays
		if given := r.URL.Query().Get("days"); given != "" {
			n, err := strconv.Atoi(given)
			if err != nil || n < 1 || n > maxHistoryDays {
				jsonapi.WriteStatus(w, http.StatusBadRequest, fmt.Sprintf("days must be from 1 to %d", maxHistoryDays))
				return
			}
			days = n
		}
		history, ok := l.History(chi.URLParam(r, "id"), days, now())
		if !ok {
			jsonapi.WriteStatus(w, http.StatusNotFound, "the hub has no such account")
			return
		}
		jsonapi.Write(w, http.StatusOK, history)
	})
}

// effective is how much of the window is used as of now: nothing once it
// reset.
func (w *window) effective(now time.Time) (used float64, reset bool) {
	if w.current.resetsAt != nil && !now.Before(*w.current.resetsAt) {
		return 0, true
	}
	if w.current.status == agentstate.RateLimitRejected && w.current.used == nil {
		return 100, false
	}
	return w.current.usedOr(0), false
}

// Current is every account's windows as of now.
func (l *Limits) Current(now time.Time) accountLimitsBody {
	l.mu.Lock()
	defer l.mu.Unlock()
	body := accountLimitsBody{Accounts: []accountLimits{}}
	fullest := map[string]float64{}
	for _, a := range l.accounts {
		out := accountLimits{ID: a.id, Identity: a.identity, Names: []string{}, Instances: []accountLimitUser{}, Machines: []string{}, Windows: []accountLimitWindow{}}
		if !a.seen.IsZero() {
			seen := a.seen
			out.LastSeen = &seen
		}
		if observed := a.lastObserved(); !observed.IsZero() {
			out.ObservedAt = &observed
			out.Stale = now.Sub(observed) > staleAfter
		} else {
			out.Stale = true
		}
		for _, u := range a.users {
			out.Instances = append(out.Instances, accountLimitUser{ID: u.ID, Name: u.Name, Hostname: u.Hostname, Account: u.Account, Connected: u.connected, LastSeen: u.Seen})
			if u.Account != "" && !slices.Contains(out.Names, u.Account) {
				out.Names = append(out.Names, u.Account)
			}
			if host := strings.TrimSpace(u.Hostname); host != "" && !slices.Contains(out.Machines, host) {
				out.Machines = append(out.Machines, host)
			}
		}
		slices.SortFunc(out.Instances, func(x, y accountLimitUser) int {
			return cmp.Or(strings.Compare(x.Hostname, y.Hostname), strings.Compare(x.Name, y.Name), strings.Compare(x.ID, y.ID))
		})
		slices.Sort(out.Names)
		slices.Sort(out.Machines)
		used := map[string]float64{}
		for _, w := range a.windows {
			if w.observed.IsZero() {
				// Only samples, of a window no instance reported since the
				// hub started; its record has no value.
				continue
			}
			u, reset := w.effective(now)
			used[w.id] = u
			fullest[a.id] = max(fullest[a.id], u)
			out.Windows = append(out.Windows, accountLimitWindow{
				ID: w.id, Label: w.label, UsedPercent: w.current.used, ResetsAt: w.current.resetsAt, WindowSeconds: w.seconds, Status: w.current.status,
				Reset: reset, ObservedAt: w.observed,
			})
		}
		slices.SortFunc(out.Windows, func(x, y accountLimitWindow) int {
			return cmp.Or(cmp.Compare(used[y.ID], used[x.ID]), strings.Compare(x.ID, y.ID))
		})
		body.Accounts = append(body.Accounts, out)
	}
	slices.SortFunc(body.Accounts, func(x, y accountLimits) int {
		if x.Stale != y.Stale {
			if x.Stale {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(fullest[y.ID], fullest[x.ID]), strings.Compare(x.Label, y.Label), strings.Compare(x.ID, y.ID))
	})
	return body
}

// History is the samples of the account id's windows over the last days
// as of now, with the one before them; false for an account the hub
// doesn't have.
func (l *Limits) History(id string, days int, now time.Time) (accountLimitHistory, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.accounts[id]
	if a == nil {
		return accountLimitHistory{}, false
	}
	from := now.Add(-time.Duration(days) * 24 * time.Hour)
	body := accountLimitHistory{ID: id, Days: days, Windows: []accountLimitWindowHistory{}}
	used := map[string]float64{}
	for _, w := range a.windows {
		u, _ := w.effective(now)
		used[w.id] = u
		history := accountLimitWindowHistory{ID: w.id, Label: w.label, Samples: []accountLimitPoint{}}
		first := 0
		for first < len(w.samples) && w.samples[first].observed.Before(from) {
			first++
		}
		// The sample before them, where the line starts.
		first = max(first-1, 0)
		for _, s := range w.samples[first:] {
			history.Samples = append(history.Samples, accountLimitPoint{ObservedAt: s.observed, UsedPercent: s.used, ResetsAt: s.resetsAt, Status: s.status})
		}
		body.Windows = append(body.Windows, history)
	}
	slices.SortFunc(body.Windows, func(x, y accountLimitWindowHistory) int {
		return cmp.Or(cmp.Compare(used[y.ID], used[x.ID]), strings.Compare(x.ID, y.ID))
	})
	return body, true
}
