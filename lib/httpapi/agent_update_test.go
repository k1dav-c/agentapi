package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/httpapi"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/native"
)

// fakeCLI stands in for the agent's CLI: its version, and an update that
// installs next, or fails with err, once release (if set) is closed.
type fakeCLI struct {
	mu      sync.Mutex
	version string
	next    string
	err     error
	release chan struct{}
	updates atomic.Int32
}

func (f *fakeCLI) config() httpapi.AgentCLIConfig {
	return httpapi.AgentCLIConfig{
		Version: func(context.Context) string {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.version
		},
		Update: func(ctx context.Context) error {
			f.updates.Add(1)
			f.mu.Lock()
			release := f.release
			f.mu.Unlock()
			if release != nil {
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.err != nil {
				return f.err
			}
			f.version = f.next
			return nil
		},
	}
}

// agentUpdateServer is a native server whose agent's CLI is cli.
type agentUpdateServer struct {
	*nativeServer
	cli *fakeCLI
}

type agentUpdateOptions struct {
	off          bool
	notUpdatable bool
}

func newAgentUpdateServer(t *testing.T, cli *fakeCLI, opts agentUpdateOptions) *agentUpdateServer {
	t.Helper()
	n := newNativeServerConfig(t, nil, func(config *httpapi.ServerConfig) {
		config.Update.Allowed = !opts.off
		config.Native.AgentCLI = cli.config()
		if opts.notUpdatable {
			config.Native.AgentCLI.Update = nil
		}
	})
	u := &agentUpdateServer{nativeServer: n, cli: cli}
	require.Eventually(t, func() bool { return u.agentCLI().Version == cli.version }, 5*time.Second, 5*time.Millisecond)
	// The agent's session, which a restart resumes.
	n.factory.Last().Sink().SessionRef("session-1")
	return u
}

// agentCLI is GET /status's agent_cli.
func (u *agentUpdateServer) agentCLI() instanceapi.AgentCLI {
	u.t.Helper()
	var status convstate.StatusChangeBody
	require.Equal(u.t, http.StatusOK, u.do(http.MethodGet, "/status", nil, &status))
	require.NotNil(u.t, status.AgentCLI, "servers of this version always say")
	return *status.AgentCLI
}

func (u *agentUpdateServer) awaitState(state instanceapi.AgentUpdateState) instanceapi.AgentCLIUpdate {
	u.t.Helper()
	var last instanceapi.AgentCLI
	require.Eventually(u.t, func() bool {
		last = u.agentCLI()
		return last.Update != nil && last.Update.State == state
	}, 10*time.Second, 5*time.Millisecond, "state %s", state)
	return *last.Update
}

// request sends method /agent/update with body, and returns the status
// code, the agent_cli it answered and an error's detail.
func (u *agentUpdateServer) request(method, body string) (int, instanceapi.AgentCLI, string) {
	u.t.Helper()
	req, err := http.NewRequest(method, u.url+"/agent/update", strings.NewReader(body))
	require.NoError(u.t, err)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(u.t, err)
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	require.NoError(u.t, err)
	var out instanceapi.AgentCLI
	var problem struct {
		Detail string `json:"detail"`
	}
	if resp.StatusCode < 300 {
		require.NoError(u.t, json.Unmarshal(data, &out))
	} else {
		require.NoError(u.t, json.Unmarshal(data, &problem))
	}
	return resp.StatusCode, out, problem.Detail
}

func (u *agentUpdateServer) post(when instanceapi.AgentUpdateWhen) (int, instanceapi.AgentCLI, string) {
	u.t.Helper()
	body := "{}"
	if when != "" {
		body = `{"when":"` + string(when) + `"}`
	}
	return u.request(http.MethodPost, body)
}

// busy has the agent work on a turn.
func (u *agentUpdateServer) busy() {
	u.t.Helper()
	code, _ := u.send("work", "")
	require.Equal(u.t, http.StatusOK, code)
	require.Eventually(u.t, func() bool {
		var status convstate.StatusChangeBody
		u.do(http.MethodGet, "/status", nil, &status)
		return status.Status == instanceapi.AgentStatusRunning
	}, 5*time.Second, 5*time.Millisecond)
}

func (u *agentUpdateServer) idle() {
	u.factory.Last().Sink().TurnCompleted(native.TurnResult{StopReason: native.StopReasonEndTurn})
}

// The status and the summary say the CLI's version and whether it is
// updatable; without --allow-update the API refuses, and names the
// setting.
func TestAgentUpdate_Off(t *testing.T) {
	t.Parallel()
	u := newAgentUpdateServer(t, &fakeCLI{version: "2.1.300", next: "2.1.302"}, agentUpdateOptions{off: true})
	assert.Equal(t, instanceapi.AgentCLI{Version: "2.1.300", Updatable: true}, u.agentCLI())
	var summary instanceapi.SummaryBody
	require.Equal(t, http.StatusOK, u.do(http.MethodGet, "/summary", nil, &summary))
	assert.Equal(t, &instanceapi.AgentCLI{Version: "2.1.300", Updatable: true}, summary.AgentCLI)

	code, _, detail := u.post("")
	assert.Equal(t, http.StatusForbidden, code)
	assert.Contains(t, detail, "--allow-update")
	code, _, _ = u.request(http.MethodDelete, "")
	assert.Equal(t, http.StatusForbidden, code)
	assert.Zero(t, u.cli.updates.Load())
}

// An agent without an update command, or run through a wrapper, isn't
// updatable.
func TestAgentUpdate_NotUpdatable(t *testing.T) {
	t.Parallel()
	u := newAgentUpdateServer(t, &fakeCLI{version: "1.5.22"}, agentUpdateOptions{notUpdatable: true})
	assert.Equal(t, instanceapi.AgentCLI{Version: "1.5.22"}, u.agentCLI())
	code, _, detail := u.post("")
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, detail, "can't update this agent's CLI")
}

