package httpapi

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/provider"
	"github.com/coder/agentapi/lib/providerproxy"
	"github.com/coder/agentapi/lib/webhook"
)

// providerHealthInterval is how often the summary's provider_health is
// worked out again: it changes with each call, and its hour moves on.
const providerHealthInterval = 30 * time.Second

// modelProviders is what the server does with the model providers beside
// the conversation: it keeps the hub's providers in source
// (syncHub), records which provider each of the agent's sessions runs on
// in the provider ledger, and reports each provider's health through the
// proxy (GET /settings, the summary's provider_health). Its parts are nil
// for an agent that can't run on providers.
type modelProviders struct {
	source  *provider.Source     // the model providers, which name the costs'
	proxy   *providerproxy.Proxy // where the agent calls them
	ledger  *ledgerWriter        // appends to the provider ledger
	emitter *convstate.EventEmitter
	logger  *slog.Logger
}

// health is the health of the provider id over the last hour; nil without
// a proxy.
func (p *modelProviders) health(id string) *agentstate.ProviderHealth {
	return p.proxy.Health(id)
}

// summaryHealth is the health of the providers the agent called over the
// last hour, by ID.
func (p *modelProviders) summaryHealth() []instanceapi.SummaryProviderHealth {
	all := p.proxy.AllHealth()
	var out []instanceapi.SummaryProviderHealth
	for _, id := range slices.Sorted(maps.Keys(all)) {
		out = append(out, instanceapi.SummaryProviderHealth{Provider: id, ProviderHealth: all[id]})
	}
	return out
}

// refreshHealth puts the providers' health in the summary now, for an
// agent that can run on providers.
func (p *modelProviders) refreshHealth() {
	if p.proxy != nil {
		p.emitter.SetProviderHealth(p.summaryHealth())
	}
}

// startHealth puts the providers' health in the summary every
// providerHealthInterval until ctx ends, and GET /summary does at once,
// for an agent that can run on providers.
func (p *modelProviders) startHealth(ctx context.Context) {
	if p.proxy == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(providerHealthInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				p.refreshHealth()
			}
		}
	}()
}

// syncHub keeps the hub's providers in source until ctx ends. The first
// sync is done before it returns, so before the agent starts, which may
// start on one of them; changed is called whenever the hub changed. The
// hub is the one startup (the webhook the server started with) or
// agentapi hub join named, never one PUT /webhook set: see
// provider.JoinedHub.
func (p *modelProviders) syncHub(ctx context.Context, startup webhook.Config, changed func()) {
	if p.source == nil {
		return
	}
	joined := provider.NewJoinedHub(p.source.ConfigPath(), startup.URL, startup.Secret)
	sync := &provider.HubSync{
		Source:    p.source,
		Hub:       joined.Hub,
		Logger:    p.logger,
		CachePath: p.source.HubCachePath(),
		OnChange:  changed,
	}
	// What the hub answered last time stands in until it answers.
	sync.Restore()
	first, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := sync.Sync(first); err != nil {
		p.logger.Warn("Couldn't get the hub's model providers; trying again in a minute", "error", err)
	}
	go sync.Run(ctx)
}

// stop closes the proxy, once the agent stopped and nothing calls a
// provider, and waits for the provider ledger to have what the agent
// reported.
func (p *modelProviders) stop() {
	if err := p.proxy.Close(); err != nil {
		p.logger.Warn("Failed to close the model provider proxy", "error", err)
	}
	p.ledger.wait()
}
