package sessions

import (
	"hash/fnv"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/coder/agentapi/lib/pricing"
	"github.com/coder/agentapi/lib/provider"
	"github.com/coder/agentapi/lib/providerlog"
)

// Costs reads what every session spent: each session's model calls and
// its subagents', from their logs. A fork's log copies the calls of the
// session it continues, which count once, in the earlier session.
// Concurrent calls share one reading, and its result: the caller must not
// change it. A reading returns the last one's result when no log's calls
// changed, and otherwise works out again the sessions whose logs did.
func (s *Store) Costs() (DirectoryCost, error) {
	d, err, _ := s.costs.Do("", func() (any, error) { return s.readCosts() })
	if err != nil {
		return DirectoryCost{}, err
	}
	return d.(DirectoryCost), nil
}

// costCache is what a reading of the costs leaves the next one.
type costCache struct {
	// sessions are the sessions read, by the path of their log, and
	// order the same in the order a call two logs have counts in the
	// first.
	sessions map[string]*sessionCost
	order    []*sessionCost
	// owner is the session whose log has a call first, by the call's key.
	owner  map[string]*sessionCost
	result DirectoryCost
	// marksVersion is the provider ledger's version the calls were
	// attributed at.
	marksVersion uint64
	// pricesKey identifies the providers' model prices the calls were
	// priced at (providerPricesKey).
	pricesKey string
}

// sessionCost is what the readings of the costs found of a session.
type sessionCost struct {
	id string
	// born is when the log was created, if known; started its first
	// line's time; changed when it last changed.
	born, started, changed time.Time
	// reads are the readings of the session's log and its subagents' that
	// calls were made of, in that order.
	reads []logRead
	// calls are the session's calls, its subagents' included, priced and
	// reconciled; own those that count in it (not those of an earlier
	// session's log), and cost what they add up to.
	calls []ModelCall
	own   []ModelCall
	cost  SessionCost
	// fresh says this reading made calls, of the logs' calls logCalls;
	// grown that they have every call they had before, of the readings
	// before.
	fresh, grown bool
	logCalls     [][]ModelCall
	before       []logRead
	// twice says calls has a key twice, which counts once; allOwn that
	// own is calls.
	twice, allOwn bool
	pos           int
	// recount says own changed, and cost is to be worked out again; marks
	// are the provider ledger's marks of the session own was attributed
	// with.
	recount bool
	marks   []providerlog.Mark
}

// subagentCalls are the calls of a subagent's log.
type subagentCalls struct {
	firstAt time.Time
	calls   []ModelCall
	read    logRead
}

// readCosts reads what every session spent, for Costs. It reads only what
// the logs had appended since the last reading, prices only the calls
// read or changed since, and works out again only the sessions whose
// calls changed. Its readings of the logs are passes, which the indexes
// don't forget for being past their bounds.
func (s *Store) readCosts() (DirectoryCost, error) {
	s.costPasses.Add(1)
	if s.costPass != nil {
		s.costPass()
	}
	files, subagents, err := s.costLogs()
	if err != nil {
		return DirectoryCost{}, err
	}
	logs, subs := s.logs.Pass(), s.subs.Pass()
	// What a pass didn't read is of a log that is gone.
	defer logs.End()
	defer subs.End()

	c := &s.cost
	sessions := make([]*sessionCost, 0, len(c.order))
	byPath := make(map[string]*sessionCost, len(c.order))
	changed := false
	for _, path := range files {
		sc := s.readSessionCost(logs, subs, path, subagents)
		if sc == nil {
			continue
		}
		changed = changed || sc.fresh
		byPath[path] = sc
		sessions = append(sessions, sc)
	}
	// A call two logs have counts in the session whose log came first. A
	// fork's log starts with the lines it copied, and their times, so the
	// file's creation tells best; the file system may not record it, or
	// record it coarsely.
	slices.SortStableFunc(sessions, func(a, b *sessionCost) int {
		if !a.born.IsZero() && !b.born.IsZero() && !a.born.Equal(b.born) {
			return a.born.Compare(b.born)
		}
		if c := a.started.Compare(b.started); c != 0 {
			return c
		}
		return a.changed.Compare(b.changed)
	})
	same := c.owner != nil && slices.Equal(sessions, c.order)
	c.sessions, c.order = byPath, sessions
	marks, marksVersion := s.providerMarks()
	prices := s.providerPrices()
	pricesKey := providerPricesKey(prices)
	if same && !changed && marksVersion == c.marksVersion && pricesKey == c.pricesKey {
		return c.result, nil
	}
	repriced := pricesKey != c.pricesKey
	c.marksVersion, c.pricesKey = marksVersion, pricesKey
	c.count(sessions, same)
	for _, sc := range sessions {
		if m := marks[sc.id]; sc.recount || repriced || !slices.Equal(m, sc.marks) {
			if s.src.ledgered {
				sc.own = attribute(sc.own, m)
			}
			sc.own = s.atProviderPrices(sc.own, prices)
			sc.marks = m
			sc.cost = CostOf(sc.own)
			sc.recount = false
		}
	}
	d := directoryCost(sessions)
	c.result = d
	for _, sc := range sessions {
		sc.logCalls, sc.before = nil, nil
	}
	return d, nil
}

