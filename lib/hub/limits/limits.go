package limits

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

const (
	// keep is how long the hub keeps the samples of a window, and an
	// account no instance reported since.
	keep = 30 * 24 * time.Hour
	// bucket is the most often a window gets a sample: a value that
	// changes again within it replaces the bucket's sample.
	bucket = 10 * time.Minute
	// staleAfter is how long after its last sample an account shows as
	// stale.
	staleAfter = 24 * time.Hour
	// sameReset is how far apart two reset times may be and still be the
	// same window: an agent that works out the time again may round it
	// differently.
	sameReset = 2 * time.Minute
	// seenEvery is the least time between two writes of an account for its
	// last-seen times alone.
	seenEvery = time.Minute
	// pruneEvery is how often the samples past keep go.
	pruneEvery = time.Hour
	// persistDelay is how long the limits gather changes before they are
	// written.
	persistDelay = time.Second
	// maxAccounts bounds the accounts the hub keeps; past it, a new one
	// isn't kept until others go.
	maxAccounts = 500
	// maxWindows bounds the windows of an account.
	maxWindows = 32
)

// Identity is an account as the instances report it
// (agentstate.AccountIdentity), without the Tendyard account name, which
// is each instance's.
type Identity struct {
	Agent        string `json:"agent" doc:"The agent whose account it is: claude, codex, or for an inferred account the instances' agent type."`
	Label        string `json:"label" doc:"What to call the account: its email address, else its organization; for an inferred one, the agent and the machine."`
	Email        string `json:"email,omitempty" doc:"The account's email address."`
	Organization string `json:"organization,omitempty" doc:"Its organization or workspace, when the agent names one."`
	Plan         string `json:"plan,omitempty" doc:"Its plan as the agent names it (max, pro, plus, team, ...)."`
	// Inferred: the agent doesn't say which account it runs on (agy), so
	// the hub takes its instances on one machine for one account.
	Inferred bool `json:"inferred,omitempty" doc:"The agent doesn't say which account it runs on (Antigravity CLI): the hub takes its instances on one machine for one account."`
}

// value is a window's state as an agent reported it.
type value struct {
	used     *float64
	resetsAt *time.Time
	status   string
}

func valueOf(l agentstate.RateLimit) value {
	v := value{used: l.UsedPercent, status: l.Status}
	if l.ResetsAt != nil {
		t := l.ResetsAt.UTC().Truncate(time.Second)
		v.resetsAt = &t
	}
	if v.used != nil {
		used := *v.used
		v.used = &used
	}
	return v
}

func (v value) equal(o value) bool {
	return v.status == o.status && equalPtr(v.used, o.used) && equalTime(v.resetsAt, o.resetsAt)
}

