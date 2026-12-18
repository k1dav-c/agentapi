package httpapi

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/pricing"
	"github.com/coder/agentapi/lib/sessions"
)

// GET /spend/history: what the agent's sessions in the working directory
// spent each UTC day, as far back as the logs go, by model provider and
// model. A hub reads it once per scope, for the days before it recorded the
// scope's hours from the summary itself (before), and keeps them after the
// agent prunes its logs (Claude Code after 30 days).

// defaultSpendHistoryDays is how many days GET /spend/history goes back
// by default (its days' default; at most 3660).
const defaultSpendHistoryDays = 731

// SpendHistoryRequest asks for the days of the spend.
type SpendHistoryRequest struct {
	Days   int    `query:"days" minimum:"1" maximum:"3660" default:"731" doc:"How many UTC days to go back, today included."`
	Before string `query:"before" format:"date-time" doc:"Count only the calls made in the hours before this time (RFC 3339; it counts from the start of its hour): a hub passes the first hour it recorded itself. Missing counts every call."`
}

// SpendHistoryResponse is the spend by day.
type SpendHistoryResponse struct {
	Body instanceapi.SpendHistory
}

// spendHistory handles GET /spend/history.
func (a *sessionAPI) spendHistory(_ context.Context, input *SpendHistoryRequest) (*SpendHistoryResponse, error) {
	days := input.Days
	if days == 0 {
		days = defaultSpendHistoryDays
	}
	var before time.Time
	if input.Before != "" {
		t, err := time.Parse(time.RFC3339, input.Before)
		if err != nil {
			return nil, huma.Error400BadRequest("before must be an RFC 3339 time")
		}
		before = t.UTC().Truncate(time.Hour)
	}
	costs, err := a.store.Costs()
	if err != nil {
		return nil, fmt.Errorf("failed to read what the sessions spent: %w", err)
	}
	resp := &SpendHistoryResponse{}
	resp.Body.Scope = a.scope()
	resp.Body.Days = spendHistoryOf(costs.Total, days, before, time.Now())
	return resp, nil
}

// spendHistoryOf adds up cost's hours by UTC day and by provider and
// model: the days days up to now's, and with before, the hours before it.
func spendHistoryOf(cost sessions.SessionCost, days int, before, now time.Time) []instanceapi.SpendHistoryDay {
	today := now.UTC().Truncate(24 * time.Hour)
	from := today.AddDate(0, 0, -(days - 1))
	type split struct {
		day             int64
		provider, model string
	}
	type sum struct {
		usd    float64
		tokens pricing.Tokens
	}
	byDay := map[int64]*sum{}
	bySplit := map[split]*sum{}
	for _, p := range cost.Providers {
		for _, h := range p.ModelHourly() {
			if h.Hour.Before(from) || (!before.IsZero() && !h.Hour.Before(before)) {
				continue
			}
			day := h.Hour.UTC().Truncate(24 * time.Hour).Unix()
			for _, s := range []*sum{lookup(byDay, day), lookup(bySplit, split{day, p.Provider, h.Model})} {
				s.usd += h.USD
				s.tokens = s.tokens.Add(h.Tokens)
			}
		}
	}
	list := make([]instanceapi.SpendHistoryDay, 0, len(byDay))
	index := map[int64]int{}
	for _, day := range slices.Sorted(maps.Keys(byDay)) {
		s := byDay[day]
		index[day] = len(list)
		list = append(list, instanceapi.SpendHistoryDay{
			Date: time.Unix(day, 0).UTC().Format(time.DateOnly), USD: microUSD(s.usd), Tokens: *summaryTokens(s.tokens),
			Models: []instanceapi.SummaryModelSpend{},
		})
	}
	for k, s := range bySplit {
		d := &list[index[k.day]]
		d.Models = append(d.Models, instanceapi.SummaryModelSpend{Provider: k.provider, Model: k.model, USD: microUSD(s.usd), Tokens: *summaryTokens(s.tokens)})
	}
	for i := range list {
		slices.SortFunc(list[i].Models, compareModelSpend)
	}
	return list
}

// lookup is m's entry of k, made when missing.
func lookup[K comparable, V any](m map[K]*V, k K) *V {
	v, ok := m[k]
	if !ok {
		v = new(V)
		m[k] = v
	}
	return v
}