// readSessionCost reads the calls of the session whose log is at path,
// and its subagents' (those subagents lists), through logs and subs:
// what the last reading found of it, fresh if they changed. It returns
// nil for a log that isn't one of the directory's sessions.
func (s *Store) readSessionCost(logs, subs logReader, path string, subagents func(id, path string) []Subagent) *sessionCost {
	snap, err := s.readLog(logs, path, true)
	if err != nil || !snap.session {
		return nil
	}
	var subCalls []subagentCalls
	for _, sub := range subagents(snap.summary.ID, path) {
		subSnap, err := s.readSubagentLog(subs, sub.path, true)
		if err != nil {
			continue
		}
		subSnap.read.subagent = sub.ID
		subCalls = append(subCalls, subagentCalls{firstAt: subSnap.firstAt, calls: subSnap.calls, read: subSnap.read})
	}
	if s.src.subagentsUnordered {
		// In the order they started, as Subagents has them.
		slices.SortStableFunc(subCalls, func(a, b subagentCalls) int { return a.firstAt.Compare(b.firstAt) })
	}
	reads := make([]logRead, 0, 1+len(subCalls))
	reads = append(reads, snap.read)
	for _, sub := range subCalls {
		reads = append(reads, sub.read)
	}
	sc := s.cost.sessions[path]
	if sc == nil || sc.id != snap.summary.ID {
		sc = &sessionCost{id: snap.summary.ID}
	}
	sc.fresh = sc.reads == nil || !slices.Equal(sc.reads, reads)
	if sc.fresh {
		sc.grown = grown(sc.reads, reads)
		sc.before, sc.reads = sc.reads, reads
		var drift map[string]costDrift
		sc.calls, drift = assemble(snap.calls, subCalls, s.prices)
		s.warnDrift(drift)
		sc.logCalls = append(make([][]ModelCall, 0, len(reads)), snap.calls)
		for _, sub := range subCalls {
			sc.logCalls = append(sc.logCalls, sub.calls)
		}
	}
	sc.born, sc.started, sc.changed = snap.info.Birth, snap.summary.CreatedAt, snap.info.ModTime
	return sc
}

// count works out which calls count in each of sessions, in order, and
// what they add up to. same says they are the sessions of the reading
// before, in its order.
func (c *costCache) count(sessions []*sessionCost, same bool) {
	for i, sc := range sessions {
		sc.pos = i
	}
	if same && !slices.ContainsFunc(sessions, func(sc *sessionCost) bool { return sc.fresh && !sc.grown }) {
		// The same sessions, whose calls only grew: what changed is the
		// fresh ones' calls, and those of the sessions that had a call a
		// fresh one has before them.
		dirty := make(map[*sessionCost]bool)
		for _, sc := range sessions {
			if sc.fresh {
				dirty[sc] = true
				c.claimAdded(sc, dirty)
			}
		}
		for sc := range dirty {
			if sc.fresh && sc.allOwn && !sc.twice {
				sc.own = sc.calls
			} else {
				sc.own = sc.ownCalls(c.owner)
			}
			sc.recount = true
		}
		return
	}
	c.owner = make(map[string]*sessionCost, len(c.owner))
	for _, sc := range sessions {
		c.claim(sc)
	}
	for _, sc := range sessions {
		sc.own = sc.ownCalls(c.owner)
		sc.recount = true
	}
}

