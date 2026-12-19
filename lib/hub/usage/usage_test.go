package usage

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// open opens the usage in the database in dir at now; the test closes it.
func open(t *testing.T, dir string, now time.Time) (*Usage, *hubdb.DB) {
	t.Helper()
	db, err := hubdb.Open(filepath.Join(dir, hubdb.FileName), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	u, err := New(db, nil, now)
	require.NoError(t, err)
	return u, db
}

func tokens(input, output, cacheWrite, cacheRead int) instanceapi.SummaryTokens {
	return instanceapi.SummaryTokens{Input: input, Output: output, CacheWrite: cacheWrite, CacheRead: cacheRead, Total: input + output + cacheWrite + cacheRead}
}

func model(provider, name string, usd float64, input int) instanceapi.SummaryModelSpend {
	return instanceapi.SummaryModelSpend{Provider: provider, Model: name, USD: usd, Tokens: tokens(input, 0, 0, 0)}
}

var (
	alpha = Subject{ID: "a1", ServerID: "run-1", Name: "api", Machine: "host-a", Group: "team", Agent: instanceapi.AgentTypeClaude}
	beta  = Subject{ID: "b1", ServerID: "run-2", Name: "web", Machine: "host-b", Agent: instanceapi.AgentTypeCodex}
)

func noWork() (time.Time, map[string]Working) { return time.Time{}, nil }

// A scope's hours are set, not added: the latest figure of each hour,
// whichever instance of the scope lists it; they split by provider and
// model, by agent, machine and group, and count in the day of the time
// zone asked for.
func TestSetSpend(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)
	u, db := open(t, t.TempDir(), now)
	defer func() { require.NoError(t, db.Close()) }()
	hour := func(h int) time.Time { return time.Date(2026, 12, 18, h, 0, 0, 0, time.UTC) }

	u.SetSpend("s1", alpha, []instanceapi.SummaryHour{
		{Hour: hour(11), USD: 3, Tokens: tokens(30, 0, 0, 0), Models: []instanceapi.SummaryModelSpend{model("default", "m-a", 1, 10), model("gw", "m-b", 2, 20)}},
	}, now)
	// The hour grew; another instance of the scope says so.
	u.SetSpend("s1", Subject{ID: "a2", Name: "api", Machine: "host-a", Group: "team", Agent: instanceapi.AgentTypeClaude}, []instanceapi.SummaryHour{
		{Hour: hour(11), USD: 4, Tokens: tokens(40, 0, 0, 0), Models: []instanceapi.SummaryModelSpend{model("default", "m-a", 2, 20), model("gw", "m-b", 2, 20)}},
	}, now)
	// An instance before the split; an hour too old and one too far ahead.
	u.SetSpend("s2", beta, []instanceapi.SummaryHour{
		{Hour: hour(2), USD: 1, Tokens: tokens(0, 5, 0, 5)},
		{Hour: now.Add(-49 * time.Hour).Truncate(time.Hour), USD: 100, Tokens: tokens(1, 0, 0, 0)},
		{Hour: now.Add(3 * time.Hour).Truncate(time.Hour), USD: 100, Tokens: tokens(1, 0, 0, 0)},
	}, now)

	body, err := u.history("7d", "model", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-12", body.From)
	assert.Equal(t, "2026-12-18", body.To)
	require.Len(t, body.Days, 7)
	assert.Equal(t, 5.0, body.Totals.USD)
	assert.Equal(t, tokens(40, 5, 0, 5), body.Totals.Tokens)
	assert.Equal(t, []string{"m-a", "m-b", ""}, keys(body.Series))
	assert.Equal(t, "2026-12-18", body.Since)

	byProvider, err := u.history("7d", "provider", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"default", "gw", ""}, keys(byProvider.Series))

	byAgent, err := u.history("7d", "agent", time.UTC, now, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"host-a/api", "host-b/web"}, keys(byAgent.Series))
	assert.Equal(t, "api", byAgent.Series[0].Label)
	assert.Equal(t, "host-a", byAgent.Series[0].Machine)

	byGroup, err := u.history("7d", "group", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"team", ""}, keys(byGroup.Series))

	byType, err := u.history("7d", "type", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"Claude Code", "Codex"}, labels(byType.Series))

	// 02:00 UTC is the day before in New York.
	ny, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	local, err := u.history("7d", "", ny, now, nil)
	require.NoError(t, err)
	assert.Equal(t, 1.0, local.Days[5].USD, local.Days[5].Date)
	assert.Equal(t, 4.0, local.Days[6].USD)
	assert.Empty(t, local.Series)

	// A group that changes moves the scope's series.
	moved := alpha
	moved.ID, moved.Group = "a2", "other"
	u.See(moved, now)
	byGroup, err = u.history("7d", "group", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"other", ""}, keys(byGroup.Series))
}

func keys(series []usageSeries) []string {
	out := []string{}
	for _, s := range series {
		out = append(out, s.Key)
	}
	return out
}

