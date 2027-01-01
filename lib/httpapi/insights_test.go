package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/insights"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/logctx"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/nativetest"
	"github.com/coder/agentapi/lib/statedb"
	"github.com/coder/agentapi/lib/webhook"
)

// fakeHub takes webhook deliveries, checks their signature, and answers an
// insights.batch with enabled.
type fakeHub struct {
	mu      sync.Mutex
	enabled bool
	batches []insights.Batch
	bad     int
}

func (h *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	// The server's clock is a mock: checked at the time it signed.
	signed, _ := strconv.ParseInt(r.Header.Get(instanceapi.HeaderTimestamp), 10, 64)
	if instanceapi.Verify("hub-secret", r.Header, body, time.Unix(signed, 0)) != nil {
		h.mu.Lock()
		h.bad++
		h.mu.Unlock()
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	if r.Header.Get(instanceapi.HeaderEvent) != instanceapi.EventInsightsBatch {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var event struct {
		Data insights.Batch `json:"data"`
	}
	_ = json.Unmarshal(body, &event)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.batches = append(h.batches, event.Data)
	_ = json.NewEncoder(w).Encode(insights.BatchAnswer{Enabled: h.enabled})
}

func (h *fakeHub) taken() []insights.Batch {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]insights.Batch{}, h.batches...)
}

func postInsights(t *testing.T, srv *Server, events ...insights.Event) bool {
	t.Helper()
	data, err := json.Marshal(map[string]any{"events": events})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/insights", bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var answer struct {
		Enabled bool `json:"enabled"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &answer))
	return answer.Enabled
}

// Without a hub the instance keeps nothing, and tells the page.
func TestInsightsWithoutHub(t *testing.T) {
	t.Parallel()
	srv, _ := newQuietNativeServer(t, nil)
	assert.False(t, postInsights(t, srv, insights.Event{Name: "copy.markdown"}))
	srv.insights.mu.Lock()
	defer srv.insights.mu.Unlock()
	assert.Zero(t, srv.insights.agg.Len())
}

// With a hub the instance counts the chat's events and what it sees of its
// agent, sends them signed, and stops once the hub's insights are off.
func TestInsightsToHub(t *testing.T) {
	t.Parallel()
	hub := &fakeHub{enabled: true}
	hubSrv := httptest.NewServer(hub)
	t.Cleanup(hubSrv.Close)
	srv, _ := newQuietNativeServerConfig(t, &nativetest.Factory{}, func(c *ServerConfig) {
		c.Webhook = webhook.Config{URL: hubSrv.URL, Secret: "hub-secret", Events: []string{"instance.*"}}
	})

	framed := true
	assert.True(t, postInsights(t, srv,
		insights.Event{Name: "composer.send", Variant: "queued", Result: insights.ResultDone, Device: insights.DevicePhone, Framed: &framed},
		insights.Event{Name: "composer.send", Variant: "queued", Result: insights.ResultDone, Device: insights.DevicePhone, Framed: &framed},
	))
	// Outside the vocabulary: refused, nothing kept of it.
	for _, bad := range []string{
		`{"events":[{"name":"composer.send","variant":"refactor src/main.go"}]}`,
		`{"events":[{"name":"hub.pin"}]}`,
		`{"events":[{"name":"copy.markdown","text":"hello"}]}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/insights", bytes.NewReader([]byte(bad)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.router.ServeHTTP(rec, req)
		assert.GreaterOrEqual(t, rec.Code, 400, bad)
		assert.Less(t, rec.Code, 500, bad)
	}

	// An approval answered from a framed phone, after 3 s.
	created := time.Now().Add(-3 * time.Second)
	request := agentstate.Request{
		ID: "r1", Kind: agentstate.RequestKindApproval, Title: "rm -rf build", CreatedAt: created,
		Options: []agentstate.RequestOption{{ID: "yes", Kind: agentstate.OptionKindAllow}, {ID: "no", Kind: agentstate.OptionKindDeny}},
	}
	// The observer reads the emitter from the start.
	require.Eventually(t, func() bool { return srv.emitter.Subscribers() >= 1 }, 5*time.Second, 10*time.Millisecond)
	srv.emitter.EmitRequest(agentstate.RequestState{Request: request, Status: agentstate.RequestStatusPending})
	srv.insights.answeredBy("r1", "phone,framed")
	closed := created.Add(3 * time.Second)
	srv.emitter.EmitRequest(agentstate.RequestState{Request: request, Status: agentstate.RequestStatusResolved, Response: &agentstate.Response{OptionID: "yes"}, ClosedAt: &closed})
	require.Eventually(t, func() bool {
		srv.insights.mu.Lock()
		defer srv.insights.mu.Unlock()
		return srv.insights.agg.Len() == 2
	}, 5*time.Second, 10*time.Millisecond)

	srv.insights.flush(t.Context())
	batches := hub.taken()
	require.Len(t, batches, 1)
	rows := batches[0].Rows
	require.Len(t, rows, 2)
	require.NoError(t, insights.ValidateRows(rows, 10, insights.SurfaceChat, insights.SurfaceInstance))
	assert.Equal(t, insights.EventName("composer.send"), rows[0].Name)
	assert.Equal(t, int64(2), rows[0].Count)
	assert.Equal(t, insights.Agent("claude"), rows[0].Agent, "the instance names its agent")
	assert.Equal(t, "framed", rows[0].Framed)
	wait := rows[1]
	assert.Equal(t, insights.EventName("request.wait"), wait.Name)
	assert.Equal(t, insights.SurfaceInstance, wait.Surface)
	assert.Equal(t, insights.ResultApprove, wait.Result)
	assert.Equal(t, insights.DevicePhone, wait.Device)
	assert.Equal(t, int64(3000), wait.SumMS)
	assert.Zero(t, hub.bad)

	// Nothing new: nothing sent.
	srv.insights.flush(t.Context())
	assert.Len(t, hub.taken(), 1)

	// The hub turns them off: the batch after says so, and the instance
	// drops from then on, and asks again with an empty batch.
	hub.mu.Lock()
	hub.enabled = false
	hub.mu.Unlock()
	assert.True(t, postInsights(t, srv, insights.Event{Name: "terminal.open"}))
	srv.insights.flush(t.Context())
	assert.False(t, postInsights(t, srv, insights.Event{Name: "terminal.open"}))
	hub.mu.Lock()
	hub.enabled = true
	hub.mu.Unlock()
	srv.insights.flush(t.Context())
	taken := hub.taken()
	require.Len(t, taken, 3)
	assert.Empty(t, taken[2].Rows, "asked again without rows")
	assert.True(t, postInsights(t, srv, insights.Event{Name: "terminal.open"}), "on again")
}