func equalPtr(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func equalTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// usedOr is how much of the window is used, or or when the agent doesn't
// say.
func (v value) usedOr(or float64) float64 {
	if v.used == nil {
		return or
	}
	return *v.used
}

// sample is a window's value the hub took at observed.
type sample struct {
	observed time.Time
	value
}

// window is one of an account's limits: its value now, which instance it
// came from, and its samples, the oldest first.
type window struct {
	id, label string
	// seconds is how long the window is; 0 when no instance said.
	seconds int
	current value
	// observed is when an instance last reported current; from is that
	// instance's ID.
	observed time.Time
	from     string
	samples  []sample
}

// user is an instance that runs on an account.
type user struct {
	ID       string    `json:"id"`
	Name     string    `json:"name,omitempty"`
	Hostname string    `json:"hostname,omitempty"`
	Account  string    `json:"account,omitempty"`
	Seen     time.Time `json:"seen"`
	// connected is the instance's connection now; not kept.
	connected bool
}

// account is a subscription account the instances run on.
type account struct {
	id       string
	identity Identity
	users    map[string]*user
	windows  map[string]*window
	// seen is when an instance last reported the account; saved when it
	// was last written.
	seen, saved time.Time
}

// Limits keeps each account's usage limits: their values now and their
// samples of the last 30 days. Its lock guards all of its state.
type Limits struct {
	mu       sync.Mutex
	accounts map[string]*account
	// of is the account each instance last reported, by the instance's ID.
	of map[string]string
	// reported is what each instance last reported of each window, by the
	// instance's ID and the window's: a value it reports again is no news.
	reported map[string]map[string]value
	pruned   time.Time
	dirty    dirty
	marker   *hubdb.Marker
	// notify is told of a change the answers show (Notify).
	notify func()
}

// Notify has the limits call f after a change their answers show (an
// account's identity, users or windows; not its last-seen time alone),
// under their lock: f must not block or call into the limits. Set it before
// the limits are used.
func (l *Limits) Notify(f func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.notify = f
}

// shownLocked tells of a change the answers show. Caller holds l.mu.
func (l *Limits) shownLocked() {
	if l.notify != nil {
		l.notify()
	}
}

func empty() *Limits {
	return &Limits{accounts: map[string]*account{}, of: map[string]string{}, reported: map[string]map[string]value{}, dirty: newDirty()}
}

// changedLocked has the database write what changed soon. Caller holds
// l.mu.
func (l *Limits) changedLocked() {
	if l.marker != nil {
		l.marker.Mark()
	}
}

// identityOf is the account an instance's summary reports, with its ID:
// the agent's own, or for an agent that doesn't say (agy), one per agent
// and machine. ok is false for none: no rate limits, or no machine to go by.
func identityOf(i instanceapi.WebhookInstance, summary *instanceapi.SummaryBody) (id string, identity Identity, name string, ok bool) {
	if summary == nil || summary.Usage == nil || len(summary.Usage.RateLimits) == 0 {
		return "", Identity{}, "", false
	}
	if a := summary.Usage.Account; a != nil && a.ID != "" {
		label := a.Label
		if label == "" {
			label = a.Email
		}
		return a.ID, Identity{Agent: a.Agent, Label: label, Email: a.Email, Organization: a.Organization, Plan: a.Plan}, a.Name, true
	}
	agent := string(i.AgentType)
	host := strings.TrimSpace(i.Hostname)
	// Claude Code and Codex name their account; one that doesn't is from
	// an earlier release, which may run on any of the machine's accounts.
	if host == "" || agent == "" || i.AgentType == instanceapi.AgentTypeClaude || i.AgentType == instanceapi.AgentTypeCodex {
		return "", Identity{}, "", false
	}
	display := agent
	for _, a := range instanceapi.Agents() {
		if a.Type == i.AgentType {
			display = a.DisplayName
			break
		}
	}
	return agentstate.AccountID("machine", agent, host), Identity{Agent: agent, Label: display + " on " + host, Inferred: true}, "", true
}

// Observe takes the summary of the instance i, connected or not, at now: the
// account it runs on and that account's windows. An instance without a
// summary only says whether it is connected.
func (l *Limits) Observe(i instanceapi.WebhookInstance, connected bool, summary *instanceapi.SummaryBody, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked(now)
	id, identity, name, ok := identityOf(i, summary)
	if !ok {
		if summary != nil {
			// It runs on no account the hub knows now.
			l.leaveLocked(i.ID)
		} else if a := l.accounts[l.of[i.ID]]; a != nil {
			if u := a.users[i.ID]; u != nil {
				u.connected = connected
			}
		}
		return
	}
	if previous, ok := l.of[i.ID]; ok && previous != id {
		l.leaveLocked(i.ID)
	}
	a := l.accounts[id]
	if a == nil {
		if len(l.accounts) >= maxAccounts {
			return
		}
		a = &account{id: id, users: map[string]*user{}, windows: map[string]*window{}}
		l.accounts[id] = a
	}
	l.of[i.ID] = id
	written := false
	if a.identity != identity {
		a.identity = identity
		written = true
	}
	u := a.users[i.ID]
	if u == nil {
		u = &user{ID: i.ID}
		a.users[i.ID] = u
	}
	if u.Name != i.Name || u.Hostname != i.Hostname || u.Account != name {
		u.Name, u.Hostname, u.Account = i.Name, i.Hostname, name
		written = true
	}
	u.connected = connected
	if connected {
		u.Seen = now
		a.seen = now
	}
	reported := l.reported[i.ID]
	next := make(map[string]value, len(summary.Usage.RateLimits))
	for _, limit := range summary.Usage.RateLimits {
		if limit.ID == "" {
			continue
		}
		v := valueOf(limit)
		next[limit.ID] = v
		previous, known := reported[limit.ID]
		fresh := connected && (!known || !previous.equal(v))
		if l.takeLocked(a, i.ID, limit, v, fresh, now) {
			written = true
		}
	}
	if connected {
		// What a disconnected one says is its last word: the next thing it
		// says once connected again is news, if it differs from the last
		// thing it said connected.
		l.reported[i.ID] = next
	}
	if written {
		l.shownLocked()
	}
	if written || a.seen.Sub(a.saved) >= seenEvery {
		l.dirty.accounts[a.id] = struct{}{}
		a.saved = a.seen
		l.changedLocked()
	}
}

// takeLocked takes the value v of limit that the instance from reported,
// fresh when it changed since that instance last reported it, into a's
// window, if it is the best the hub has of it: a later window (a later
// reset), more of the same window used (use only grows within a window), or
// the instance's own news. It reports whether the window changed. Caller
// holds l.mu.
func (l *Limits) takeLocked(a *account, from string, limit agentstate.RateLimit, v value, fresh bool, now time.Time) bool {
	w := a.windows[limit.ID]
	if !fresh {
		// What it said before, or the last it said before it went away; an
		// updated instance may add how long the window is.
		if w != nil && w.seconds == 0 && limit.WindowSeconds > 0 {
			w.seconds = limit.WindowSeconds
			return true
		}
		return false
	}
	switch {
	case w == nil:
		if len(a.windows) >= maxWindows {
			return false
		}
		w = &window{id: limit.ID, label: limit.Label}
		a.windows[limit.ID] = w
	case w.observed.IsZero():
		// Known from its samples alone, since the hub started: any report
		// is news.
	case v.equal(w.current):
		w.observed, w.from = now, from
		return w.describe(limit)
	case !newer(v, w.current, from == w.from):
		return false
	}
	w.describe(limit)
	w.current, w.observed, w.from = v, now, from
	l.sampleLocked(a.id, w, v, now)
	return true
}

// describe takes the name and length of the window from limit, and reports
// whether they changed. An instance of an earlier release doesn't say the
// length: the one another said stays.
func (w *window) describe(limit agentstate.RateLimit) bool {
	seconds := w.seconds
	if limit.WindowSeconds > 0 {
		seconds = limit.WindowSeconds
	}
	if w.label == limit.Label && w.seconds == seconds {
		return false
	}
	w.label, w.seconds = limit.Label, seconds
	return true
}

// newer reports whether v, news from an instance, is a later state of the
// window than current: of a window that resets later, or of the same window
// with as much used or more, or what the instance current came from says
// now.
func newer(v, current value, sameInstance bool) bool {
	if v.resetsAt != nil && current.resetsAt != nil {
		switch d := v.resetsAt.Sub(*current.resetsAt); {
		case d > sameReset:
			return true
		case d < -sameReset:
			return false
		}
	}
	if sameInstance {
		return true
	}
	if v.status == agentstate.RateLimitRejected && current.status != agentstate.RateLimitRejected {
		return true
	}
	return v.usedOr(0) >= current.usedOr(0)
}

// sampleLocked records v as w's sample at now: in place of the sample of
// the same bucket, and not at all when the last sample says the same.
// Caller holds l.mu.
func (l *Limits) sampleLocked(accountID string, w *window, v value, now time.Time) {
	now = now.UTC().Truncate(time.Second)
	if n := len(w.samples); n > 0 {
		last := w.samples[n-1]
		if last.observed.Truncate(bucket).Equal(now.Truncate(bucket)) {
			l.dirty.samples[sampleKey{accountID, w.id, last.observed.Unix()}] = struct{}{}
			w.samples = w.samples[:n-1]
			if n > 1 && w.samples[n-2].value.equal(v) {
				// Back to what the bucket started from.
				l.changedLocked()
				return
			}
		} else if last.value.equal(v) {
			return
		}
	}
	w.samples = append(w.samples, sample{observed: now, value: v})
	l.dirty.samples[sampleKey{accountID, w.id, now.Unix()}] = struct{}{}
	l.changedLocked()
}

// leaveLocked forgets that the instance id runs on the account it last
// reported. Caller holds l.mu.
func (l *Limits) leaveLocked(id string) {
	delete(l.reported, id)
	accountID, ok := l.of[id]
	if !ok {
		return
	}
	delete(l.of, id)
	if a := l.accounts[accountID]; a != nil {
		if _, ok := a.users[id]; ok {
			delete(a.users, id)
			l.dirty.accounts[accountID] = struct{}{}
			l.changedLocked()
			l.shownLocked()
		}
	}
}

// Forget forgets the instance id, which the hub forgot.
func (l *Limits) Forget(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.leaveLocked(id)
}

// pruneLocked drops, once every pruneEvery, the samples older than keep,
// the instances not seen for as long, and the accounts left with neither.
// Caller holds l.mu.
func (l *Limits) pruneLocked(now time.Time) {
	if now.Sub(l.pruned) < pruneEvery {
		return
	}
	l.pruned = now
	before := now.Add(-keep)
	changed := false
	for id, a := range l.accounts {
		for _, w := range a.windows {
			cut := 0
			for cut < len(w.samples) && w.samples[cut].observed.Before(before) {
				cut++
			}
			if cut > 0 {
				w.samples = slices.Delete(w.samples, 0, cut)
				changed = true
			}
		}
		for uid, u := range a.users {
			if u.Seen.Before(before) && l.of[uid] != id {
				delete(a.users, uid)
				l.dirty.accounts[id] = struct{}{}
				changed = true
			}
		}
		if a.lastObserved().Before(before) && a.seen.Before(before) && len(a.users) == 0 {
			delete(l.accounts, id)
			l.dirty.accounts[id] = struct{}{}
			changed = true
		}
	}
	if changed {
		l.shownLocked()
	}
	if changed || l.dirty.pruneBefore.IsZero() {
		l.dirty.pruneBefore = before
		l.changedLocked()
	}
}

// lastObserved is when an instance last reported any of a's windows, or
// its latest sample's time after a restart.
func (a *account) lastObserved() time.Time {
	var last time.Time
	for _, w := range a.windows {
		if w.observed.After(last) {
			last = w.observed
		}
		if n := len(w.samples); n > 0 && w.samples[n-1].observed.After(last) {
			last = w.samples[n-1].observed
		}
	}
	return last
}
