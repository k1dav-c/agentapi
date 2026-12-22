package limits

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

var t0 = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)

// devAccount is a made-up Claude Code account.
var devAccount = &agentstate.AccountIdentity{ID: "acct-dev", Agent: "claude", Name: "default", Label: "dev@example.com", Email: "dev@example.com", Plan: "max"}

func instance(id, host string, agent instanceapi.AgentType) instanceapi.WebhookInstance {
	return instanceapi.WebhookInstance{ID: id, Name: "api", Hostname: host, AgentType: agent}
}

func limit(id string, used float64, resets time.Time) agentstate.RateLimit {
	return agentstate.RateLimit{ID: id, Label: id + " limit", UsedPercent: &used, ResetsAt: &resets}
}

func summary(account *agentstate.AccountIdentity, limits ...agentstate.RateLimit) *instanceapi.SummaryBody {
	return &instanceapi.SummaryBody{Usage: &agentstate.AgentUsage{RateLimits: limits, Account: account}}
}

// windowsOf is the used percent of each window of the account id now.
func windowsOf(t *testing.T, l *Limits, id string, now time.Time) map[string]float64 {
	t.Helper()
	for _, a := range l.Current(now).Accounts {
		if a.ID == id {
			out := map[string]float64{}
			for _, w := range a.Windows {
				out[w.ID] = *w.UsedPercent
			}
			return out
		}
	}
	t.Fatalf("no account %s", id)
	return nil
}

// Two instances of one account: news counts, what an idle instance sends
// again doesn't, and within a window use only grows.
func TestObserveMergesInstances(t *testing.T) {
	l := empty()
	a, b := instance("a", "m1", instanceapi.AgentTypeClaude), instance("b", "m2", instanceapi.AgentTypeClaude)
	reset := t0.Add(3 * time.Hour)
	l.Observe(a, true, summary(devAccount, limit("five_hour", 10, reset)), t0)
	l.Observe(b, true, summary(devAccount, limit("five_hour", 30, reset)), t0.Add(time.Minute))
	assert.Equal(t, map[string]float64{"five_hour": 30}, windowsOf(t, l, "acct-dev", t0))

	// a says the same again (its title changed): no news.
	l.Observe(a, true, summary(devAccount, limit("five_hour", 10, reset)), t0.Add(2*time.Minute))
	assert.Equal(t, 30.0, windowsOf(t, l, "acct-dev", t0)["five_hour"])
	// a's news, behind b's: the same window, less used.
	l.Observe(a, true, summary(devAccount, limit("five_hour", 20, reset)), t0.Add(3*time.Minute))
	assert.Equal(t, 30.0, windowsOf(t, l, "acct-dev", t0)["five_hour"])
	// b's own update counts, whatever it says.
	l.Observe(b, true, summary(devAccount, limit("five_hour", 25, reset)), t0.Add(4*time.Minute))
	assert.Equal(t, 25.0, windowsOf(t, l, "acct-dev", t0)["five_hour"])
	// A later window wins, used less or not.
	l.Observe(a, true, summary(devAccount, limit("five_hour", 2, reset.Add(5*time.Hour))), t0.Add(4*time.Hour))
	assert.Equal(t, 2.0, windowsOf(t, l, "acct-dev", t0.Add(4*time.Hour))["five_hour"])
	// An earlier window doesn't.
	l.Observe(b, true, summary(devAccount, limit("five_hour", 90, reset)), t0.Add(5*time.Hour))
	assert.Equal(t, 2.0, windowsOf(t, l, "acct-dev", t0.Add(4*time.Hour))["five_hour"])

	body := l.Current(t0.Add(5 * time.Hour))
	require.Len(t, body.Accounts, 1)
	got := body.Accounts[0]
	assert.Equal(t, []string{"m1", "m2"}, got.Machines)
	assert.Equal(t, []string{"default"}, got.Names)
	require.Len(t, got.Instances, 2)
	assert.True(t, got.Instances[0].Connected)
	assert.Equal(t, "dev@example.com", got.Email)

	// Past its reset, a window is empty.
	later := reset.Add(5*time.Hour + time.Minute)
	window := l.Current(later).Accounts[0].Windows[0]
	assert.True(t, window.Reset)
}

// A disconnected instance's summary is what it said last: no news, but
// the instance shows offline.
func TestObserveOffline(t *testing.T) {
	l := empty()
	a := instance("a", "m1", instanceapi.AgentTypeClaude)
	l.Observe(a, false, summary(devAccount, limit("five_hour", 10, t0.Add(time.Hour))), t0)
	body := l.Current(t0)
	require.Len(t, body.Accounts, 1)
	assert.Empty(t, body.Accounts[0].Windows)
	assert.True(t, body.Accounts[0].Stale)

	l.Observe(a, true, summary(devAccount, limit("five_hour", 10, t0.Add(time.Hour))), t0)
	l.Observe(a, false, nil, t0.Add(time.Minute))
	got := l.Current(t0).Accounts[0]
	assert.False(t, got.Instances[0].Connected)
	assert.Len(t, got.Windows, 1)
}

