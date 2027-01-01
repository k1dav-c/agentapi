package insights

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/insights"
)

func open(t *testing.T, dir string, now time.Time) (*Insights, *hubdb.DB) {
	t.Helper()
	db, err := hubdb.Open(filepath.Join(dir, hubdb.FileName), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	in, err := New(db, now)
	require.NoError(t, err)
	return in, db
}

func durationRow(day, kind string, result insights.Result, device insights.Device, durations ...int64) insights.Row {
	var f insights.Figures
	for _, d := range durations {
		f.Add(&d)
	}
	r := insights.RowOf(insights.Key{Day: day, Name: "request.wait", Surface: insights.SurfaceInstance, Device: device, Result: result, Variant: kind}, f)
	return r
}

// The rows add up, survive a restart, and go once 90 days old; the switch
// survives too.
func TestInsightsKeepAndPrune(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	in, db := open(t, dir, now)
	notified := 0
	in.Notify(func() { notified++ })
	old := insights.Day(now.Add(-89 * 24 * time.Hour))
	rows := []insights.Row{
		{Day: insights.Day(now), Name: "copy.markdown", Surface: insights.SurfaceChat, Device: insights.DevicePhone, Count: 2},
		{Day: old, Name: "terminal.open", Surface: insights.SurfaceChat, Count: 1},
		{Day: insights.Day(now.Add(-100 * 24 * time.Hour)), Name: "terminal.open", Surface: insights.SurfaceChat, Count: 7},
	}
	assert.True(t, in.Ingest(rows, now))
	assert.True(t, in.Ingest(rows[:1], now))
	assert.True(t, in.Record([]insights.Event{{Name: "hub.pin", Variant: "pin", Device: insights.DeviceDesktop}}, now))
	assert.Equal(t, 3, notified)
	in.SetEnabled(false)
	assert.False(t, in.Ingest(rows, now), "off takes nothing")
	assert.False(t, in.Record([]insights.Event{{Name: "hub.pin"}}, now))
	require.NoError(t, in.Close())
	require.NoError(t, db.Close())

	again, db := open(t, dir, now)
	assert.False(t, again.Enabled(), "the switch stays")
	got := again.rowsSince("")
	require.Len(t, got, 3, "the day past 90 days never went in")
	assert.Equal(t, int64(4), got[1].Count, "today's copies added up")
	assert.Equal(t, insights.EventName("hub.pin"), got[2].Name)
	assert.Equal(t, insights.SurfaceHub, got[2].Surface)
	require.NoError(t, again.Close())
	require.NoError(t, db.Close())

	// Two days later the 89-day-old row is past 90 days, and goes.
	later := now.Add(2 * 24 * time.Hour)
	third, db := open(t, dir, later)
	defer func() { require.NoError(t, db.Close()) }()
	got = third.rowsSince("")
	require.Len(t, got, 2)
	for _, r := range got {
		assert.NotEqual(t, old, r.Day)
	}
	require.NoError(t, third.Close())
	var n int
	require.NoError(t, db.SQL().QueryRow("SELECT count(*) FROM insights_days").Scan(&n))
	assert.Equal(t, 2, n, "pruned in the database too")
}

// Rows of an event that left the vocabulary, which the database has until
// their day is pruned, don't show.
func TestInsightsSkipGoneEvents(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	_, db := open(t, dir, now)
	for _, name := range []string{"hub.dispatch_start", "hub.pin"} {
		_, err := db.SQL().Exec("INSERT INTO insights_days (day, name, surface, device, framed, agent, result, variant, error, count, sum_ms, buckets) VALUES ('2026-12-20', ?, 'hub', 'desktop', '', '', '', '', '', 3, 0, '')", name)
		require.NoError(t, err)
	}
	require.NoError(t, db.Close())
	in, db := open(t, dir, now)
	defer func() { require.NoError(t, db.Close()) }()
	body := in.Summary("7d", now)
	assert.Equal(t, int64(3), body.Total)
	require.Len(t, body.Features, 1)
	assert.Equal(t, "hub.pin", body.Features[0].Name)
	assert.Len(t, in.OfDay("2026-12-20"), 1)
}

func TestInsightsSummary(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	in, err := New(nil, now)
	require.NoError(t, err)
	today := insights.Day(now)
	framed := true
	in.Ingest([]insights.Row{
		{Day: today, Name: "composer.send", Surface: insights.SurfaceChat, Device: insights.DevicePhone, Framed: "framed", Variant: "direct", Result: insights.ResultDone, Count: 5},
		{Day: today, Name: "composer.send", Surface: insights.SurfaceChat, Device: insights.DeviceDesktop, Framed: "standalone", Variant: "direct", Result: insights.ResultError, Error: insights.ErrorNetwork, Count: 2},
		{Day: today, Name: "dialog.open", Surface: insights.SurfaceChat, Variant: "add_account", Count: 4},
		{Day: today, Name: "dialog.end", Surface: insights.SurfaceChat, Variant: "add_account", Result: insights.ResultDone, Count: 1},
		{Day: today, Name: "dialog.end", Surface: insights.SurfaceChat, Variant: "add_account", Result: insights.ResultCancel, Count: 3},
		{Day: today, Name: "agent.limit_stop", Surface: insights.SurfaceInstance, Agent: "claude", Count: 2},
		{Day: today, Name: "instance.update", Surface: insights.SurfaceInstance, Result: insights.ResultError, Error: insights.ErrorDownload, Count: 1},
		{Day: today, Name: "agent_cli.update", Surface: insights.SurfaceInstance, Result: insights.ResultDone, Count: 9},
		durationRow(today, "approval", insights.ResultApprove, insights.DevicePhone, 500, 800, 2_000),
		durationRow(today, "approval", insights.ResultDeny, "", 40_000),
		// Before the range.
		{Day: insights.Day(now.Add(-10 * 24 * time.Hour)), Name: "terminal.open", Surface: insights.SurfaceChat, Count: 1},
	}, now)
	in.Record([]insights.Event{{Name: "hub.open_agent", Agent: "codex", Device: insights.DeviceDesktop, Framed: &framed}}, now)

	body := in.Summary("7d", now)
	assert.True(t, body.Enabled)
	assert.Equal(t, insights.Day(now.Add(-6*24*time.Hour)), body.From)
	assert.Equal(t, int64(5+2+4+1+3+1), body.Total)
	assert.Equal(t, int64(5), body.Devices.Phone)
	assert.Equal(t, int64(3), body.Devices.Desktop)
	assert.Equal(t, int64(5), body.Framing.Framed)
	assert.Equal(t, int64(2), body.Framing.Standalone)
	require.NotEmpty(t, body.Features)
	assert.Equal(t, InsightsFeature{Name: "composer.send", Surface: insights.SurfaceChat, Count: 7, Phone: 5, Desktop: 2}, body.Features[0])
	assert.Contains(t, body.Unused, InsightsUnused{Name: "terminal.open", Surface: insights.SurfaceChat}, "used only before the range")
	assert.NotContains(t, body.Unused, InsightsUnused{Name: "hub.open_agent", Surface: insights.SurfaceHub})
	for _, u := range body.Unused {
		assert.NotEqual(t, insights.SurfaceInstance, u.Surface)
	}
	assert.Equal(t, []InsightsFunnel{{Dialog: "add_account", Opened: 4, Done: 1, Cancelled: 3}}, body.Funnels)
	require.Len(t, body.Waits, 3)
	all := body.Waits[0]
	assert.Equal(t, "all", all.By)
	assert.Equal(t, int64(4), all.Count)
	assert.Equal(t, int64(3), all.Approve)
	assert.Equal(t, int64(1), all.Deny)
	assert.Equal(t, int64(1_000), all.P50MS)
	assert.Equal(t, int64(30_000+30_000*6/10), all.P90MS)
	assert.Equal(t, "phone", body.Waits[1].By)
	assert.Equal(t, "unknown", body.Waits[2].By)
	assert.Equal(t, []InsightsErrorRow{{Name: "composer.send", Surface: insights.SurfaceChat, Variant: "direct", Error: insights.ErrorNetwork, Count: 2}}, body.Errors)
	assert.Equal(t, []InsightsFriction{
		{Name: "agent.limit_stop", Count: 2},
		{Name: "instance.update", Error: insights.ErrorDownload, Count: 1},
	}, body.Friction, "updates that went well aren't friction")
}

func serve(t *testing.T, in *Insights, now time.Time) *httptest.Server {
	t.Helper()
	r := chi.NewRouter()
	in.Mount(r, func() time.Time { return now })
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv
}

func post(t *testing.T, url, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, buf.String()
}

func TestInsightsRoutes(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	in, err := New(nil, now)
	require.NoError(t, err)
	srv := serve(t, in, now)

	code, body := post(t, srv.URL+"/api/insights", `{"events":[{"name":"hub.filter","variant":"working","device":"phone"}]}`)
	assert.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"enabled":true}`, body)
	for _, refused := range []string{
		`{"events":[{"name":"hub.filter","variant":"working","title":"my secret repo"}]}`,
		`{"events":[{"name":"hub.filter","variant":"acme/widget"}]}`,
		`{"events":[{"name":"composer.send"}]}`,
		`{"events":[{"name":"hub.filter"}],"user":"me"}`,
	} {
		code, _ := post(t, srv.URL+"/api/insights", refused)
		assert.Equal(t, http.StatusBadRequest, code, refused)
	}

	resp, err := http.Get(srv.URL + "/api/insights?range=7d")
	require.NoError(t, err)
	var summary InsightsBody
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&summary))
	_ = resp.Body.Close()
	assert.Equal(t, int64(1), summary.Total)

	resp, err = http.Get(srv.URL + "/api/insights?range=30d&format=csv")
	require.NoError(t, err)
	var csv bytes.Buffer
	_, _ = csv.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	assert.Equal(t, "text/csv; charset=utf-8", resp.Header.Get("Content-Type"))
	assert.Equal(t, "date,event,surface,device,framed,agent,result,variant,error,count,sum_ms,p50_ms,p90_ms\n2026-12-21,hub.filter,hub,phone,,,,working,,1,0,,\n", csv.String())

	resp, err = http.Get(srv.URL + "/api/insights?range=1y")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	req, err := http.NewRequest(http.MethodPut, srv.URL+"/api/insights/settings", strings.NewReader(`{"enabled":false}`))
	require.NoError(t, err)
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.False(t, in.Enabled())
	code, body = post(t, srv.URL+"/api/insights", `{"events":[{"name":"hub.filter","variant":"working"}]}`)
	assert.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"enabled":false}`, body, "off: dropped")
	assert.Equal(t, int64(1), in.Summary("7d", now).Total)
}

func TestDecodeBatch(t *testing.T) {
	rows, err := DecodeBatch([]byte(`{"rows":[{"day":"2026-12-21","name":"copy.markdown","surface":"chat","count":2}]}`))
	require.NoError(t, err)
	assert.Len(t, rows, 1)
	for _, bad := range []string{
		`{"rows":[{"day":"2026-12-21","name":"copy.markdown","surface":"hub","count":2}]}`,
		`{"rows":[{"day":"2026-12-21","name":"copy.markdown","surface":"chat","count":2,"path":"/etc"}]}`,
		`{"rows":[{"day":"2026-12-21","name":"file.open","variant":"README.md","surface":"chat","count":2}]}`,
	} {
		_, err := DecodeBatch([]byte(bad))
		assert.Error(t, err, bad)
	}
}