func labels(series []usageSeries) []string {
	out := []string{}
	for _, s := range series {
		out = append(out, s.Label)
	}
	return out
}

// Work counts once, from where the instance was counted, also across a
// restart; it splits by agent but not by model; the spans going on count
// up to now.
func TestAddWork(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	u, db := open(t, dir, now)
	u.AddWork(alpha, now.Add(-2*time.Hour), now.Add(-time.Hour), now)
	u.AddWork(alpha, now.Add(-2*time.Hour), now.Add(-time.Hour), now) // again: nothing
	require.NoError(t, db.Close())

	u, db = open(t, dir, now)
	defer func() { require.NoError(t, db.Close()) }()
	u.AddWork(alpha, now.Add(-90*time.Minute), now.Add(-30*time.Minute), now) // half of it new
	working := map[string]Working{"b1": {Since: now.Add(-10 * time.Minute), Subject: beta}}
	body, err := u.history("7d", "machine", time.UTC, now, working)
	require.NoError(t, err)
	assert.Equal(t, int64(5400+600), body.Totals.WorkSeconds)
	require.Equal(t, []string{"host-a", "host-b"}, keys(body.Series))
	assert.Equal(t, int64(5400), body.Series[0].WorkSeconds)

	byModel, err := u.history("7d", "model", time.UTC, now, working)
	require.NoError(t, err)
	assert.Equal(t, int64(6000), byModel.Totals.WorkSeconds)
	assert.Empty(t, byModel.Series, "work isn't split by model")
}

// Hours fold into UTC days past a year and a day, and the history stays
// the same; days past two years go.
func TestFold(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	u, db := open(t, dir, start)
	u.SetSpend("s1", alpha, []instanceapi.SummaryHour{
		{Hour: start.Add(-time.Hour), USD: 2, Tokens: tokens(1, 1, 1, 1), Models: []instanceapi.SummaryModelSpend{model("default", "m", 2, 1)}},
	}, start)
	u.AddWork(alpha, start.Add(-time.Hour), start, start)
	require.NoError(t, db.Close())

	later := start.AddDate(0, 0, hourlyDays+2)
	u, db = open(t, dir, later)
	before, err := u.history("year", "model", time.UTC, start, nil)
	require.NoError(t, err)
	var hours, days int
	require.NoError(t, db.SQL().QueryRow("SELECT (SELECT count(*) FROM usage_hours), (SELECT count(*) FROM usage_days)").Scan(&hours, &days))
	assert.Equal(t, 0, hours)
	assert.Equal(t, 1, days)
	assert.Equal(t, 2.0, before.Totals.USD)
	assert.Equal(t, int64(3600), before.Totals.WorkSeconds)
	require.NoError(t, db.Close())

	gone := start.AddDate(2, 0, 2)
	u, db = open(t, dir, gone)
	defer func() { require.NoError(t, db.Close()) }()
	body, err := u.history("year", "", time.UTC, gone, nil)
	require.NoError(t, err)
	assert.Zero(t, body.Totals.USD)
	assert.Empty(t, body.Since)
}

// A scope is backfilled once, with the days before the hub's own hours,
// from the instance that reports it; a failure is tried again after an
// hour, or with another run.
func TestBackfill(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)
	dir := t.TempDir()
	u, db := open(t, dir, now)
	u.SetSpend("s1", alpha, []instanceapi.SummaryHour{
		{Hour: now.Truncate(time.Hour), USD: 1, Tokens: tokens(1, 0, 0, 0), Models: []instanceapi.SummaryModelSpend{model("default", "m", 1, 1)}},
	}, now)

	var asked []time.Time
	failing := true
	fetch := func(_ context.Context, id string, from, before time.Time) (instanceapi.SpendHistory, error) {
		assert.True(t, from.IsZero())
		assert.Equal(t, "a1", id)
		asked = append(asked, before)
		if failing {
			return instanceapi.SpendHistory{}, errors.New("404 Not Found")
		}
		return instanceapi.SpendHistory{Scope: "s1", Days: []instanceapi.SpendHistoryDay{
			{Date: "2026-10-01", USD: 50, Tokens: tokens(0, 0, 0, 100), Models: []instanceapi.SummaryModelSpend{
				{Provider: "default", Model: "m", USD: 50, Tokens: tokens(0, 0, 0, 100)},
			}},
			{Date: "2026-12-17", USD: 7, Tokens: tokens(7, 0, 0, 0)},
			{Date: "2026-12-30", USD: 1000}, // after before: not kept
		}}, nil
	}
	for _, scope := range u.toBackfill(now) {
		u.backfill(context.Background(), scope, fetch, now)
	}
	require.Len(t, asked, 1)
	assert.Equal(t, time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC), asked[0], "the start of the first summary's 25 hours")
	assert.Empty(t, u.toBackfill(now.Add(time.Minute)), "not again within the hour")
	failing = false
	for _, scope := range u.toBackfill(now.Add(backfillRetry)) {
		u.backfill(context.Background(), scope, fetch, now)
	}
	require.Len(t, asked, 2)
	assert.Empty(t, u.toBackfill(now.Add(3*time.Hour)), "done")

	body, err := u.history("year", "model", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, 58.0, body.Totals.USD)
	assert.Equal(t, "2026-10-01", body.Since)
	assert.Equal(t, []string{"m", ""}, keys(body.Series))
	require.NoError(t, db.Close())

	// Kept, and done, after a restart.
	u, db = open(t, dir, now)
	defer func() { require.NoError(t, db.Close()) }()
	assert.Empty(t, u.toBackfill(now.Add(3*time.Hour)))
	body, err = u.history("year", "", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, 58.0, body.Totals.USD)

	// Another scope's answer is refused.
	u.SetSpend("s2", beta, nil, now)
	u.backfill(context.Background(), "s2", func(context.Context, string, time.Time, time.Time) (instanceapi.SpendHistory, error) {
		return instanceapi.SpendHistory{Scope: "s1", Days: []instanceapi.SpendHistoryDay{{Date: "2026-12-01", USD: 9}}}, nil
	}, now)
	body, err = u.history("year", "", time.UTC, now, nil)
	require.NoError(t, err)
	assert.Equal(t, 58.0, body.Totals.USD)
	another := beta
	another.ServerID = "run-3"
	u.SetSpend("s2", another, nil, now)
	assert.Equal(t, []string{"s2"}, u.toBackfill(now.Add(time.Minute)), "another run is tried at once")
}

