package httpapi

import (
	"context"
	"log/slog"
	"time"

	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/sessions"
)

// The summary's spend: what the agent's sessions in this directory cost
// over the last day and week, at the model providers' list prices, so a
// client that watches many AgentAPIs (a hub) sees each one's spend
// without reading its logs. Worked out from the logs once a minute; the
// logs are read incrementally, so a pass costs little. Its scope says
// which sessions it adds up: two AgentAPIs of one agent in one directory
// add up the same, which a client that adds up many counts once. The
// tokens are those of the same calls: each call once, as its cost (a
// fork's copy of an earlier session's call counts in that one), and the
// calls Claude Code counted but didn't log (unitemized), whose tokens its
// own count has, as their cost. The providers split them by model
// provider (sessions.SessionCost.Providers).

// spendInterval is how often the spend is worked out again.
const spendInterval = time.Minute

// spendHours is how many hours the summary's spend lists, the hour under
// way included: one more than the day adds up, so a client that reads the
// summary less than hourly misses no hour's final figure.
const spendHours = 25

// spendOf is sessions.SpendOf of the summary's spendHours.
func spendOf(cost sessions.SessionCost, now time.Time) instanceapi.SummarySpend {
	return sessions.SpendOf(cost, now, spendHours)
}

// spendScope identifies the sessions store adds up among those of every
// machine (sessions.Store.SpendScope).
func spendScope(store *sessions.Store) string {
	return store.SpendScope()
}

// nextSpend is spend of scope, worked out at now after last: it keeps
// last's time and hours while the amounts and tokens stay, so the summary
// changes with them only. An hour that left the list meanwhile stays until
// then: its figures are final.
func nextSpend(last, spend instanceapi.SummarySpend, scope string, now time.Time) instanceapi.SummarySpend {
	spend.Scope = scope
	if last.UpdatedAt.IsZero() || spend.DayUSD != last.DayUSD || spend.WeekUSD != last.WeekUSD || spend.Scope != last.Scope ||
		!spend.SameTokens(last) || !spend.SameProviders(last) {
		spend.UpdatedAt = now.UTC().Truncate(time.Second)
	} else {
		spend.UpdatedAt = last.UpdatedAt
		spend.Hours = last.Hours
	}
	return spend
}

// spendReporter puts the spend of the agent's sessions in the summary.
type spendReporter struct {
	store   *sessions.Store // the agent's sessions; nil when AgentAPI doesn't read their logs
	emitter *convstate.EventEmitter
	logger  *slog.Logger
}

// start works the summary's spend out now and once a minute until ctx
// ends, for an agent whose session logs AgentAPI reads (native Claude
// Code, Codex and Pi).
func (r *spendReporter) start(ctx context.Context) {
	if r.store == nil {
		return
	}
	scope := spendScope(r.store)
	var last instanceapi.SummarySpend
	update := func() {
		costs, err := r.store.Costs()
		if err != nil {
			r.logger.Debug("Failed to work out what the sessions spent", "error", err)
			return
		}
		now := time.Now()
		last = nextSpend(last, spendOf(costs.Total, now), scope, now)
		r.emitter.SetSpend(last)
	}
	go func() {
		update()
		ticker := time.NewTicker(spendInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				update()
			}
		}
	}()
}
