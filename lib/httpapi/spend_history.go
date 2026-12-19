package httpapi

import (
	"context"
	"fmt"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/sessions"
)

// GET /spend/history: what the agent's sessions in the working directory
// spent each UTC day, as far back as the logs go, by model provider and
// model. A hub reads it once per scope, for the days before it recorded the
// scope's hours from the summary itself (before), and keeps them after the
// agent prunes its logs (Claude Code after 30 days); and for the hours it
// missed while it or the instance was down (from and before).

// defaultSpendHistoryDays is how many days GET /spend/history goes back
// by default (its days' default; at most 3660).
const defaultSpendHistoryDays = 731

// SpendHistoryRequest asks for the days of the spend.
type SpendHistoryRequest struct {
	Days   int    `query:"days" minimum:"1" maximum:"3660" default:"731" doc:"How many UTC days to go back, today included."`
	From   string `query:"from" format:"date-time" doc:"Count only the calls made from the start of this time's hour on (RFC 3339): a hub passes the first hour it missed. The answer says it back in from."`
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
	var from, before time.Time
	if input.From != "" {
		t, err := time.Parse(time.RFC3339, input.From)
		if err != nil {
			return nil, huma.Error400BadRequest("from must be an RFC 3339 time")
		}
		from = t.UTC().Truncate(time.Hour)
	}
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
	if !from.IsZero() {
		resp.Body.From = &from
	}
	resp.Body.Days = spendHistoryOf(costs.Total, days, from, before, time.Now())
	return resp, nil
}

// spendHistoryOf is sessions.SpendHistoryOf.
func spendHistoryOf(cost sessions.SessionCost, days int, from, before, now time.Time) []instanceapi.SpendHistoryDay {
	return sessions.SpendHistoryOf(cost, days, from, before, now)
}
