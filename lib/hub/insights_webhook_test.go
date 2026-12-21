package hub_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/insights"
)

// insightsEvent is an insights.batch of the instance id on machine.
func insightsEvent(delivery, id, machine string, rows ...insights.Row) map[string]any {
	return map[string]any{
		"id": delivery, "type": "insights.batch", "created_at": time.Now(),
		"instance": map[string]any{"id": id, "hostname": machine, "server_id": "s1", "agent_type": "claude"},
		"data":     insights.Batch{Rows: rows},
	}
}

// An instance's insights.batch, signed with its machine's key, adds to
// the hub's insights; one for an instance of another machine, or with
// rows outside the vocabulary, is refused, and with the insights off the
// hub drops it.
func TestHubTakesInsightsBatches(t *testing.T) {
	hubURL := startHubWith(t, following(""), false).URL
	keyA, _ := joinMachine(t, hubURL, "", "dev-a")
	keyB, _ := joinMachine(t, hubURL, "", "dev-b")
	require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, machineEvent("a0", "dev-a:3284", "dev-a"), keyA, time.Now()))
	today := insights.Day(time.Now())
	row := insights.Row{Day: today, Name: "copy.markdown", Surface: insights.SurfaceChat, Device: insights.DevicePhone, Count: 3}

	assert.Equal(t, http.StatusOK, postEvent(t, hubURL, insightsEvent("i1", "dev-a:3284", "dev-a", row), keyA, time.Now()))
	assert.Equal(t, http.StatusNoContent, postEvent(t, hubURL, insightsEvent("i1", "dev-a:3284", "dev-a", row), keyA, time.Now()), "a copy counts once")
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, hubURL, insightsEvent("i2", "dev-a:3284", "dev-a", row), keyB, time.Now()), "another machine's key")
	assert.Equal(t, http.StatusForbidden, postEvent(t, hubURL, insightsEvent("i3", "dev-a:3284", "dev-b", row), keyB, time.Now()), "an instance of another machine")
	bad := row
	bad.Variant = "my-private-repo"
	assert.Equal(t, http.StatusBadRequest, postEvent(t, hubURL, insightsEvent("i4", "dev-a:3284", "dev-a", bad), keyA, time.Now()))
	fromHub := row
	fromHub.Surface = insights.SurfaceHub
	assert.Equal(t, http.StatusBadRequest, postEvent(t, hubURL, insightsEvent("i5", "dev-a:3284", "dev-a", fromHub), keyA, time.Now()), "an instance speaks for its chat and itself only")

	var summary struct {
		Total    int64 `json:"total"`
		Features []struct {
			Name  string `json:"name"`
			Count int64  `json:"count"`
		} `json:"features"`
	}
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubURL+"/api/insights?range=7d", hubToken, nil, &summary))
	assert.Equal(t, int64(3), summary.Total)

	// Off: the hub drops the batch, and says so.
	require.Equal(t, http.StatusOK, request(t, http.MethodPut, hubURL+"/api/insights/settings", hubToken, map[string]bool{"enabled": false}, nil))
	answered := map[string]any{}
	status := request(t, http.MethodPost, hubURL+"/api/insights", hubToken, map[string]any{"events": []map[string]string{{"name": "hub.pin", "variant": "pin"}}}, &answered)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, false, answered["enabled"])
	body, status := postEventBody(t, hubURL, insightsEvent("i6", "dev-a:3284", "dev-a", row), keyA, time.Now())
	assert.Equal(t, http.StatusOK, status)
	var answer insights.BatchAnswer
	require.NoError(t, json.Unmarshal(body, &answer))
	assert.False(t, answer.Enabled)
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubURL+"/api/insights?range=7d", hubToken, nil, &summary))
	assert.Equal(t, int64(3), summary.Total, "nothing taken while off")
	// Only a signed-in user reads them or moves the switch.
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodGet, hubURL+"/api/insights", "", nil, nil))
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodPut, hubURL+"/api/insights/settings", "", map[string]bool{"enabled": true}, nil))
}
