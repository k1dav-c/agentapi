package hub_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/instanceapi"
)

// A launcher's host.* event joins its machine to the dispatch, the
// dispatch token starts work on it and nothing else, and the job's task
// events add up its cost once the hub reads the job's AgentAPI on the
// machine.
func TestHubDispatch(t *testing.T) {
	// The job's AgentAPI, which the launcher starts.
	instSrv, _ := startInstanceOn(t, nil, "pve~acme~widget~3")
	var summary instanceapi.SummaryBody
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, instSrv.URL+"/summary", instanceToken, nil, &summary))
	serverID := summary.Instance.ServerID
	require.NotEmpty(t, serverID)
	var starts atomic.Int32
	launcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer launcher-token" || r.Method != http.MethodPost || r.URL.Path != "/jobs" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		starts.Add(1)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(hostapi.StartResponse{Job: hostapi.JobInfo{Key: "acme/widget#3", Agent: "claude", InstanceID: "pve~acme~widget~3", ServerID: serverID, State: hostapi.JobRunning}, Created: true})
	}))
	defer launcher.Close()

	dir := t.TempDir()
	d, err := dispatch.New(dispatch.Config{StatePath: filepath.Join(dir, "dispatch.json"), AppPath: filepath.Join(dir, "github-app.json"), Secret: hubSecret, DispatchToken: "dispatch-token", AllowLoopback: true})
	require.NoError(t, err)
	// Stops its writes before the directory is removed.
	t.Cleanup(d.Close)
	config := following("")
	config.Dispatch = d
	srv := startHubWith(t, config, true)
	// The page's stream has the machines and jobs, and each change.
	events := openEvents(t, srv.URL+"/api/events")
	assert.Equal(t, "instances", next(t, events).event)
	assert.Equal(t, "favorites", next(t, events).event)
	first := next(t, events)
	assert.Equal(t, "dispatch", first.event)
	assert.JSONEq(t, `{"jobs": [], "hosts": []}`, first.data)
	board := func() dispatch.Board {
		t.Helper()
		e := next(t, events)
		require.Equal(t, "dispatch", e.event)
		var b dispatch.Board
		require.NoError(t, json.Unmarshal([]byte(e.data), &b))
		return b
	}

	event := map[string]any{
		"id": "host-1", "type": hostapi.EventHostStarted, "created_at": time.Now(),
		"instance": map[string]any{"id": "host~pve", "server_id": "run-1"},
		"data": hostapi.HostEventData{
			HostInfo: hostapi.HostInfo{Hostname: "pve", URL: launcher.URL, Repos: []string{"acme/widget"}, Agents: []string{"claude"}, DefaultAgent: "claude", MaxJobs: 2},
			Token:    "launcher-token", HeartbeatSeconds: 60,
		},
	}
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, srv.URL, event, "wrong", time.Now()))
	assert.Equal(t, http.StatusNoContent, postEvent(t, srv.URL, event, hubSecret, time.Now()))
	joined := board()
	require.Len(t, joined.Hosts, 1)
	assert.Equal(t, "pve", joined.Hosts[0].Hostname)

	var hosts struct {
		Hosts []dispatch.Host `json:"hosts"`
	}
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodGet, srv.URL+"/api/hosts", "dispatch-token", nil, nil))
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, srv.URL+"/api/hosts", hubToken, nil, &hosts))
	require.Len(t, hosts.Hosts, 1)
	assert.True(t, hosts.Hosts[0].Online)
	assert.Empty(t, hosts.Hosts[0].Token, "the launcher's token stays on the hub")

	start := dispatch.Request{Action: dispatch.ActionStart, Repo: "acme/widget", Issue: 3}
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodPost, srv.URL+"/api/dispatch", "wrong", start, nil))
	var resp dispatch.Response
	require.Equal(t, http.StatusCreated, request(t, http.MethodPost, srv.URL+"/api/dispatch", "dispatch-token", start, &resp))
	assert.Equal(t, "pve", resp.Job.Host)
	assert.Equal(t, dispatch.JobStarting, resp.Job.State, "the launcher starts it after the answer")
	// The stream says when it works.
	for b := board(); len(b.Jobs) == 0 || b.Jobs[0].State != dispatch.JobWorking; b = board() {
	}
	assert.Equal(t, int32(1), starts.Load())
	// A signed-in browser dispatches too.
	require.Equal(t, http.StatusOK, request(t, http.MethodPost, srv.URL+"/api/dispatch", hubToken, start, &resp))
	// The year in review counts the job once, and its pull request.
	link := dispatch.Request{Action: dispatch.ActionLinkPR, Repo: "acme/widget", Issue: 3, PRURL: "https://github.com/acme/widget/pull/4"}
	require.Equal(t, http.StatusOK, request(t, http.MethodPost, srv.URL+"/api/dispatch", "dispatch-token", link, nil))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		var wrapped struct {
			Dispatch struct {
				Issues       int `json:"issues"`
				PullRequests int `json:"pull_requests"`
			} `json:"dispatch"`
		}
		require.Equal(c, http.StatusOK, request(t, http.MethodGet, srv.URL+"/api/wrapped", hubToken, nil, &wrapped))
		assert.Equal(c, 1, wrapped.Dispatch.Issues)
		assert.Equal(c, 1, wrapped.Dispatch.PullRequests)
	}, 5*time.Second, 20*time.Millisecond)
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodGet, srv.URL+"/api/instances", "dispatch-token", nil, nil))

	task := func(id string) map[string]any {
		return map[string]any{
			"id": id, "type": "task.completed", "created_at": time.Now(),
			"instance": map[string]any{"id": "pve~acme~widget~3", "server_id": serverID},
			"data":     map[string]any{"duration_seconds": 42, "cost": map[string]any{"usd": 0.3}},
		}
	}
	run := func() dispatch.Run {
		t.Helper()
		var jobs struct {
			Jobs []dispatch.Job `json:"jobs"`
		}
		require.Equal(t, http.StatusOK, request(t, http.MethodGet, srv.URL+"/api/jobs", hubToken, nil, &jobs))
		require.Len(t, jobs.Jobs, 1)
		require.Len(t, jobs.Jobs[0].Runs, 1)
		return jobs.Jobs[0].Runs[0]
	}
	// The event names the job's instance and run, signed with the secret
	// every machine has; until the hub reads that instance on the job's
	// machine, it is anyone's.
	assert.Equal(t, http.StatusNoContent, postEvent(t, srv.URL, task("task-1"), hubSecret, time.Now()))
	assert.Zero(t, run().Cost.Tasks)
	assert.True(t, run().Missed)

	joinInstance(t, srv.URL, instSrv.URL)
	assert.Equal(t, http.StatusNoContent, postEvent(t, srv.URL, task("task-2"), hubSecret, time.Now()))
	assert.InDelta(t, 0.3, run().Cost.USD, 1e-9)
	assert.Equal(t, 1, run().Cost.Tasks)
}

