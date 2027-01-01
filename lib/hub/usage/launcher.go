package usage

import (
	"cmp"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// A machine's reporter reports what every session of Claude Code, Codex
// and Pi on its machine spent, by spend scope (lib/hostapi's usage
// report): the scopes of Tendyard instances, whose hours replace the same
// rows, and those without one, sessions run outside Tendyard.

const (
	// machineFresh is how long a reporter's figures of a scope count in
	// the machines' figures: a reporter reports every few minutes.
	machineFresh = 15 * time.Minute
	// maxMachines bounds the machines the hub keeps reports of.
	maxMachines = 1000
	// maxNameLength bounds a directory's name a reporter reports.
	maxNameLength = 255
	// launcherHours are the hours a report lists, the one under way
	// included.
	launcherHours = hostapi.UsageHours
)

// launcherAgents are the agents a reporter reports the sessions of.
var launcherAgents = []string{string(instanceapi.AgentTypeClaude), string(instanceapi.AgentTypeCodex), string(instanceapi.AgentTypePi)}

// machineInfo is what the hub keeps of a machine whose reporter reports:
// when it last did (kept), and its scopes' figures (not).
type machineInfo struct {
	reported int64
	scopes   map[string]machineScope
}

// machineScope is a scope's figures in a reporter's latest report.
type machineScope struct {
	agent, name string
	day, week   figures
	reported    int64
}

// Live reports whether a connected Tendyard instance reports a scope's
// hours itself: then the reporter's hours of it don't replace them.
type Live func(scope string) bool

// Report takes a report of the reporter of machine at now, which the
// machine's key signed: the scopes it claims for another machine are
// refused, and those the hub has no days of before its own hours are
// asked for (Backfill).
func (u *Usage) Report(machine string, scopes []hostapi.UsageScope, live Live, now time.Time) hostapi.UsageReportResponse {
	resp := hostapi.UsageReportResponse{Backfill: []hostapi.UsageBackfill{}, Refused: []string{}}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.maintainLocked(now)
	m, ok := u.machines[machine]
	if !ok {
		if len(u.machines) >= maxMachines {
			return resp
		}
		m = &machineInfo{}
		u.machines[machine] = m
	}
	if m.scopes == nil {
		m.scopes = map[string]machineScope{}
	}
	m.reported = now.Unix()
	for scope, s := range m.scopes {
		if now.Unix()-s.reported > int64(machineFresh/time.Second) {
			delete(m.scopes, scope)
		}
	}
	u.dirtyMachines[machine] = struct{}{}
	u.changedLocked()
	hourNow := now.Unix() - now.Unix()%3600
	for _, r := range scopes {
		name := directoryName(r.Directory)
		if r.Scope == "" || len(r.Scope) > 128 || !slices.Contains(launcherAgents, r.Agent) {
			continue
		}
		sc, ok := u.scopes[r.Scope]
		if ok && sc.machine != machine {
			resp.Refused = append(resp.Refused, r.Scope)
			continue
		}
		if !ok {
			if len(u.scopes) >= maxScopes {
				continue
			}
			sc = &scopeInfo{
				source: sourceLauncher, machine: machine, agent: r.Agent, name: name,
				recordedFrom: hourNow - (launcherHours-1)*3600, updated: now.Unix(),
			}
			u.scopes[r.Scope] = sc
			u.dirtyScopes[r.Scope] = struct{}{}
		} else if sc.instanceID == "" && (sc.name != name || sc.agent != r.Agent) {
			sc.name, sc.agent, sc.updated = name, r.Agent, now.Unix()
			u.dirtyScopes[r.Scope] = struct{}{}
		}
		m.scopes[r.Scope] = machineScope{
			agent: r.Agent, name: name, reported: now.Unix(),
			day:  figuresOf(r.DayUSD, r.DayTokens),
			week: figuresOf(r.WeekUSD, r.WeekTokens),
		}
		if !live(r.Scope) {
			u.setHoursLocked(r.Scope, sc, sourceLauncher, r.Hours, now)
			u.hearLocked(r.Scope, sc, hourNow-(launcherHours-1)*3600, now)
		}
		switch {
		case !sc.backfilled && r.Days != nil && r.DaysFrom == nil:
			u.keepDaysLocked(r.Scope, sc, r.Days)
		case !sc.backfilled:
			resp.Backfill = append(resp.Backfill, hostapi.UsageBackfill{Scope: r.Scope, Before: time.Unix(sc.recordedFrom, 0).UTC()})
		case len(sc.gaps) > 0 && r.Days != nil:
			// The days of the gap asked for: those of the window when the
			// reporter says it counted from its start, else the whole days
			// in it (a reporter before 6.2 counts every call of the day).
			g := sc.gaps[0]
			exact := r.DaysFrom != nil && r.DaysFrom.Unix() == g.From
			if u.keepGapLocked(r.Scope, g, r.Days, exact) {
				u.logger.Debug("Kept a launcher's usage of the hours the hub missed", "machine", machine, "scope", r.Scope, "days", len(r.Days))
			}
		case len(sc.gaps) > 0:
			from := time.Unix(sc.gaps[0].From, 0).UTC()
			resp.Backfill = append(resp.Backfill, hostapi.UsageBackfill{Scope: r.Scope, From: &from, Before: time.Unix(sc.gaps[0].Before, 0).UTC()})
		}
	}
	return resp
}

// directoryName is the name of a directory a reporter reports: its last
// element alone, however it came.
func directoryName(dir string) string {
	name := filepath.Base(strings.ReplaceAll(strings.TrimSpace(dir), `\`, "/"))
	if name == "." || name == "/" {
		name = ""
	}
	if len(name) > maxNameLength {
		name = name[:maxNameLength]
	}
	return strings.ToValidUTF8(name, "")
}

// setHoursLocked sets what scope spent in each of hours, reported by
// source at now, as SetSpend does: an hour no report may list any more,
// too far ahead, or before the hub's record of the scope, stays as it is.
// Caller holds u.mu.
func (u *Usage) setHoursLocked(scope string, sc *scopeInfo, source string, hours []instanceapi.SummaryHour, now time.Time) {
	from, to := now.Unix()-recentHours*3600, now.Unix()+aheadHours*3600
	for _, h := range hours {
		at := h.Hour.Unix()
		at -= at % 3600
		if at < from || at > to || at < sc.recordedFrom {
			continue
		}
		splits := map[split]figures{}
		if len(h.Models) == 0 {
			splits[split{}] = figuresOf(h.USD, h.Tokens)
		}
		for _, m := range h.Models {
			f := splits[split{m.Provider, m.Model}]
			f.add(figuresOf(m.USD, m.Tokens))
			splits[split{m.Provider, m.Model}] = f
		}
		u.hours[scopeHour{scope, at}] = hourRows{source: source, splits: splits}
		u.changedLocked()
	}
}

// keepDaysLocked keeps the days a reporter read of scope before the hub's
// own hours, as an instance's backfill. Caller holds u.mu.
func (u *Usage) keepDaysLocked(scope string, sc *scopeInfo, days []instanceapi.SpendHistoryDay) {
	last := time.Unix(sc.recordedFrom, 0).UTC().Format(time.DateOnly)
	kept := slices.DeleteFunc(slices.Clone(days), func(d instanceapi.SpendHistoryDay) bool { return d.Date > last })
	sc.backfilled = true
	u.backfills[scope] = kept
	u.dirtyScopes[scope] = struct{}{}
	u.changedLocked()
	u.logger.Info("Kept a launcher's usage from before the hub recorded it", "machine", sc.machine, "scope", scope, "days", len(kept))
}

// Reported is when machine's reporter last reported its usage; zero for
// never.
func (u *Usage) Reported(machine string) time.Time {
	u.mu.Lock()
	defer u.mu.Unlock()
	if m, ok := u.machines[machine]; ok && m.reported > 0 {
		return time.Unix(m.reported, 0).UTC()
	}
	return time.Time{}
}

// MachineUsage is what the reporter of a machine reported: every scope
// of the machine with spend in the last 7 days, Tendyard's or not.
type MachineUsage struct {
	Machine    string              `json:"machine" doc:"The machine."`
	ReportedAt time.Time           `json:"reported_at" doc:"When its usage reporter last reported."`
	Scopes     []MachineUsageScope `json:"scopes" nullable:"false" doc:"Its scopes with spend or tokens in the last 7 days, from its reports of the last 15 minutes."`
}

// MachineUsageScope is a scope's figures as its machine's reporter last
// reported them.
type MachineUsageScope struct {
	Scope      string                    `json:"scope" doc:"The scope, as the summaries' spend has it."`
	Agent      string                    `json:"agent" doc:"The agent: claude, codex or pi."`
	Directory  string                    `json:"directory" doc:"The working directory's name."`
	Outside    bool                      `json:"outside" doc:"No Tendyard instance ever reported the scope: sessions run outside Tendyard."`
	DayUSD     float64                   `json:"day_usd" doc:"API-equivalent cost in USD of the last 24 hours."`
	WeekUSD    float64                   `json:"week_usd" doc:"API-equivalent cost in USD of the last 7 days."`
	DayTokens  instanceapi.SummaryTokens `json:"day_tokens" doc:"The tokens of the last 24 hours."`
	WeekTokens instanceapi.SummaryTokens `json:"week_tokens" doc:"The tokens of the last 7 days."`
}

// machineUsageBody is GET /api/usage/machines.
type machineUsageBody struct {
	Machines []MachineUsage `json:"machines" nullable:"false" doc:"The machines whose usage reporter reports their usage, by name."`
}

// Machines lists what the machines' reporters last reported, at now.
func (u *Usage) Machines(now time.Time) []MachineUsage {
	u.mu.Lock()
	defer u.mu.Unlock()
	list := []MachineUsage{}
	for name, m := range u.machines {
		if m.reported == 0 {
			continue
		}
		mu := MachineUsage{Machine: name, ReportedAt: time.Unix(m.reported, 0).UTC(), Scopes: []MachineUsageScope{}}
		for scope, s := range m.scopes {
			if now.Unix()-s.reported > int64(machineFresh/time.Second) || (s.week.usd <= 0 && s.week.total() <= 0) {
				continue
			}
			outside := true
			if sc, ok := u.scopes[scope]; ok && sc.instanceID != "" {
				outside = false
			}
			mu.Scopes = append(mu.Scopes, MachineUsageScope{
				Scope: scope, Agent: s.agent, Directory: s.name, Outside: outside,
				DayUSD: s.day.usd, WeekUSD: s.week.usd, DayTokens: s.day.tokens(), WeekTokens: s.week.tokens(),
			})
		}
		slices.SortFunc(mu.Scopes, func(a, b MachineUsageScope) int { return cmp.Compare(a.Scope, b.Scope) })
		list = append(list, mu)
	}
	slices.SortFunc(list, func(a, b MachineUsage) int { return cmp.Compare(a.Machine, b.Machine) })
	return list
}

// total is how many tokens f counts.
func (f figures) total() int64 { return f.input + f.output + f.cacheWrite + f.cacheRead }

// tokens are f's tokens as a summary has them.
func (f figures) tokens() instanceapi.SummaryTokens {
	t := instanceapi.SummaryTokens{Input: int(f.input), Output: int(f.output), CacheWrite: int(f.cacheWrite), CacheRead: int(f.cacheRead)}
	t.Total = t.Input + t.Output + t.CacheWrite + t.CacheRead
	return t
}

// getMachines answers GET /api/usage/machines.
func (u *Usage) getMachines(w http.ResponseWriter, now time.Time) {
	jsonapi.Write(w, http.StatusOK, machineUsageBody{Machines: u.Machines(now)})
}