// Run backfills a new scope once woken.
func TestRun(t *testing.T) {
	now := time.Now()
	u, db := open(t, t.TempDir(), now)
	defer func() { require.NoError(t, db.Close()) }()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	called := make(chan string, 4)
	go func() {
		defer close(done)
		u.Run(ctx, func(_ context.Context, id string, _, _ time.Time) (instanceapi.SpendHistory, error) {
			called <- id
			return instanceapi.SpendHistory{Scope: "s1"}, nil
		}, quartz.NewReal())
	}()
	u.SetSpend("s1", alpha, nil, now)
	select {
	case id := <-called:
		assert.Equal(t, "a1", id)
	case <-time.After(10 * time.Second):
		t.Fatal("no backfill")
	}
	cancel()
	<-done
}

// The route answers JSON or CSV, and refuses what it doesn't take.
func TestGetHistory(t *testing.T) {
	now := time.Now()
	u, db := open(t, t.TempDir(), now)
	defer func() { require.NoError(t, db.Close()) }()
	u.SetSpend("s1", alpha, []instanceapi.SummaryHour{
		{Hour: now.Truncate(time.Hour), USD: 1.5, Tokens: tokens(1, 2, 3, 4), Models: []instanceapi.SummaryModelSpend{
			{Provider: "default", Model: "m, with a comma", USD: 1.5, Tokens: tokens(1, 2, 3, 4)},
		}},
	}, now)
	r := chi.NewRouter()
	u.Mount(r, func() (time.Time, map[string]Working) { return now, nil })
	get := func(query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/usage/history?"+query, nil))
		return w
	}
	for _, bad := range []string{"range=2d", "by=color", "tz=Nowhere/City", "format=xml"} {
		assert.Equal(t, http.StatusBadRequest, get(bad).Code, bad)
	}
	ok := get("range=7d&by=model")
	require.Equal(t, http.StatusOK, ok.Code)
	assert.Contains(t, ok.Body.String(), `"by":"model"`)

	csv := get("range=7d&by=model&format=csv")
	require.Equal(t, http.StatusOK, csv.Code)
	assert.Equal(t, "text/csv; charset=utf-8", csv.Header().Get("Content-Type"))
	assert.Contains(t, csv.Header().Get("Content-Disposition"), "attachment; filename=\"tendyard-usage-")
	lines := strings.Split(strings.TrimSpace(csv.Body.String()), "\n")
	require.Len(t, lines, 2)
	assert.Equal(t, "date,model,label,usd,input_tokens,output_tokens,cache_write_tokens,cache_read_tokens,total_tokens,work_seconds", lines[0])
	assert.Contains(t, lines[1], `,"m, with a comma","m, with a comma",1.5,1,2,3,4,10,0`)

	plain := get("range=7d&format=csv")
	assert.Len(t, strings.Split(strings.TrimSpace(plain.Body.String()), "\n"), 8, "a row a day")
}

// A hub without a database keeps nothing and says so.
func TestNoDatabase(t *testing.T) {
	u, err := New(nil, nil, time.Now())
	require.NoError(t, err)
	u.SetSpend("s1", alpha, nil, time.Now())
	u.AddWork(alpha, time.Now().Add(-time.Hour), time.Now(), time.Now())
	r := chi.NewRouter()
	u.Mount(r, noWork)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/usage/history", nil))
	assert.Equal(t, http.StatusNotFound, w.Code)
	require.NoError(t, u.Close())
}