// Agents that don't name their account: Antigravity CLI's count per
// machine; Claude Code's of an earlier release don't count.
func TestObserveWithoutIdentity(t *testing.T) {
	l := empty()
	l.Observe(instance("g1", "m1", instanceapi.AgentTypeAgy), true, summary(nil, limit("gemini_five_hour", 5, t0.Add(time.Hour))), t0)
	l.Observe(instance("g2", "m1", instanceapi.AgentTypeAgy), true, summary(nil, limit("gemini_five_hour", 6, t0.Add(time.Hour))), t0)
	l.Observe(instance("c", "m1", instanceapi.AgentTypeClaude), true, summary(nil, limit("five_hour", 50, t0.Add(time.Hour))), t0)
	body := l.Current(t0)
	require.Len(t, body.Accounts, 1)
	assert.True(t, body.Accounts[0].Inferred)
	assert.Equal(t, "Antigravity CLI on m1", body.Accounts[0].Label)
	assert.Len(t, body.Accounts[0].Instances, 2)
}

// An instance that switches accounts leaves the first; one the hub forgot
// leaves too.
func TestObserveSwitchAndForget(t *testing.T) {
	l := empty()
	work := &agentstate.AccountIdentity{ID: "acct-work", Agent: "claude", Name: "work", Label: "work@example.com"}
	a := instance("a", "m1", instanceapi.AgentTypeClaude)
	l.Observe(a, true, summary(devAccount, limit("five_hour", 10, t0.Add(time.Hour))), t0)
	l.Observe(a, true, summary(work, limit("five_hour", 1, t0.Add(time.Hour))), t0.Add(time.Minute))
	users := map[string]int{}
	for _, acc := range l.Current(t0).Accounts {
		users[acc.ID] = len(acc.Instances)
	}
	assert.Equal(t, map[string]int{"acct-dev": 0, "acct-work": 1}, users)
	l.Forget("a")
	for _, acc := range l.Current(t0).Accounts {
		assert.Empty(t, acc.Instances)
	}
}

// The fullest account first, the stale ones last.
func TestCurrentOrder(t *testing.T) {
	l := empty()
	acc := func(id string) *agentstate.AccountIdentity {
		return &agentstate.AccountIdentity{ID: id, Agent: "codex", Label: id + "@example.com"}
	}
	l.Observe(instance("old", "m", instanceapi.AgentTypeCodex), true, summary(acc("old"), limit("primary", 99, t0.Add(10*24*time.Hour))), t0.Add(-2*24*time.Hour))
	l.Observe(instance("low", "m", instanceapi.AgentTypeCodex), true, summary(acc("low"), limit("primary", 20, t0.Add(time.Hour))), t0)
	l.Observe(instance("high", "m", instanceapi.AgentTypeCodex), true,
		summary(acc("high"), limit("primary", 40, t0.Add(time.Hour)), limit("secondary", 80, t0.Add(48*time.Hour))), t0)
	body := l.Current(t0)
	var order []string
	for _, a := range body.Accounts {
		order = append(order, a.ID)
	}
	assert.Equal(t, []string{"high", "low", "old"}, order)
	assert.True(t, body.Accounts[2].Stale)
	assert.Equal(t, "secondary", body.Accounts[0].Windows[0].ID, "the fullest window first")
}

// At most one sample per window every 10 minutes, none that says what the
// last one did; the history starts with the sample before the days asked.
func TestSamples(t *testing.T) {
	l := empty()
	a := instance("a", "m1", instanceapi.AgentTypeClaude)
	reset := t0.Add(20 * 24 * time.Hour)
	for i, at := range []time.Duration{0, time.Minute, 2 * time.Minute, 11 * time.Minute, 40 * time.Minute} {
		l.Observe(a, true, summary(devAccount, limit("seven_day", float64(10+i), reset)), t0.Add(at))
	}
	l.Observe(instance("b", "m1", instanceapi.AgentTypeClaude), true, summary(devAccount, limit("seven_day", 14, reset)), t0.Add(50*time.Minute))
	history, ok := l.History("acct-dev", 14, t0.Add(time.Hour))
	require.True(t, ok)
	require.Len(t, history.Windows, 1)
	var used []float64
	for _, s := range history.Windows[0].Samples {
		used = append(used, *s.UsedPercent)
	}
	assert.Equal(t, []float64{12, 13, 14}, used, "the bucket's latest; the same value again isn't a sample")

	history, _ = l.History("acct-dev", 1, t0.Add(3*24*time.Hour))
	assert.Len(t, history.Windows[0].Samples, 1, "the one before the day, where the line starts")
	_, ok = l.History("nope", 14, t0)
	assert.False(t, ok)
}