// providerMarks are the provider ledger's marks of the sessions of an
// agent whose log doesn't name the provider of a call, by session, and the
// ledger's version; none without a ledger or for another agent.
func (s *Store) providerMarks() (map[string][]providerlog.Mark, uint64) {
	if !s.src.ledgered || s.config.Providers == nil {
		return nil, 0
	}
	return s.config.Providers.Sessions(s.agent)
}

// attribute returns the calls of a session with the provider marks say it
// ran on at each one's time (providerlog.At): the agent's own before the
// first, and with none. They are a copy when any provider changes, so
// what holds calls (a log's reading, an earlier result) keeps them as
// they were.
func attribute(calls []ModelCall, marks []providerlog.Mark) []ModelCall {
	first := -1
	for i, call := range calls {
		if providerlog.At(marks, call.Time) != call.Provider {
			first = i
			break
		}
	}
	if first < 0 {
		return calls
	}
	out := slices.Clone(calls)
	for i := first; i < len(out); i++ {
		out[i].Provider = providerlog.At(marks, out[i].Time)
	}
	return out
}

// providerPrices are the model prices of the providers, if the store has
// them (Config.ProviderPrices).
func (s *Store) providerPrices() provider.PriceTable {
	if s.config.ProviderPrices == nil {
		return nil
	}
	return s.config.ProviderPrices()
}

// providerPricesKey identifies prices: when it changes, the calls are
// priced again.
func providerPricesKey(prices provider.PriceTable) string {
	if len(prices) == 0 {
		return ""
	}
	h := fnv.New64a()
	var line []byte
	for _, id := range slices.Sorted(maps.Keys(prices)) {
		models := prices[id]
		for _, model := range slices.Sorted(maps.Keys(models)) {
			p := models[model]
			line = append(append(append(line[:0], id...), '|'), model...)
			for _, v := range [...]float64{p.Input, p.Output, p.CacheRead, p.CacheWrite} {
				line = strconv.AppendUint(append(line, '|'), math.Float64bits(v), 16)
			}
			_, _ = h.Write(append(line, '\n'))
		}
	}
	return strconv.FormatUint(h.Sum64(), 16)
}

// atProviderPrices returns calls with those that went to a provider with a
// price of their model at that price, before the store's prices, and those
// priced so before at the store's prices again when their provider no
// longer has one (or the call is attributed to another). They are a copy
// when any cost changes, as attribute's.
func (s *Store) atProviderPrices(calls []ModelCall, prices provider.PriceTable) []ModelCall {
	var out []ModelCall
	for i, call := range calls {
		var next ModelCall
		price, ok := prices.Lookup(call.Provider, call.Model)
		switch {
		case ok && call.Provider != "":
			next = call
			next.USD, next.Priced, next.providerPriced = price.Pricing().Cost(call.Tokens), true, true
		case call.providerPriced:
			next = call
			next.USD, next.Priced, next.providerPriced = 0, false, false
			next = priced(next, s.prices)
		default:
			continue
		}
		if next.USD == call.USD && next.Priced == call.Priced && next.providerPriced == call.providerPriced {
			continue
		}
		if out == nil {
			out = slices.Clone(calls)
		}
		out[i] = next
	}
	if out == nil {
		return calls
	}
	return out
}

// directoryCost is what sessions spent, each and all of them.
func directoryCost(sessions []*sessionCost) DirectoryCost {
	d := DirectoryCost{
		Sessions: make(map[string][]ModelCall, len(sessions)),
		costs:    make(map[string]SessionCost, len(sessions)),
	}
	total := newCostSum()
	for _, sc := range sessions {
		d.Sessions[sc.id] = sc.own
		d.costs[sc.id] = sc.cost
		total.merge(sc.cost)
	}
	d.Total = total.c.sorted()
	return d
}

// grown reports whether reads read on from where old stopped: the same
// readers of the same logs, and maybe more logs after them. Their calls
// then have every key they had: a reader's calls only grow, or change
// their tokens.
func grown(old, reads []logRead) bool {
	if old == nil || len(reads) < len(old) {
		return false
	}
	for i, r := range old {
		if reads[i].reader != r.reader || reads[i].subagent != r.subagent {
			return false
		}
	}
	return true
}

