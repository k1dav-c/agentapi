package hub_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub"
	"github.com/coder/agentapi/lib/instanceapi"
)

func tasksEvent(delivery, id, machine string, cards ...instanceapi.TaskCard) map[string]any {
	return map[string]any{
		"id": delivery, "type": instanceapi.EventTasksBatch, "created_at": time.Now(),
		"instance": map[string]any{"id": id, "hostname": machine, "server_id": "s1", "agent_type": "claude", "cwd": "/work/shop"},
		"data":     instanceapi.TasksBatch{Tasks: cards},
	}
}

// An instance's tasks.batch, signed with its machine's key, is kept; one
// for an instance of another machine isn't, nor any while the cards are off.
func TestHubTakesTasksBatches(t *testing.T) {
	hubURL := startHubWith(t, hub.Config{StatePath: filepath.Join(t.TempDir(), "hub.json")}, false).URL
	keyA, _ := joinMachine(t, hubURL, "", "dev-a")
	keyB, _ := joinMachine(t, hubURL, "", "dev-b")
	require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, machineEvent("a0", "dev-a:3284", "dev-a"), keyA, time.Now()))
	now := time.Now()
	task := instanceapi.TaskCard{ID: 1, StartedAt: now, EndedAt: &now, Status: instanceapi.TaskStatusCompleted, Prompt: "修好登入", Reply: "Done."}

	assert.Equal(t, http.StatusOK, postEvent(t, hubURL, tasksEvent("t1", "dev-a:3284", "dev-a", task), keyA, now))
	assert.Equal(t, http.StatusOK, postEvent(t, hubURL, tasksEvent("t2", "dev-a:3284", "dev-a", task), keyA, now), "sent again")
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, hubURL, tasksEvent("t3", "dev-a:3284", "dev-a", task), keyB, now), "another machine's key")
	assert.Equal(t, http.StatusForbidden, postEvent(t, hubURL, tasksEvent("t4", "dev-a:3284", "dev-b", task), keyB, now), "an instance of another machine")
	bad := task
	bad.Status = "sleeping"
	assert.Equal(t, http.StatusBadRequest, postEvent(t, hubURL, tasksEvent("t5", "dev-a:3284", "dev-a", bad), keyA, now))

	type found struct {
		Enabled bool `json:"enabled"`
		Tasks   []struct {
			Machine string `json:"machine"`
			Prompt  string `json:"prompt"`
		} `json:"tasks"`
	}
	var body found
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubURL+"/api/tasks?q=%E7%99%BB%E5%85%A5", hubToken, nil, &body))
	require.Len(t, body.Tasks, 1)
	assert.True(t, body.Enabled)
	assert.Equal(t, "dev-a", body.Tasks[0].Machine)

	require.Equal(t, http.StatusOK, request(t, http.MethodPut, hubURL+"/api/tasks/settings", hubToken, map[string]bool{"enabled": false}, nil))
	task.ID = 2
	answered, status := postEventBody(t, hubURL, tasksEvent("t6", "dev-a:3284", "dev-a", task), keyA, now)
	assert.Equal(t, http.StatusOK, status)
	var answer instanceapi.TasksAnswer
	require.NoError(t, json.Unmarshal(answered, &answer))
	assert.False(t, answer.Enabled)
	body = found{}
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubURL+"/api/tasks", hubToken, nil, &body))
	assert.Len(t, body.Tasks, 1, "nothing kept while off")
	assert.False(t, body.Enabled)
	// Only a signed-in user reads them or moves the switch.
	for _, call := range [][2]string{{http.MethodGet, "/api/tasks"}, {http.MethodGet, "/api/tasks/x"}, {http.MethodDelete, "/api/tasks/x"}, {http.MethodPut, "/api/tasks/settings"}, {http.MethodPost, "/api/tasks/x/review"}} {
		assert.Equal(t, http.StatusUnauthorized, request(t, call[0], hubURL+call[1], "", map[string]bool{"enabled": true}, nil), call)
	}
}

// A running task is cut off once its instance runs anew: that run knows
// nothing of it.
func TestHubTaskOfAnEarlierRunIsGone(t *testing.T) {
	hubURL := startHubWith(t, hub.Config{StatePath: filepath.Join(t.TempDir(), "hub.json")}, false).URL
	key, _ := joinMachine(t, hubURL, "", "dev-a")
	now := time.Now()
	require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, machineEvent("a0", "dev-a:3284", "dev-a"), key, now))
	var body struct {
		Tasks []struct {
			Gone bool `json:"gone"`
		} `json:"tasks"`
	}
	var list struct {
		Instances []struct {
			ServerID string `json:"server_id"`
		} `json:"instances"`
	}
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubURL+"/api/instances", hubToken, nil, &list))
	require.Len(t, list.Instances, 1)
	for i, run := range []string{list.Instances[0].ServerID, "an earlier run"} {
		event := tasksEvent("r"+run, "dev-a:3284", "dev-a", instanceapi.TaskCard{ID: 1, StartedAt: now, Status: instanceapi.TaskStatusRunning, Prompt: "go"})
		event["instance"].(map[string]any)["server_id"] = run
		require.Equal(t, http.StatusOK, postEvent(t, hubURL, event, key, now))
		require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubURL+"/api/tasks", hubToken, nil, &body))
		require.Len(t, body.Tasks, 1)
		assert.Equal(t, i == 1, body.Tasks[0].Gone, run)
		body.Tasks = nil
	}
}
