package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/drift"
	"github.com/coder/agentapi/lib/httpapi"
	"github.com/coder/agentapi/lib/instanceapi"
)

// What the collector keeps is in GET /drift and the summary's drift, which
// is missing without any; summary clients hear of a new key at once.
func TestDrift(t *testing.T) {
	collector := drift.New(nil)
	n := newNativeServerConfig(t, nil, func(c *httpapi.ServerConfig) { c.Native.Drift = collector })

	var body map[string]any
	require.Equal(t, http.StatusOK, n.do(http.MethodGet, "/drift", nil, &body))
	assert.Equal(t, []any{}, body["drift"], "an empty list, not null")
	var raw map[string]any
	require.Equal(t, http.StatusOK, n.do(http.MethodGet, "/summary", nil, &raw))
	assert.NotContains(t, raw, "drift", "omitted without any")

	events := openEvents(t, n.url+"/events?only=summary")
	require.Equal(t, "summary_update", nextEvent(t, events).event)
	collector.Record(agentstate.DriftUnknown, "claude", "2.1.346", "rate_limit_event_v2", 1)
	for {
		var update convstate.SummaryUpdateBody
		require.NoError(t, json.Unmarshal([]byte(nextEvent(t, events).data), &update))
		if len(update.Drift) > 0 {
			assert.Equal(t, "rate_limit_event_v2", update.Drift[0].Key)
			assert.Equal(t, 1, update.Drift[0].Count)
			break
		}
	}

	// Within the interval the summary event waits; GET /summary is up to
	// date.
	collector.Record(agentstate.DriftUnknown, "claude", "2.1.346", "rate_limit_event_v2", 1)
	var summary instanceapi.SummaryBody
	require.Equal(t, http.StatusOK, n.do(http.MethodGet, "/summary", nil, &summary))
	require.Len(t, summary.Drift, 1)
	assert.Equal(t, 2, summary.Drift[0].Count)

	var got httpapi.DriftBody
	require.Equal(t, http.StatusOK, n.do(http.MethodGet, "/drift", nil, &got))
	want := collector.Entries()
	require.Len(t, got.Drift, 1)
	assert.True(t, want[0].LastSeen.Equal(got.Drift[0].LastSeen))
	got.Drift[0].FirstSeen, got.Drift[0].LastSeen = want[0].FirstSeen, want[0].LastSeen
	assert.Equal(t, want, got.Drift)
}
