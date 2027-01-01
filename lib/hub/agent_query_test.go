package hub_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub"
	hubtasks "github.com/coder/agentapi/lib/hub/tasks"
	"github.com/coder/agentapi/lib/instanceapi"
)

// ask posts a query signed with key, and reads the answer into out.
func ask(t *testing.T, hubURL, key string, query instanceapi.AgentQuery, out any) (int, string) {
	t.Helper()
	body, err := json.Marshal(query)
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, hubURL+instanceapi.AgentQueryPath, bytes.NewReader(body))
	require.NoError(t, err)
	instanceapi.SignRequest(req, key, body)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	if out != nil && resp.StatusCode == http.StatusOK {
		require.NoError(t, json.Unmarshal(data, out))
	}
	return resp.StatusCode, string(data)
}

// An agent on a joined machine finds every machine's tasks, once the user
// lets agents look: signed with its machine's own key only.
func TestHubAnswersAgentsQueries(t *testing.T) {
	hubURL := startHubWith(t, hub.Config{StatePath: filepath.Join(t.TempDir(), "hub.json")}, false).URL
	keyA, _ := joinMachine(t, hubURL, "", "dev-a")
	keyB, _ := joinMachine(t, hubURL, "", "dev-b")
	now := time.Now()
	require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, machineEvent("a0", "dev-a:3284", "dev-a"), keyA, now))
	done := func(id int, prompt string) instanceapi.TaskCard {
		return instanceapi.TaskCard{ID: id, StartedAt: now.Add(time.Duration(id) * time.Second), EndedAt: &now, Status: instanceapi.TaskStatusCompleted, Prompt: prompt, Reply: string(bytes.Repeat([]byte("付"), 10_000))}
	}
	require.Equal(t, http.StatusOK, postEvent(t, hubURL, tasksEvent("t1", "dev-a:3284", "dev-a", done(1, "修好付款模組"), done(2, "刪掉的付款")), keyA, now))
	search := instanceapi.AgentQuery{Machine: "dev-b", Tool: instanceapi.ToolSearchTasks, Query: "付款"}

	status, answer := ask(t, hubURL, keyB, search, nil)
	assert.Equal(t, http.StatusForbidden, status, "off until the user says so")
	assert.Contains(t, answer, "Hub settings")
	var state hubtasks.TasksState
	require.Equal(t, http.StatusOK, request(t, http.MethodPut, hubURL+"/api/tasks/settings", hubToken, map[string]bool{"agents": true}, &state))
	assert.True(t, state.Agents)
	assert.True(t, state.Enabled, "left as it was")
	assert.Equal(t, http.StatusBadRequest, request(t, http.MethodPut, hubURL+"/api/tasks/settings", hubToken, map[string]bool{}, nil))

	var found hubtasks.TasksBody
	status, _ = ask(t, hubURL, keyB, search, &found)
	require.Equal(t, http.StatusOK, status)
	require.Len(t, found.Tasks, 2)
	deleted, kept := found.Tasks[0], found.Tasks[1]
	require.Equal(t, http.StatusOK, request(t, http.MethodDelete, hubURL+"/api/tasks/"+deleted.ID, hubToken, nil, nil))
	search.Query = ""
	status, _ = ask(t, hubURL, keyB, search, &found)
	require.Equal(t, http.StatusOK, status)
	assert.Len(t, found.Tasks, 1, "a deleted card isn't listed")
	status, _ = ask(t, hubURL, keyB, instanceapi.AgentQuery{Machine: "dev-b", Tool: instanceapi.ToolGetTask, ID: deleted.ID}, nil)
	assert.Equal(t, http.StatusGone, status)

	var card hubtasks.TaskDetail
	status, _ = ask(t, hubURL, keyB, instanceapi.AgentQuery{Machine: "dev-b", Tool: instanceapi.ToolGetTask, ID: kept.ID}, &card)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "修好付款模組", card.Prompt)
	assert.LessOrEqual(t, len(card.Reply), 16<<10)
	assert.True(t, card.ReplyCut)

	var agents instanceapi.AgentList
	status, answer = ask(t, hubURL, keyB, instanceapi.AgentQuery{Machine: "dev-b", Tool: instanceapi.ToolListAgents}, &agents)
	require.Equal(t, http.StatusOK, status)
	require.Len(t, agents.Agents, 1)
	assert.Equal(t, "dev-a", agents.Agents[0].Machine)
	assert.NotContains(t, answer, "http://", "no address of an instance")

	status, _ = ask(t, hubURL, keyA, search, nil)
	assert.Equal(t, http.StatusUnauthorized, status, "another machine's key")
	status, _ = ask(t, hubURL, keyA, instanceapi.AgentQuery{Machine: "dev-c", Tool: instanceapi.ToolListAgents}, nil)
	assert.Equal(t, http.StatusUnauthorized, status, "for a machine without a key")
	for _, bad := range []instanceapi.AgentQuery{{Machine: "dev-b", Tool: "send_task"}, {Tool: instanceapi.ToolListAgents}, {Machine: "dev-b", Tool: instanceapi.ToolSearchTasks, Status: "sleeping"}, {Machine: "dev-b", Tool: instanceapi.ToolSearchTasks, Offset: -1}} {
		status, _ = ask(t, hubURL, keyB, bad, nil)
		assert.Equal(t, http.StatusBadRequest, status, bad)
	}
	require.Equal(t, http.StatusNoContent, request(t, http.MethodPost, hubURL+"/api/machines/dev-b/revoke", hubToken, nil, nil))
	status, _ = ask(t, hubURL, keyB, search, nil)
	assert.Equal(t, http.StatusUnauthorized, status, "a revoked machine")
}