func openDB(t *testing.T, dir string) *hubdb.DB {
	t.Helper()
	db, err := hubdb.Open(filepath.Join(dir, hubdb.FileName), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	return db
}

// The limits in the database read back the same; samples past 30 days go.
func TestDatabase(t *testing.T) {
	dir := t.TempDir()
	db := openDB(t, dir)
	l, err := New(db, t0)
	require.NoError(t, err)
	a := instance("a", "m1", instanceapi.AgentTypeClaude)
	reset := t0.Add(5 * 24 * time.Hour)
	l.Observe(a, true, summary(devAccount, limit("seven_day", 10, reset)), t0.Add(-40*24*time.Hour))
	week := limit("seven_day", 20, reset)
	week.WindowSeconds = 604800
	l.Observe(a, true, summary(devAccount, week, limit("five_hour", 5, t0.Add(time.Hour))), t0)
	require.NoError(t, l.Close())
	require.NoError(t, db.Close())

	db = openDB(t, dir)
	defer func() { _ = db.Close() }()
	read, err := New(db, t0.Add(time.Minute))
	require.NoError(t, err)
	want := l.Current(t0)
	want.Accounts[0].Instances[0].Connected = false // until the hub hears from it again
	assert.Equal(t, want, read.Current(t0))
	assert.Equal(t, 604800, want.Accounts[0].Windows[0].WindowSeconds)
	history, ok := read.History("acct-dev", 30, t0)
	require.True(t, ok)
	for _, w := range history.Windows {
		assert.Len(t, w.Samples, 1, w.ID+": the one 40 days old went")
	}
	var count int
	require.NoError(t, read.Close(), "writes the pruning")
	require.NoError(t, db.SQL().QueryRow("SELECT count(*) FROM limit_samples").Scan(&count))
	assert.Equal(t, 2, count)
}

func TestRoutes(t *testing.T) {
	l := empty()
	l.Observe(instance("a", "m1", instanceapi.AgentTypeClaude), true, summary(devAccount, limit("five_hour", 10, t0.Add(time.Hour))), t0)
	r := chi.NewRouter()
	l.Mount(r, func() time.Time { return t0 })
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	w := get("/api/accounts/limits")
	require.Equal(t, http.StatusOK, w.Code)
	var body accountLimitsBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Accounts, 1)
	assert.Equal(t, "dev@example.com", body.Accounts[0].Label)

	assert.Equal(t, http.StatusOK, get("/api/accounts/limits/acct-dev?days=7").Code)
	assert.Equal(t, http.StatusBadRequest, get("/api/accounts/limits/acct-dev?days=31").Code)
	assert.Equal(t, http.StatusNotFound, get("/api/accounts/limits/nope").Code)
}

// An instance of an earlier release, which doesn't say how long a window
// is, doesn't take away what another said.
func TestWindowSecondsStay(t *testing.T) {
	l := empty()
	a, b := instance("a", "m1", instanceapi.AgentTypeClaude), instance("b", "m2", instanceapi.AgentTypeClaude)
	reset := t0.Add(3 * time.Hour)
	seconds := func() int { return l.Current(t0).Accounts[0].Windows[0].WindowSeconds }
	l.Observe(b, true, summary(devAccount, limit("five_hour", 10, reset)), t0)
	assert.Zero(t, seconds())
	known := limit("five_hour", 10, reset)
	known.WindowSeconds = 18000
	l.Observe(a, true, summary(devAccount, known), t0)
	assert.Equal(t, 18000, seconds(), "with the same value")
	l.Observe(b, true, summary(devAccount, limit("five_hour", 20, reset)), t0)
	assert.Equal(t, 18000, seconds())

	// Updated in place, an instance says the same value again.
	l = empty()
	l.Observe(a, true, summary(devAccount, limit("five_hour", 10, reset)), t0)
	l.Observe(a, true, summary(devAccount, known), t0)
	assert.Equal(t, 18000, seconds())
}

// The limits tell of a change their answers show, not of a report that says
// what the last one did, nor of the last-seen time alone.
func TestNotifyOnShownChanges(t *testing.T) {
	l := empty()
	n := 0
	l.Notify(func() { n++ })
	a := instance("a", "m1", instanceapi.AgentTypeClaude)
	reset := t0.Add(3 * time.Hour)
	l.Observe(a, true, summary(devAccount, limit("five_hour", 10, reset)), t0)
	assert.Equal(t, 1, n)
	l.Observe(a, true, summary(devAccount, limit("five_hour", 10, reset)), t0.Add(2*time.Minute))
	assert.Equal(t, 1, n, "the same again, later")
	l.Observe(a, true, summary(devAccount, limit("five_hour", 12, reset)), t0.Add(3*time.Minute))
	assert.Equal(t, 2, n)
	l.Forget("a")
	assert.Equal(t, 3, n)
}