// By default the update installs at once, and restarts the agent on its
// session once no turn runs and no request is open; queued messages wait
// for the restarted agent.
func TestAgentUpdate_WaitsForTheAgent(t *testing.T) {
	t.Parallel()
	u := newAgentUpdateServer(t, &fakeCLI{version: "2.1.300", next: "2.1.302"}, agentUpdateOptions{})
	u.busy()
	code, body, _ := u.post("")
	require.Equal(t, http.StatusAccepted, code)
	require.NotNil(t, body.Update)
	assert.Equal(t, instanceapi.AgentUpdateStateUpdating, body.Update.State)
	assert.Equal(t, instanceapi.AgentUpdateWhenIdle, body.Update.When)
	assert.Equal(t, "2.1.300", body.Update.From)
	assert.True(t, body.Updatable)

	update := u.awaitState(instanceapi.AgentUpdateStateWaiting)
	assert.Equal(t, "2.1.302", update.To)
	assert.Equal(t, "2.1.302", u.agentCLI().Version, "the installed CLI's")
	code, queued := u.send("later", "")
	require.Equal(t, http.StatusOK, code)
	require.True(t, queued.Queued)

	// The agent asks, and waits on the user.
	u.factory.Last().Sink().RequestOpened(approval("perm-1"))
	time.Sleep(300 * time.Millisecond)
	require.Equal(t, http.StatusOK, u.do(http.MethodPost, "/requests/perm-1/respond", map[string]any{"option_id": "allow"}, nil))
	time.Sleep(300 * time.Millisecond)
	assert.Len(t, u.factory.Adapters(), 1, "the turn goes on")
	assert.Len(t, u.queue(), 1, "the queue waits for the restarted agent")
	assert.Equal(t, instanceapi.AgentUpdateStateWaiting, u.agentCLI().Update.State)

	u.idle()
	update = u.awaitState(instanceapi.AgentUpdateStateDone)
	assert.Equal(t, instanceapi.AgentCLIUpdate{
		State: instanceapi.AgentUpdateStateDone, When: instanceapi.AgentUpdateWhenIdle,
		From: "2.1.300", To: "2.1.302", At: update.At,
	}, update)
	adapters := u.factory.Adapters()
	require.Len(t, adapters, 2)
	assert.True(t, adapters[0].Closed())
	assert.Equal(t, "session-1", adapters[1].ResumeRef, "on its session")
	assert.Equal(t, int32(1), u.cli.updates.Load(), "the restart doesn't update again")
	// The conversation stays, and the queued message goes to the new agent.
	var messages struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	u.do(http.MethodGet, "/messages", nil, &messages)
	require.NotEmpty(t, messages.Messages)
	assert.Equal(t, "work", messages.Messages[0].Content)
	require.Eventually(t, func() bool { return len(adapters[1].Turns()) == 1 }, 5*time.Second, 5*time.Millisecond)
	assert.Empty(t, u.queue())
}

