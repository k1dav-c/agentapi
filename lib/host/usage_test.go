package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/sessions"
	"github.com/coder/agentapi/lib/userconfig"
)

// claudeLog writes a Claude Code session log in config's projects: a
// prompt in cwd, then a call of output tokens at each of times.
func claudeLog(t *testing.T, config, cwd, session string, times ...time.Time) {
	t.Helper()
	dir := filepath.Join(config, "projects", strings.ReplaceAll(cwd, "/", "-"))
	require.NoError(t, os.MkdirAll(dir, 0o700))
	lines := []string{fmt.Sprintf(`{"type":"user","timestamp":%q,"sessionId":%q,"cwd":%q,"message":{"role":"user","content":"Go"}}`,
		times[0].Add(-time.Second).Format(time.RFC3339Nano), session, cwd)}
	for i, at := range times {
		lines = append(lines, fmt.Sprintf(`{"type":"assistant","timestamp":%q,"sessionId":%q,"cwd":%q,"requestId":"req_%s_%d","message":{"id":"msg_%s_%d","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":1000}}}`,
			at.Format(time.RFC3339Nano), session, cwd, session, i, session, i))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, session+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600))
}

// usageHub is a hub's usage history that takes the reporter's reports at
// now, as POST /api/usage/report does.
type usageHub struct {
	u       *usage.Usage
	live    map[string]bool
	reports int
}

