package httpapi

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/pricing"
	"github.com/coder/agentapi/lib/sessions"
)

// The summary's hours split by provider and model, which add up to the
// hour.
func TestSpendOfModels(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 30, 0, 0, time.UTC)
	call := func(ago time.Duration, model, provider string, usd float64, tokens pricing.Tokens) sessions.ModelCall {
		return sessions.ModelCall{Time: now.Add(-ago), Model: model, Provider: provider, USD: usd, Priced: true, Tokens: tokens}
	}
	spend := spendOf(sessions.CostOf([]sessions.ModelCall{
		call(30*time.Hour, "m-old", "", 9, pricing.Tokens{Input: 9}), // before the 25 hours
		call(time.Minute, "m-b", "", 1, pricing.Tokens{Input: 1}),
		call(2*time.Minute, "m-a", "", 2, pricing.Tokens{Output: 2}),
		call(3*time.Minute, "m-a", "", 0.5, pricing.Tokens{CacheRead: 4, CacheWrite1h: 1}),
		call(4*time.Minute, "m-a", "gw", 0.25, pricing.Tokens{Input: 3}),
	}), now)
	require.Len(t, spend.Hours, 1)
	assert.Equal(t, []instanceapi.SummaryModelSpend{
		{Provider: "default", Model: "m-a", USD: 2.5, Tokens: instanceapi.SummaryTokens{Output: 2, CacheWrite: 1, CacheRead: 4, Total: 7}},
		{Provider: "default", Model: "m-b", USD: 1, Tokens: instanceapi.SummaryTokens{Input: 1, Total: 1}},
		{Provider: "gw", Model: "m-a", USD: 0.25, Tokens: instanceapi.SummaryTokens{Input: 3, Total: 3}},
	}, spend.Hours[0].Models)

	clone := spend.Clone()
	clone.Hours[0].Models[0].Model = "changed"
	assert.Equal(t, "m-a", spend.Hours[0].Models[0].Model, "a copy")
	assert.False(t, clone.Equal(spend), "the models count in Equal")
}

// The history adds up each UTC day by provider and model, as far back as
// days goes, with from, only the hours from its hour on, and with before,
// only the hours before it.
func TestSpendHistoryOf(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 30, 0, 0, time.UTC)
	at := func(day, hour int) time.Time { return time.Date(2026, 10, day, hour, 10, 0, 0, time.UTC) }
	call := func(t time.Time, model, provider string, usd float64, input int) sessions.ModelCall {
		return sessions.ModelCall{Time: t, Model: model, Provider: provider, USD: usd, Priced: true, Tokens: pricing.Tokens{Input: input}}
	}
	cost := sessions.CostOf([]sessions.ModelCall{
		call(at(1, 5), "m", "", 100, 100), // past days
		call(at(25, 1), "m", "", 1, 1),
		call(at(25, 23), "m", "gw", 2, 2),
		call(at(25, 23), "n", "", 4, 4),
		call(at(27, 9), "m", "", 8, 8),
		call(at(27, 11), "m", "", 16, 16), // the hour before is the last before before
		call(at(27, 12), "m", "", 32, 32), // at before: not counted
	})
	days := spendHistoryOf(cost, 3, time.Time{}, time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC), now)
	assert.Equal(t, []instanceapi.SpendHistoryDay{
		{Date: "2026-10-25", USD: 7, Tokens: instanceapi.SummaryTokens{Input: 7, Total: 7}, Models: []instanceapi.SummaryModelSpend{
			{Provider: "default", Model: "m", USD: 1, Tokens: instanceapi.SummaryTokens{Input: 1, Total: 1}},
			{Provider: "default", Model: "n", USD: 4, Tokens: instanceapi.SummaryTokens{Input: 4, Total: 4}},
			{Provider: "gw", Model: "m", USD: 2, Tokens: instanceapi.SummaryTokens{Input: 2, Total: 2}},
		}},
		{Date: "2026-10-27", USD: 24, Tokens: instanceapi.SummaryTokens{Input: 24, Total: 24}, Models: []instanceapi.SummaryModelSpend{
			{Provider: "default", Model: "m", USD: 24, Tokens: instanceapi.SummaryTokens{Input: 24, Total: 24}},
		}},
	}, days)
	all := spendHistoryOf(cost, 365, time.Time{}, time.Time{}, now)
	require.Len(t, all, 3)
	assert.Equal(t, "2026-10-01", all[0].Date)
	assert.Equal(t, float64(56), all[2].USD)
	assert.Empty(t, spendHistoryOf(sessions.SessionCost{}, 10, time.Time{}, time.Time{}, now))
	// A window: from 25 Oct 23:30 (its hour on) to 27 Oct 11:00.
	window := spendHistoryOf(cost, 365, time.Date(2026, 10, 25, 23, 30, 0, 0, time.UTC).Truncate(time.Hour), time.Date(2026, 10, 27, 11, 0, 0, 0, time.UTC), now)
	require.Len(t, window, 2)
	assert.Equal(t, "2026-10-25", window[0].Date)
	assert.Equal(t, float64(6), window[0].USD, "the call at 01:10 is before from")
	assert.Equal(t, float64(8), window[1].USD, "the call at 11:10 is at before")
}
