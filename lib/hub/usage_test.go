package hub_test

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
)

// The hub records an instance's spend hours in its usage history, reads
// the days before them from the instance once, with its token, and answers
// them by day.
func TestHubUsageHistory(t *testing.T) {
	now := time.Now().UTC()
	instance := startFakeAgentAPI(t, "dev-1:3284", "run-1", "6.1.0")
	instance.spend = &instanceapi.SummarySpend{
		DayUSD: 2, WeekUSD: 2, Scope: "s1", UpdatedAt: now,
		Hours: []instanceapi.SummaryHour{{
			Hour: now.Truncate(time.Hour), USD: 2, Tokens: instanceapi.SummaryTokens{Input: 10, Total: 10},
			Models: []instanceapi.SummaryModelSpend{{Provider: "default", Model: "m-1", USD: 2, Tokens: instanceapi.SummaryTokens{Input: 10, Total: 10}}},
		}},
	}
	earlier := now.AddDate(0, 0, -3).Format(time.DateOnly)
	instance.history = &instanceapi.SpendHistory{Scope: "s1", Days: []instanceapi.SpendHistoryDay{{
		Date: earlier, USD: 5, Tokens: instanceapi.SummaryTokens{CacheRead: 50, Total: 50},
		Models: []instanceapi.SummaryModelSpend{{Provider: "gw", Model: "m-2", USD: 5, Tokens: instanceapi.SummaryTokens{CacheRead: 50, Total: 50}}},
	}}}
	hubSrv := startHubWith(t, following(filepath.Join(t.TempDir(), "instances.json")), true)
	require.Equal(t, http.StatusOK, request(t, http.MethodPost, hubSrv.URL+"/api/instances", hubToken, map[string]string{"url": instance.URL}, nil))

	var body struct {
		Totals struct {
			USD float64 `json:"usd"`
		} `json:"totals"`
		Series []struct {
			Key string `json:"key"`
		} `json:"series"`
	}
	require.Eventually(t, func() bool {
		require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubSrv.URL+"/api/usage/history?range=7d&by=model", hubToken, nil, &body))
		return body.Totals.USD == 7
	}, 10*time.Second, 50*time.Millisecond)
	require.Len(t, body.Series, 2)
	assert.Equal(t, "m-2", body.Series[0].Key)
	instance.mu.Lock()
	asked := instance.asked
	instance.mu.Unlock()
	require.Len(t, asked, 1)
	recordedFrom := now.Truncate(time.Hour).Add(-24 * time.Hour).Format(time.RFC3339)
	assert.Equal(t, recordedFrom+" Bearer "+instanceToken, asked[0])

	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodGet, hubSrv.URL+"/api/usage/history", "", nil, nil))
}

// An instance whose scope spent nothing lately is backfilled too.
func TestHubUsageBackfillsIdleScope(t *testing.T) {
	instance := startFakeAgentAPI(t, "dev-2:3284", "run-1", "6.1.0")
	instance.spend = &instanceapi.SummarySpend{Scope: "idle", UpdatedAt: time.Now().UTC()}
	instance.history = &instanceapi.SpendHistory{Scope: "idle", Days: []instanceapi.SpendHistoryDay{{
		Date: time.Now().UTC().AddDate(0, 0, -20).Format(time.DateOnly), USD: 3, Tokens: instanceapi.SummaryTokens{Input: 3, Total: 3},
	}}}
	hubSrv := startHubWith(t, following(filepath.Join(t.TempDir(), "instances.json")), true)
	require.Equal(t, http.StatusOK, request(t, http.MethodPost, hubSrv.URL+"/api/instances", hubToken, map[string]string{"url": instance.URL}, nil))
	var body struct {
		Totals struct {
			USD float64 `json:"usd"`
		} `json:"totals"`
	}
	require.Eventually(t, func() bool {
		require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubSrv.URL+"/api/usage/history?range=30d", hubToken, nil, &body))
		return body.Totals.USD == 3
	}, 10*time.Second, 50*time.Millisecond)
}