// A job's AgentAPI takes the token its machine's launcher made, which the
// launcher's events give the hub: the hub's --instance-token needn't be it.
// Another AgentAPI that claims the job's ID elsewhere doesn't get it.
func TestHubSendsAJobItsLaunchersToken(t *testing.T) {
	instSrv, _ := startInstanceOn(t, nil, "pve~acme~widget~3")
	var summary instanceapi.SummaryBody
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, instSrv.URL+"/summary", instanceToken, nil, &summary))
	launcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(hostapi.StartResponse{Job: hostapi.JobInfo{Key: "acme/widget#3", Agent: "claude", InstanceID: "pve~acme~widget~3", ServerID: summary.Instance.ServerID, State: hostapi.JobRunning}, Created: true})
	}))
	defer launcher.Close()
	dir := t.TempDir()
	d, err := dispatch.New(dispatch.Config{StatePath: filepath.Join(dir, "dispatch.json"), Secret: hubSecret, DispatchToken: "dispatch-token", AllowLoopback: true})
	require.NoError(t, err)
	// Stops its writes before the directory is removed.
	t.Cleanup(d.Close)
	config := following("")
	config.InstanceToken = "not-the-launchers"
	config.Dispatch = d
	srv := startHubWith(t, config, true)

	event := map[string]any{
		"id": "host-1", "type": hostapi.EventHostStarted, "created_at": time.Now(),
		"instance": map[string]any{"id": "host~pve", "server_id": "run-1"},
		"data": hostapi.HostEventData{
			HostInfo:      hostapi.HostInfo{Hostname: "pve", URL: launcher.URL, Repos: []string{"acme/widget"}, Agents: []string{"claude"}, DefaultAgent: "claude", MaxJobs: 2},
			Token:         "launcher-token",
			InstanceToken: instanceToken,
		},
	}
	require.Equal(t, http.StatusNoContent, postEvent(t, srv.URL, event, hubSecret, time.Now()))
	var hosts struct {
		Hosts []json.RawMessage `json:"hosts"`
	}
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, srv.URL+"/api/hosts", hubToken, nil, &hosts))
	require.Len(t, hosts.Hosts, 1)
	assert.NotContains(t, string(hosts.Hosts[0]), instanceToken, "the token stays on the hub")
	start := dispatch.Request{Action: dispatch.ActionStart, Repo: "acme/widget", Issue: 3}
	require.Equal(t, http.StatusCreated, request(t, http.MethodPost, srv.URL+"/api/dispatch", "dispatch-token", start, nil))
	require.Eventually(t, func() bool { return d.Jobs()[0].InstanceID == "pve~acme~widget~3" }, 10*time.Second, 20*time.Millisecond)

	joined := joinInstance(t, srv.URL, instSrv.URL)
	assert.Equal(t, "pve~acme~widget~3", joined.ID)
	assert.Equal(t, http.StatusOK, request(t, http.MethodGet, srv.URL+"/i/pve~acme~widget~3/status", hubToken, nil, nil), "the proxy sends it too")

	// The job's ID at a URL on another host than the launcher's.
	assert.Empty(t, d.InstanceToken("pve~acme~widget~3", "http://10.9.9.9:4100"))
	assert.Equal(t, instanceToken, d.InstanceToken("pve~acme~widget~3", instSrv.URL))
	assert.Empty(t, d.InstanceToken("pve:3284", instSrv.URL), "not a job's")
}