func newUsageHub(t *testing.T, now time.Time) *usageHub {
	t.Helper()
	db, err := hubdb.Open(filepath.Join(t.TempDir(), hubdb.FileName), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	u, err := usage.New(db, nil, now)
	require.NoError(t, err)
	t.Cleanup(func() { _ = u.Close(); _ = db.Close() })
	return &usageHub{u: u, live: map[string]bool{}}
}

func (h *usageHub) reporter(machine string, homes []agentHome, now time.Time) *Reporter {
	return &Reporter{
		post: func(_ context.Context, report hostapi.UsageReport) (hostapi.UsageReportResponse, error) {
			h.reports++
			return h.u.Report(report.Machine, report.Scopes, func(s string) bool { return h.live[s] }, now), nil
		},
		homes:    func() []agentHome { return homes },
		machine:  machine,
		logger:   slog.New(slog.DiscardHandler),
		now:      func() time.Time { return now },
		workdirs: map[agentHome]*sessions.Workdirs{},
		stores:   map[string]*sessions.Store{},
	}
}

// totalUSD is what the hub's history counts over the last 30 days.
func totalUSD(t *testing.T, h *usageHub, now time.Time) float64 {
	t.Helper()
	var body struct {
		Totals usage.UsageFigures `json:"totals"`
	}
	usageHistory(t, h.u, now, &body)
	return body.Totals.USD
}

// The machine's report has the directory of a Tendyard instance under the
// instance's scope, which the hub then counts once, and a directory
// without one as a scope of its own; days before the hub's hours come in
// a second report.
func TestUsageReportCountsEachScopeOnce(t *testing.T) {
	now := time.Now().UTC()
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	claudeLog(t, config, "/w/app", "s1", now.Add(-2*time.Hour), now.Add(-10*24*time.Hour))
	claudeLog(t, config, "/w/scratch", "s2", now.Add(-time.Hour))
	hub := newUsageHub(t, now)

	// The instance in /w/app reports first.
	instance, err := sessions.New("claude", "/w/app", sessions.Config{})
	require.NoError(t, err)
	costs, err := instance.Costs()
	require.NoError(t, err)
	hub.u.SetSpend(instance.SpendScope(), usage.Subject{ID: "i1", Name: "app", Machine: "dev-a", Agent: instanceapi.AgentTypeClaude},
		sessions.SpendOf(costs.Total, now, 25).Hours, now)
	call := costs.Total.USD / 2

	r := hub.reporter("dev-a", []agentHome{{agent: "claude", home: config}}, now)
	require.NoError(t, r.report(context.Background()))
	assert.Equal(t, 2, hub.reports, "the scopes, then their days")
	assert.InDelta(t, 3*call, totalUSD(t, hub, now), 1e-9, "the instance's hour once, the old day, the outside directory")

	// Again, the instance connected: nothing changes.
	hub.live[instance.SpendScope()] = true
	require.NoError(t, r.report(context.Background()))
	assert.InDelta(t, 3*call, totalUSD(t, hub, now), 1e-9)

	machines := hub.u.Machines(now)
	require.Len(t, machines, 1)
	require.Len(t, machines[0].Scopes, 2)
	dirs := []string{machines[0].Scopes[0].Directory, machines[0].Scopes[1].Directory}
	assert.ElementsMatch(t, []string{"app", "scratch"}, dirs)
}

// An account's own logs are a scope of their own; one that shares the
// default's logs isn't read twice.
func TestMachineHomesOfAccounts(t *testing.T) {
	now := time.Now().UTC()
	def, codex, pi, root := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", def)
	t.Setenv("CODEX_HOME", codex)
	t.Setenv("PI_CODING_AGENT_DIR", pi)
	require.NoError(t, os.MkdirAll(filepath.Join(def, "projects"), 0o700))
	shared := filepath.Join(root, "claude", "shared")
	own := filepath.Join(root, "claude", "own")
	require.NoError(t, os.MkdirAll(shared, 0o700))
	require.NoError(t, os.Symlink(filepath.Join(def, "projects"), filepath.Join(shared, "projects")))
	claudeLog(t, def, "/w/app", "s1", now.Add(-time.Hour))
	claudeLog(t, own, "/w/app", "s2", now.Add(-time.Hour), now.Add(-2*time.Hour))

	homes := machineHomes(root)
	assert.Equal(t, []agentHome{{"claude", def}, {"claude", own}, {"codex", codex}, {"pi", pi}}, homes)

	hub := newUsageHub(t, now)
	r := hub.reporter("dev-a", homes, now)
	require.NoError(t, r.report(context.Background()))
	machines := hub.u.Machines(now)
	require.Len(t, machines, 1)
	require.Len(t, machines[0].Scopes, 2, "/w/app of each account's logs")
	assert.NotEqual(t, machines[0].Scopes[0].WeekUSD, machines[0].Scopes[1].WeekUSD)
}

// usageHistory reads GET /api/usage/history?range=30d of u into body.
func usageHistory(t *testing.T, u *usage.Usage, now time.Time, body any) {
	t.Helper()
	r := chi.NewRouter()
	u.Mount(r, func() (time.Time, map[string]usage.Working) { return now, nil })
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/usage/history?range=30d", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), body))
}

// The report goes to the hub signed with the key agentapi hub join or
// rotate wrote last; a hub that doesn't take reports says so.
func TestPostUsage(t *testing.T) {
	var key string
	var machines []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != hostapi.UsageReportPath {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if err := instanceapi.Verify(key, r.Header, body, time.Now()); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		assert.Equal(t, "host~dev-a", r.Header.Get(instanceapi.HeaderInstance))
		assert.NotEmpty(t, r.Header.Get(instanceapi.HeaderDelivery))
		var report hostapi.UsageReport
		assert.NoError(t, json.Unmarshal(body, &report))
		machines = append(machines, report.Machine)
		_ = json.NewEncoder(w).Encode(hostapi.UsageReportResponse{})
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "config.yaml")
	r := New(Config{Path: path}, slog.New(slog.DiscardHandler))
	r.machine = "dev-a"
	r.readHub()
	assert.False(t, r.config.HasHub(), "no file, no hub yet")

	for _, key = range []string{"shared", "amk1_new"} {
		require.NoError(t, userconfig.Save(path, userconfig.Config{"webhook-url": srv.URL + "/hooks", "webhook-secret": key}))
		r.readHub()
		_, err := r.postUsage(context.Background(), hostapi.UsageReport{Machine: "dev-a"})
		require.NoError(t, err)
	}
	assert.Equal(t, []string{"dev-a", "dev-a"}, machines)

	require.NoError(t, os.Remove(path))
	r.readHub()
	assert.Equal(t, "amk1_new", r.config.HubSecret, "a file that is gone keeps the key it had")

	r.config.HubURL = srv.URL + "/elsewhere/hooks"
	_, err := r.postUsage(context.Background(), hostapi.UsageReport{Machine: "dev-a"})
	assert.ErrorContains(t, err, "the hub answered 404")
}