// claim makes sc the owner of its calls that no session before it has,
// the sessions taken in order.
func (c *costCache) claim(sc *sessionCost) {
	sc.twice = false
	for _, call := range sc.calls {
		if call.key == "" {
			continue
		}
		switch o, ok := c.owner[call.key]; {
		case !ok:
			c.owner[call.key] = sc
		case o == sc:
			sc.twice = true
		}
	}
}

// claimAdded is claim for a session whose calls grew, of the sessions of
// the reading before, in their order: only the calls its logs added can
// have keys it didn't have. It takes those of a session after it, which it
// adds to dirty.
func (c *costCache) claimAdded(sc *sessionCost, dirty map[*sessionCost]bool) {
	for i, calls := range sc.logCalls {
		if i < len(sc.before) {
			calls = calls[sc.before[i].calls:]
		}
		for _, call := range calls {
			if call.key == "" {
				continue
			}
			o, ok := c.owner[call.key]
			switch {
			case !ok || o.pos > sc.pos:
				if ok {
					dirty[o] = true
				}
				c.owner[call.key] = sc
			case o != sc:
				// An earlier session's.
				sc.allOwn = false
			default:
				sc.twice = true
			}
		}
	}
}

// ownCalls are the calls that count in sc: those without a key, and the
// first of those whose key it owns.
func (sc *sessionCost) ownCalls(owner map[string]*sessionCost) []ModelCall {
	all := !sc.twice
	for i := 0; all && i < len(sc.calls); i++ {
		all = sc.calls[i].key == "" || owner[sc.calls[i].key] == sc
	}
	sc.allOwn = all
	if all {
		return sc.calls
	}
	var own []ModelCall
	// first and last are the calls own holds while they follow each other
	// in calls, as a fork's own calls follow those it copied: own is then
	// a part of calls rather than a copy.
	first, last := -1, -1
	counted := make(map[string]bool)
	for i, call := range sc.calls {
		if call.key != "" {
			if owner[call.key] != sc || counted[call.key] {
				continue
			}
			counted[call.key] = true
		}
		switch {
		case first < 0:
			first, last = i, i+1
		case own == nil && i == last:
			last++
		default:
			if own == nil {
				own = slices.Clone(sc.calls[first:last])
			}
			own = append(own, call)
		}
	}
	if own == nil && first >= 0 {
		return sc.calls[first:last:last]
	}
	return own
}

// assemble returns a session's calls: its log's, and its subagents',
// reconciled with Claude Code's own count at prices, and the models whose
// cost differs from Claude Code's (see reconcile). Without either, they
// are its log's calls as they are.
func assemble(own []ModelCall, subs []subagentCalls, prices *pricing.Table) ([]ModelCall, map[string]costDrift) {
	if len(subs) == 0 && !slices.ContainsFunc(own, func(c ModelCall) bool { return c.report != nil }) {
		return own, nil
	}
	n := len(own)
	for _, sub := range subs {
		n += len(sub.calls)
	}
	calls := make([]ModelCall, 0, n)
	calls = append(calls, own...)
	for _, sub := range subs {
		for _, call := range sub.calls {
			call.SubagentID = sub.read.subagent
			calls = append(calls, call)
		}
	}
	calls, drift := reconcile(calls, prices)
	if len(calls) == 0 {
		return nil, drift
	}
	return calls, drift
}

// warnDrift logs, once for each model, that Claude Code's own cost of the
// tokens differs from what the store's prices make of them.
func (s *Store) warnDrift(drift map[string]costDrift) {
	for _, model := range slices.Sorted(maps.Keys(drift)) {
		if _, warned := s.drifted.LoadOrStore(model, true); warned {
			continue
		}
		d := drift[model]
		s.logger.Warn("Claude Code's own cost of a model's tokens differs from AgentAPI's prices; costs use AgentAPI's (--prices changes them)",
			"agent", s.agent, "model", model, "claude_code_usd", d.reported, "agentapi_usd", d.priced)
	}
}

// costLogs lists the logs a reading of the costs reads: the sessions', and
// a function that lists the subagents of the session id whose log is at
// path.
func (s *Store) costLogs() ([]string, func(id, path string) []Subagent, error) {
	if s.src.costLogs != nil {
		return s.src.costLogs(s)
	}
	files, err := s.src.files(s)
	return files, func(string, string) []Subagent { return nil }, err
}
