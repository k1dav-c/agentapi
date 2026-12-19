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

	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/instanceapi"
)

// reportUsage posts a launcher's usage report signed with key, and returns
// the status and the answer.
func reportUsage(t *testing.T, hubURL, key string, report hostapi.UsageReport) (int, hostapi.UsageReportResponse) {
	t.Helper()
	body, err := json.Marshal(report)
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, hubURL+hostapi.UsageReportPath, bytes.NewReader(body))
	require.NoError(t, err)
	instanceapi.SignRequest(req, key, body)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(resp.Body)
	var answer hostapi.UsageReportResponse
	_ = json.Unmarshal(data, &answer)
	return resp.StatusCode, answer
}

// A launcher's usage report is taken signed with its machine's own key
// only, once; the Machines tab says when it last came, and the overview
// gets the machine's figures.
func TestHubTakesALaunchersUsageReport(t *testing.T) {
	hubURL := startHubWith(t, following(""), false).URL
	keyA, _ := joinMachine(t, hubURL, "", "dev-a")
	hour := time.Now().UTC().Truncate(time.Hour)
	report := hostapi.UsageReport{Machine: "dev-a", Scopes: []hostapi.UsageScope{{
		Scope: "abc", Agent: "claude", Directory: "scratch", DayUSD: 1.5, WeekUSD: 1.5,
		Hours: []instanceapi.SummaryHour{{Hour: hour, USD: 1.5, Models: []instanceapi.SummaryModelSpend{{Provider: "default", Model: "m", USD: 1.5}}}},
	}}}

	status, _ := reportUsage(t, hubURL, keyA, hostapi.UsageReport{Machine: "dev-b", Scopes: report.Scopes})
	assert.Equal(t, http.StatusUnauthorized, status, "A's key can't report as B")
	status, _ = reportUsage(t, hubURL, hubSecret, hostapi.UsageReport{Machine: "dev-c", Scopes: report.Scopes})
	assert.Equal(t, http.StatusForbidden, status, "nor can the shared secret, which names no machine")

	body, _ := json.Marshal(report)
	req, err := http.NewRequest(http.MethodPost, hubURL+hostapi.UsageReportPath, bytes.NewReader(body))
	require.NoError(t, err)
	instanceapi.SignRequest(req, keyA, body)
	copied := req.Clone(req.Context())
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	var answer hostapi.UsageReportResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&answer))
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Len(t, answer.Backfill, 1)
	assert.Equal(t, "abc", answer.Backfill[0].Scope)
	copied.Body = io.NopCloser(bytes.NewReader(body))
	resp, err = http.DefaultClient.Do(copied)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusConflict, resp.StatusCode, "a copy is refused")

	machines := listMachines(t, hubURL)
	require.NotEmpty(t, machines.Machines)
	assert.Equal(t, "dev-a", machines.Machines[0].Name)
	require.NotNil(t, machines.Machines[0].UsageReportedAt)

	var usage struct {
		Machines []struct {
			Machine string `json:"machine"`
			Scopes  []struct {
				Scope   string  `json:"scope"`
				Outside bool    `json:"outside"`
				WeekUSD float64 `json:"week_usd"`
			} `json:"scopes"`
		} `json:"machines"`
	}
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubURL+"/api/usage/machines", hubToken, nil, &usage))
	require.Len(t, usage.Machines, 1)
	assert.Equal(t, "dev-a", usage.Machines[0].Machine)
	require.Len(t, usage.Machines[0].Scopes, 1)
	assert.True(t, usage.Machines[0].Scopes[0].Outside)
	assert.Equal(t, 1.5, usage.Machines[0].Scopes[0].WeekUSD)
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodGet, hubURL+"/api/usage/machines", "", nil, nil), "for signed-in users")
}

// The launchers' figures of the machines' scopes survive a restart of the
// hub.
func TestHubKeepsLaunchersFiguresAcrossRestart(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "instances.json")
	hubURL := startHubWith(t, following(statePath), true).URL
	keyA, _ := joinMachine(t, hubURL, "", "dev-a")
	report := hostapi.UsageReport{Machine: "dev-a", Scopes: []hostapi.UsageScope{{
		Scope: "abc", Agent: "claude", Directory: "scratch", DayUSD: 1.5, WeekUSD: 4, WeekTokens: instanceapi.SummaryTokens{Input: 10, Total: 10},
	}}}
	status, _ := reportUsage(t, hubURL, keyA, report)
	require.Equal(t, http.StatusOK, status)

	type machineUsage struct {
		Machines []struct {
			Machine string `json:"machine"`
			Scopes  []struct {
				Scope      string                    `json:"scope"`
				DayUSD     float64                   `json:"day_usd"`
				WeekUSD    float64                   `json:"week_usd"`
				WeekTokens instanceapi.SummaryTokens `json:"week_tokens"`
			} `json:"scopes"`
		} `json:"machines"`
	}
	stopHub(t, hubURL)
	again := startHubWith(t, following(statePath), false)
	var usage machineUsage
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, again.URL+"/api/usage/machines", hubToken, nil, &usage))
	require.Len(t, usage.Machines, 1)
	require.Len(t, usage.Machines[0].Scopes, 1, "before the launcher reports again")
	scope := usage.Machines[0].Scopes[0]
	assert.Equal(t, "abc", scope.Scope)
	assert.Equal(t, 1.5, scope.DayUSD)
	assert.Equal(t, 4.0, scope.WeekUSD)
	assert.Equal(t, 10, scope.WeekTokens.Input)
}