// "now" restarts the agent without waiting for its turn.
func TestAgentUpdate_Now(t *testing.T) {
	t.Parallel()
	u := newAgentUpdateServer(t, &fakeCLI{version: "0.171.0", next: "0.172.0"}, agentUpdateOptions{})
	u.busy()
	code, body, _ := u.post(instanceapi.AgentUpdateWhenNow)
	require.Equal(t, http.StatusAccepted, code)
	assert.Equal(t, instanceapi.AgentUpdateWhenNow, body.Update.When)
	update := u.awaitState(instanceapi.AgentUpdateStateDone)
	assert.Equal(t, "0.172.0", update.To)
	adapters := u.factory.Adapters()
	require.Len(t, adapters, 2)
	assert.Equal(t, "session-1", adapters[1].ResumeRef)
}

// A CLI that was up to date isn't restarted.
func TestAgentUpdate_UpToDate(t *testing.T) {
	t.Parallel()
	u := newAgentUpdateServer(t, &fakeCLI{version: "2.1.302", next: "2.1.302"}, agentUpdateOptions{})
	u.busy()
	code, _, _ := u.request(http.MethodPost, "")
	require.Equal(t, http.StatusAccepted, code, "no body is fine too")
	update := u.awaitState(instanceapi.AgentUpdateStateDone)
	assert.Equal(t, "2.1.302", update.From)
	assert.Equal(t, "2.1.302", update.To)
	assert.Len(t, u.factory.Adapters(), 1)
}

// An update command that fails leaves the agent running, and the state
// failed with the end of its output; another update can follow.
func TestAgentUpdate_Failed(t *testing.T) {
	t.Parallel()
	cli := &fakeCLI{version: "2.1.300", err: errors.New("claude update: exit status 1:\nnpm ERR! network")}
	u := newAgentUpdateServer(t, cli, agentUpdateOptions{})
	code, _, _ := u.post(instanceapi.AgentUpdateWhenNow)
	require.Equal(t, http.StatusAccepted, code)
	update := u.awaitState(instanceapi.AgentUpdateStateFailed)
	assert.Equal(t, "claude update: exit status 1:\nnpm ERR! network", update.Error)
	assert.Empty(t, update.To)
	assert.Len(t, u.factory.Adapters(), 1)
	assert.False(t, u.factory.Last().Closed())
	assert.Equal(t, "2.1.300", u.agentCLI().Version)

	cli.mu.Lock()
	cli.err, cli.next = nil, "2.1.302"
	cli.mu.Unlock()
	code, body, _ := u.post("")
	require.Equal(t, http.StatusAccepted, code)
	assert.Empty(t, body.Update.Error)
	assert.Equal(t, "2.1.302", u.awaitState(instanceapi.AgentUpdateStateDone).To)
}

// One update at a time: another POST is refused while one is under way,
// but "now" hurries one that waits.
func TestAgentUpdate_OneAtATime(t *testing.T) {
	t.Parallel()
	cli := &fakeCLI{version: "2.1.300", next: "2.1.302", release: make(chan struct{})}
	u := newAgentUpdateServer(t, cli, agentUpdateOptions{})
	u.busy()
	code, _, _ := u.post("")
	require.Equal(t, http.StatusAccepted, code)
	code, _, detail := u.post(instanceapi.AgentUpdateWhenNow)
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, detail, "under way (updating)")
	code, _, detail = u.request(http.MethodDelete, "")
	assert.Equal(t, http.StatusConflict, code, "the update command runs")
	assert.Contains(t, detail, "it is updating")

	close(cli.release)
	u.awaitState(instanceapi.AgentUpdateStateWaiting)
	code, _, _ = u.post("")
	assert.Equal(t, http.StatusConflict, code)
	code, body, _ := u.post(instanceapi.AgentUpdateWhenNow)
	require.Equal(t, http.StatusAccepted, code)
	assert.Equal(t, instanceapi.AgentUpdateWhenNow, body.Update.When)
	u.awaitState(instanceapi.AgentUpdateStateDone)
	assert.Len(t, u.factory.Adapters(), 2)
	assert.Equal(t, int32(1), cli.updates.Load())
}