// A login the agent waits for counts once: not again after a restart of
// AgentAPI, until the agent was up in between. The error that asks for it
// doesn't count as an error besides.
func TestInsightsCountALoginOnce(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "state.db")
	hub := httptest.NewServer(&fakeHub{enabled: true})
	t.Cleanup(hub.Close)
	login := &native.LoginRequiredError{Login: agentstate.LoginRequired{Agent: "claude", Command: "claude auth login", Message: "Claude Code isn't logged in."}}
	// run serves the conversation in path until its agent waits for a login,
	// or is up, then stops, and returns what it counted.
	run := func(signedIn bool) map[insights.EventName]int64 {
		t.Helper()
		db, err := statedb.Open(path, nil)
		require.NoError(t, err)
		factory := &nativetest.Factory{Configure: func(a *nativetest.Adapter) {
			if !signedIn {
				a.StartErr = login
			}
		}}
		srv, err := NewServer(logctx.WithLogger(t.Context(), slog.New(slog.DiscardHandler)), ServerConfig{
			AgentType: instanceapi.AgentTypeClaude, Native: NativeConfig{Factory: factory.New}, ChatBasePath: "/chat",
			AllowedHosts: []string{"*"}, AllowedOrigins: []string{"*"}, Clock: quartz.NewMock(t), StateDB: db, CWD: "/work",
			Webhook: webhook.Config{URL: hub.URL, Secret: "hub-secret", Events: []string{"instance.*"}},
		})
		require.NoError(t, err)
		if signedIn {
			require.Eventually(t, srv.native.Idle, 5*time.Second, 5*time.Millisecond)
		} else {
			require.Eventually(t, func() bool { return len(errorMessages(srv.emitter)) == 1 }, 5*time.Second, 5*time.Millisecond)
			require.NotNil(t, srv.native.LoginRequired())
		}
		// Counted after what came before it.
		srv.emitter.EmitError("a marker", conv.ErrorLevelError)
		counted := map[insights.EventName]int64{}
		require.Eventually(t, func() bool {
			srv.insights.mu.Lock()
			defer srv.insights.mu.Unlock()
			for _, row := range srv.insights.agg.Drain() {
				counted[row.Name] += row.Count
			}
			return counted["agent.error"] > 0
		}, 5*time.Second, 5*time.Millisecond)
		require.NoError(t, srv.Stop(context.Background()))
		require.NoError(t, db.Close())
		return counted
	}
	needed := map[insights.EventName]int64{"agent.login_required": 1, "agent.error": 1}
	nothing := map[insights.EventName]int64{"agent.error": 1}
	assert.Equal(t, needed, run(false), "the login, and the marker alone")
	assert.Equal(t, nothing, run(false), "the same login after a restart")
	assert.Equal(t, nothing, run(true), "signed in")
	assert.Equal(t, needed, run(false), "signed out again")
}

func TestParseClientHint(t *testing.T) {
	hint, ok := parseClientHint("desktop,standalone")
	require.True(t, ok)
	assert.Equal(t, insights.DeviceDesktop, hint.device)
	assert.False(t, *hint.framed)
	for _, bad := range []string{"", "phone", "tablet,framed", "phone,maybe", "phone,framed,extra"} {
		_, ok := parseClientHint(bad)
		assert.False(t, ok, bad)
	}
}

func TestRequestResult(t *testing.T) {
	options := []agentstate.RequestOption{{ID: "a", Kind: agentstate.OptionKindAllowAlways}, {ID: "d", Kind: agentstate.OptionKindDeny}}
	resolved := func(r agentstate.Response) agentstate.RequestState {
		return agentstate.RequestState{Request: agentstate.Request{Options: options}, Status: agentstate.RequestStatusResolved, Response: &r}
	}
	assert.Equal(t, insights.ResultApprove, requestResult(resolved(agentstate.Response{OptionID: "a"})))
	assert.Equal(t, insights.ResultDeny, requestResult(resolved(agentstate.Response{OptionID: "d"})))
	assert.Equal(t, insights.ResultAnswer, requestResult(resolved(agentstate.Response{Answers: map[string][]string{"q": {"x"}}})))
	assert.Equal(t, insights.ResultCancel, requestResult(agentstate.RequestState{Status: agentstate.RequestStatusExpired}))
}
