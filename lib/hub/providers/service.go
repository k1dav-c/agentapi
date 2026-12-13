// Package providers is the hub's model providers (GET and PUT
// /api/providers, POST /api/providers/check), which the AgentAPIs that
// report to the hub get with their models' prices, and those prices: the
// hub's copy of OpenRouter's public list (prices.go, openrouter.go;
// POST /api/providers/prices, GET /api/providers/openrouter). lib/hub
// mounts its routes and serves the AgentAPIs' signed sync with Synced.
package providers

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"reflect"

	"github.com/coder/quartz"
	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/hub/internal/hubkit"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/jsonstate"
	"github.com/coder/agentapi/lib/provider"
)

// The documents of the hub's database the providers keep: providers.json
// and openrouter.json of a hub before it, as those files had them.
const (
	DocProviders  = "providers"
	DocOpenRouter = "openrouter"
)

// The policies of providers.json and openrouter.json (jsonstate.Load),
// which the hub imports once, and of the documents that keep them.
var (
	// openrouter.json: ignored until the next refresh replaces it.
	openRouterPolicy = jsonstate.Options{Version: priceCacheFormat, Unversioned: true, OnDamaged: jsonstate.Drop}
	// providers.json: the hub doesn't start rather than lose the
	// providers' keys. A file written before it had a version reads as
	// version 1.
	providersPolicy = jsonstate.Options{Version: providersVersion, Unversioned: true, Program: "hub"}
)

// ImportProviders imports providers.json of a hub before the database.
func ImportProviders(logger *slog.Logger) func(*sql.Tx, string) (bool, error) {
	return hubkit.ImportDocument(DocProviders, providersVersion, providersPolicy, func() any { return &providersFile{} }, logger)
}

// ImportPrices imports openrouter.json of a hub before the database.
func ImportPrices(logger *slog.Logger) func(*sql.Tx, string) (bool, error) {
	return hubkit.ImportDocument(DocOpenRouter, priceCacheFormat, openRouterPolicy, func() any { return &priceCache{} }, logger)
}

// WireTypes are the bodies of the providers' routes, for the hub's schema.
var WireTypes = []reflect.Type{
	reflect.TypeFor[providersBody](),
	reflect.TypeFor[providersChange](),
	reflect.TypeFor[providerCheck](),
	reflect.TypeFor[providerCheckResult](),
	reflect.TypeFor[openRouterModels](),
}

// Config is what the providers keep their state in and reach OpenRouter
// with.
type Config struct {
	// DB is the hub's database; nil keeps nothing.
	DB *hubdb.DB
	// OpenRouterURL is OpenRouter's list (OpenRouterModelsURL); empty
	// looks no price up.
	OpenRouterURL string
	// Client reaches OpenRouter.
	Client *http.Client
	Logger *slog.Logger
	Clock  quartz.Clock
}

// Service is the hub's model providers and their models' prices.
type Service struct {
	store  *providerStore
	prices *priceBook
	logger *slog.Logger
	clock  quartz.Clock
}

// New returns the providers config.DB keeps, with the prices it kept.
func New(config Config) (*Service, error) {
	store, err := newProviderStore(config.DB)
	if err != nil {
		return nil, err
	}
	prices := newPriceBook(config.DB, config.OpenRouterURL, config.Client, config.Logger, config.Clock)
	return &Service{store: store, prices: prices, logger: config.Logger, clock: config.Clock}, nil
}

// Mount adds the providers' routes for signed-in browsers.
func (s *Service) Mount(r chi.Router) {
	r.Get("/api/providers", s.getProviders)
	r.Put("/api/providers", s.setProviders)
	r.Post("/api/providers/check", s.checkProvider)
	r.Post("/api/providers/prices", s.refreshPrices)
	r.Get("/api/providers/openrouter", s.searchOpenRouter)
}

// Run refreshes the prices as they get old until ctx ends (priceBook.run).
func (s *Service) Run(ctx context.Context) {
	s.prices.run(ctx, s.store.get)
}

// Synced is the providers, keys included, with their models' prices, as
// the AgentAPIs get them (POST /api/providers/sync).
func (s *Service) Synced() []provider.Provider {
	list, choices, _ := s.store.state()
	for i, p := range list {
		list[i].Prices = s.prices.prices(p, choices[p.ID])
	}
	return list
}