// DELETE cancels an update that waits: the agent isn't restarted.
func TestAgentUpdate_Cancel(t *testing.T) {
	t.Parallel()
	u := newAgentUpdateServer(t, &fakeCLI{version: "2.1.300", next: "2.1.302"}, agentUpdateOptions{})
	code, _, detail := u.request(http.MethodDelete, "")
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, detail, "none is under way")

	u.busy()
	code, _, _ = u.post("")
	require.Equal(t, http.StatusAccepted, code)
	u.awaitState(instanceapi.AgentUpdateStateWaiting)
	code, body, _ := u.request(http.MethodDelete, "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, instanceapi.AgentUpdateStateFailed, body.Update.State)
	assert.Contains(t, body.Update.Error, "cancelled")
	assert.Equal(t, "2.1.302", body.Version, "it stays installed")

	code, queued := u.send("later", "")
	require.Equal(t, http.StatusOK, code)
	require.True(t, queued.Queued)
	u.idle()
	require.Eventually(t, func() bool { return len(u.factory.Last().Turns()) == 2 }, 5*time.Second, 5*time.Millisecond, "the queue goes on")
	assert.Len(t, u.factory.Adapters(), 1, "cancelled")
	assert.Equal(t, instanceapi.AgentUpdateStateFailed, u.agentCLI().Update.State)
}

// An agent restarted meanwhile (the Explorer's Restart) runs the new CLI
// already: the update is done without restarting it again.
func TestAgentUpdate_RestartedMeanwhile(t *testing.T) {
	t.Parallel()
	u := newAgentUpdateServer(t, &fakeCLI{version: "2.1.300", next: "2.1.302"}, agentUpdateOptions{})
	u.busy()
	code, _, _ := u.post("")
	require.Equal(t, http.StatusAccepted, code)
	u.awaitState(instanceapi.AgentUpdateStateWaiting)
	require.Equal(t, http.StatusOK, u.do(http.MethodDelete, "/messages", nil, nil))
	assert.Equal(t, "2.1.302", u.awaitState(instanceapi.AgentUpdateStateDone).To)
	assert.Len(t, u.factory.Adapters(), 2)
}

// A summary client sees each state of the update.
func TestAgentUpdate_SummaryFollowsTheUpdate(t *testing.T) {
	t.Parallel()
	u := newAgentUpdateServer(t, &fakeCLI{version: "2.1.300", next: "2.1.302"}, agentUpdateOptions{})
	u.busy()
	events := openEvents(t, u.url+"/events?only=summary")
	var states []instanceapi.AgentUpdateState
	next := func() instanceapi.AgentCLI {
		t.Helper()
		event := nextEvent(t, events)
		require.Equal(t, "summary_update", event.event)
		var body convstate.SummaryUpdateBody
		require.NoError(t, json.Unmarshal([]byte(event.data), &body))
		require.NotNil(t, body.AgentCLI)
		if update := body.AgentCLI.Update; update != nil && (len(states) == 0 || states[len(states)-1] != update.State) {
			states = append(states, update.State)
		}
		return *body.AgentCLI
	}
	assert.Equal(t, "2.1.300", next().Version)
	code, _, _ := u.post("")
	require.Equal(t, http.StatusAccepted, code)
	for cli := next(); cli.Update == nil || cli.Update.State != instanceapi.AgentUpdateStateWaiting; cli = next() {
	}
	u.idle()
	for {
		cli := next()
		if cli.Update.State == instanceapi.AgentUpdateStateDone {
			assert.Equal(t, "2.1.302", cli.Version)
			break
		}
	}
	assert.Equal(t, []instanceapi.AgentUpdateState{
		instanceapi.AgentUpdateStateUpdating, instanceapi.AgentUpdateStateWaiting,
		instanceapi.AgentUpdateStateRestarting, instanceapi.AgentUpdateStateDone,
	}, states)
}

// The Explorer's Restart, which updates the CLI first, reads its version
// again.
func TestAgentUpdate_RestartReadsTheVersion(t *testing.T) {
	t.Parallel()
	cli := &fakeCLI{version: "2.1.300"}
	n := newNativeServerConfig(t, nil, func(config *httpapi.ServerConfig) {
		config.Native.AgentCLI = cli.config()
		config.Native.UpdateAgent = func(context.Context) {
			cli.mu.Lock()
			cli.version = "2.1.302"
			cli.mu.Unlock()
		}
	})
	require.Equal(t, http.StatusOK, n.do(http.MethodDelete, "/messages", nil, nil))
	var status convstate.StatusChangeBody
	n.do(http.MethodGet, "/status", nil, &status)
	require.NotNil(t, status.AgentCLI)
	assert.Equal(t, "2.1.302", status.AgentCLI.Version)
	assert.Nil(t, status.AgentCLI.Update)
}
