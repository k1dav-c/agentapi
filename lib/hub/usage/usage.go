package usage

import (
	"log/slog"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

const (
	// hourlyDays is how long the hub keeps hours apart: whole UTC days
	// older than it fold into days. A year and a day, so the Activity
	// card and the year in review put each hour in its day in any time
	// zone.
	hourlyDays = 367
	// keepDays is how long the hub keeps days: two years, so last year is
	// whole all through this one.
	keepDays = 731
	// recentHours is how long a scope's hour may still change: past it, no
	// summary lists it any more.
	recentHours = 48
	// aheadHours is how far ahead of the hub's clock an hour a summary
	// lists may be (a machine whose clock runs fast).
	aheadHours = 2
	// maxScopes and maxInstances bound what the hub keeps apart; past
	// them, a new one isn't recorded.
	maxScopes    = 5000
	maxInstances = 5000
	// persistInterval is how long the hub gathers changes before it writes
	// them.
	persistInterval = time.Second
	// The sources of rows.
	sourceInstance = "instance"
	sourceBackfill = "backfill"
	sourceLauncher = "launcher"
	sourceGap      = "gap"
	// sourceImport is the activity ledger's hours, which 6.1 kept beside
	// the history (the lib/hubdb migration that retired the ledger): under the scope importScope
	// and the instance importInstance, counted each UTC day only for what
	// the history's own rows don't have (read.go).
	sourceImport   = "activity-import"
	importScope    = ""
	importInstance = ""
	// summaryHours are the hours a summary lists, the one under way
	// included.
	summaryHours = 25
	// maxGaps bounds the windows the hub keeps of a scope to fill.
	maxGaps = 10
	// metaStarted is when the hub began keeping its activity: the Activity
	// card's days before it (and before any row) aren't counted.
	metaStarted = "activity_started"
	// metaBySince is when the ledger began its breakdown by agent and
	// project (usage_import_by).
	metaBySince = "activity_by_since"
)

// Subject is the instance a summary or a span of work is of, as the
// history splits it.
type Subject struct {
	ID       string
	ServerID string
	Name     string
	Machine  string
	Group    string
	Agent    instanceapi.AgentType
	// Version is the instance's Tendyard version: an instance too old to
	// read its days is asked again once it changes.
	Version string
}

// split is a provider's model; both empty for an hour an instance didn't
// split.
type split struct {
	provider, model string
}

// figures is what was spent: the cost and the tokens (Total unused).
type figures struct {
	usd                                  float64
	input, output, cacheWrite, cacheRead int64
}

func (f *figures) add(o figures) {
	f.usd += o.usd
	f.input += o.input
	f.output += o.output
	f.cacheWrite += o.cacheWrite
	f.cacheRead += o.cacheRead
}

func figuresOf(usd float64, t instanceapi.SummaryTokens) figures {
	return figures{usd: usd, input: int64(t.Input), output: int64(t.Output), cacheWrite: int64(t.CacheWrite), cacheRead: int64(t.CacheRead)}
}

// scopeInfo is what the hub keeps of a scope: who reported it last, and
// where its own record starts.
type scopeInfo struct {
	source     string
	instanceID string
	// serverID and version are the run and version of the instance that
	// last reported it, for the backfill's attempts; not kept.
	serverID, version           string
	machine, agent, name, group string
	// recordedFrom is the start (Unix seconds) of the first hour the hub
	// recorded from a summary; the backfill counts the calls before it.
	recordedFrom int64
	backfilled   bool
	updated      int64
	// heard is the start (Unix seconds) of the hour of the last report
	// whose hours the hub set; 0 for none since it began keeping it.
	heard int64
	// gaps are the windows of hours no report reached the hub with, to
	// fill from the logs.
	gaps []gap
}

// gap is a window of hours [from, before) (Unix seconds) the hub has no
// report of.
type gap struct {
	From   int64 `json:"from"`
	Before int64 `json:"before"`
}

// hearLocked notes that the hours of scope from covers on were set by a
// report at now: hours since the last report and before covers are a gap
// to fill. Caller holds u.mu.
func (u *Usage) hearLocked(scope string, sc *scopeInfo, covers int64, now time.Time) {
	hour := now.Unix() - now.Unix()%3600
	if hour <= sc.heard {
		return
	}
	if sc.heard > 0 && covers > sc.heard && len(sc.gaps) < maxGaps {
		sc.gaps = append(sc.gaps, gap{From: sc.heard, Before: covers})
		u.logger.Debug("The hub missed hours of a scope; it reads them from the logs", "scope", scope,
			"from", time.Unix(sc.heard, 0).UTC(), "before", time.Unix(covers, 0).UTC())
		defer u.wakeBackfill()
	}
	sc.heard = hour
	u.dirtyScopes[scope] = struct{}{}
	u.changedLocked()
}

// instanceInfo is what the hub keeps of an instance whose work it
// records.
type instanceInfo struct {
	machine, agent, name, group string
	// counted is the end (Unix seconds) of the work counted.
	counted int64
	updated int64
}

// hourRows are a scope's rows of an hour, and who reported them.
type hourRows struct {
	source string
	splits map[split]figures
}

// scopeHour is an hour of a scope.
type scopeHour struct {
	scope string
	at    int64
}

// instanceHour is an hour of an instance.
type instanceHour struct {
	id string
	at int64
}

// Usage is the hub's usage history.
type Usage struct {
	mu        sync.Mutex
	scopes    map[string]*scopeInfo
	instances map[string]*instanceInfo
	// hours are the hours to write: each replaces the scope's rows of the
	// hour.
	hours map[scopeHour]hourRows
	// work is the work to add, in seconds.
	work map[instanceHour]int64
	// backfills are the backfills to write, by scope.
	backfills map[string][]instanceapi.SpendHistoryDay
	// machines are the machines whose launcher reports, by name.
	machines map[string]*machineInfo
	// dirtyScopes, dirtyInstances and dirtyMachines are the rows to write
	// again.
	dirtyScopes, dirtyInstances, dirtyMachines map[string]struct{}
	// foldedAt is the hour (Unix seconds) the hours last folded in; fold
	// that they are to fold at the next write, as of now.
	foldedAt int64
	fold     bool
	foldNow  time.Time
	// now is the latest time the usage was told of.
	now time.Time
	// attempts are the backfills and gap fills tried since the hub
	// started, by scope.
	attempts map[string]attempt
	// gapFills are the gaps' days to write, by scope.
	gapFills map[string][]gapFill
	// tooOld are the instances too old to answer GET /spend/history, by
	// ID, and told how many the log last said.
	tooOld map[string]struct{}
	told   int
	wake   chan struct{}
	// started is when the hub began keeping its activity (metaStarted),
	// bySince when the ledger began its breakdown; zero for none.
	started, bySince time.Time

	db     *hubdb.DB
	marker *hubdb.Marker
	logger *slog.Logger
	// notify is told of a change the answers show (Notify).
	notify func()
}

// New returns the usage history kept in db (nil keeps none), at now.
func New(db *hubdb.DB, logger *slog.Logger, now time.Time) (*Usage, error) {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	u := &Usage{
		scopes: map[string]*scopeInfo{}, instances: map[string]*instanceInfo{},
		hours: map[scopeHour]hourRows{}, work: map[instanceHour]int64{},
		backfills: map[string][]instanceapi.SpendHistoryDay{}, dirtyScopes: map[string]struct{}{}, dirtyInstances: map[string]struct{}{},
		machines: map[string]*machineInfo{}, dirtyMachines: map[string]struct{}{},
		attempts: map[string]attempt{}, gapFills: map[string][]gapFill{}, tooOld: map[string]struct{}{},
		wake: make(chan struct{}, 1), db: db, logger: logger, started: now.UTC().Truncate(time.Second),
	}
	if db == nil {
		return u, nil
	}
	if err := u.read(db); err != nil {
		return nil, err
	}
	if err := u.readStarted(db, now); err != nil {
		return nil, err
	}
	u.marker = db.Register("the usage history", u, persistInterval)
	u.Maintain(now)
	return u, nil
}

// changedLocked has the database write what changed soon, and tells of
// the change. Caller holds u.mu.
func (u *Usage) changedLocked() {
	u.marker.Mark()
	if u.notify != nil {
		u.notify()
	}
}

// Notify has the usage call f after a change its answers show (not the
// hourly fold), under its lock: f must not block or call into the usage.
// Set it before the usage is used.
func (u *Usage) Notify(f func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.notify = f
}

// wakeBackfill has Run look for scopes to backfill.
func (u *Usage) wakeBackfill() {
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

// Maintain folds the hours at the next write once the hour changed since
// the last fold.
func (u *Usage) Maintain(now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.maintainLocked(now)
}

func (u *Usage) maintainLocked(now time.Time) {
	if now.After(u.now) {
		u.now = now
	}
	hour := now.Unix() - now.Unix()%3600
	if hour != u.foldedAt && u.db != nil {
		u.foldedAt, u.fold, u.foldNow = hour, true, now
		// The same figures, folded: nothing the answers show.
		u.marker.Mark()
	}
}

// agentOf is the agent type a subject runs, as the history keys it.
func agentOf(s Subject) string {
	return string(s.Agent)
}

// See notes what s is now: its name, machine and group, for the scopes it
// reports and its work.
func (u *Usage) See(s Subject, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if i, ok := u.instances[s.ID]; ok && (i.name != s.Name || i.machine != s.Machine || i.group != s.Group || i.agent != agentOf(s)) {
		i.name, i.machine, i.group, i.agent, i.updated = s.Name, s.Machine, s.Group, agentOf(s), now.Unix()
		u.dirtyInstances[s.ID] = struct{}{}
		u.changedLocked()
	}
	for scope, sc := range u.scopes {
		if sc.instanceID == s.ID && (sc.name != s.Name || sc.machine != s.Machine || sc.group != s.Group) {
			sc.name, sc.machine, sc.group, sc.updated = s.Name, s.Machine, s.Group, now.Unix()
			u.dirtyScopes[scope] = struct{}{}
			u.changedLocked()
		}
	}
}

// SetSpend sets what scope spent in each of hours, as a summary of s at
// now lists them: an hour no summary may list any more, or too far
// ahead, is left as it is.
func (u *Usage) SetSpend(scope string, s Subject, hours []instanceapi.SummaryHour, now time.Time) {
	if scope == "" || u.db == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.maintainLocked(now)
	sc, ok := u.scopes[scope]
	if !ok {
		if len(u.scopes) >= maxScopes {
			return
		}
		// The summary lists 25 hours, the one under way included.
		start := now.Unix() - now.Unix()%3600 - (summaryHours-1)*3600
		sc = &scopeInfo{source: sourceInstance, recordedFrom: start}
		u.scopes[scope] = sc
		defer u.wakeBackfill()
	}
	sc.version = s.Version
	if sc.instanceID != s.ID || sc.serverID != s.ServerID || sc.name != s.Name || sc.machine != s.Machine || sc.group != s.Group || sc.agent != agentOf(s) {
		sc.instanceID, sc.serverID, sc.name, sc.machine, sc.group, sc.agent = s.ID, s.ServerID, s.Name, s.Machine, s.Group, agentOf(s)
		sc.updated = now.Unix()
		u.dirtyScopes[scope] = struct{}{}
		u.changedLocked()
		if !sc.backfilled {
			defer u.wakeBackfill()
		}
	}
	u.hearLocked(scope, sc, now.Unix()-now.Unix()%3600-(summaryHours-1)*3600, now)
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
		u.hours[scopeHour{scope, at}] = hourRows{source: sourceInstance, splits: splits}
		u.changedLocked()
	}
}

// AddWork adds the work of s from start to end, but what of it the hub
// counted already.
func (u *Usage) AddWork(s Subject, start, end, now time.Time) {
	if u.db == nil || s.ID == "" {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.maintainLocked(now)
	i, ok := u.instances[s.ID]
	if !ok {
		if len(u.instances) >= maxInstances {
			return
		}
		i = &instanceInfo{}
		u.instances[s.ID] = i
	}
	from, to := start.Unix(), end.Unix()
	from = max(from, i.counted, now.Unix()-keepDays*86400)
	i.name, i.machine, i.group, i.agent, i.updated = s.Name, s.Machine, s.Group, agentOf(s), now.Unix()
	u.dirtyInstances[s.ID] = struct{}{}
	u.changedLocked()
	if to <= from {
		return
	}
	i.counted = to
	for from < to {
		at := from - from%3600
		next := min(at+3600, to)
		u.work[instanceHour{s.ID, at}] += next - from
		from = next
	}
}

// Close writes what the database is behind on.
func (u *Usage) Close() error {
	return u.marker.Flush()
}
