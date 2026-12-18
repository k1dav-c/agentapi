// Package providers is the hub's model providers and the prices of their
// models. The Tendyard instances that report to the hub get both through
// POST /api/providers/sync, which lib/hub serves with [Service.Synced].
//
// [Service.Mount] adds the routes for signed-in browsers: GET and PUT
// /api/providers, POST /api/providers/check (the editor's Check
// connection), POST /api/providers/prices and GET
// /api/providers/openrouter. Keys are write-only: GET answers has_key,
// never a key. An edit that leaves a key out keeps the saved one only while
// the provider's endpoints stay the same. PUT replaces the whole list
// against the revision the client read; a stale one gets 409.
//
// Prices come from OpenRouter's public model list (prices.go,
// openrouter.go; [OpenRouterModelsURL]), fetched when a day old and on
// POST /api/providers/prices; an empty [Config].OpenRouterURL looks no
// price up. A model's price is the OpenRouter model chosen for it (an ID,
// or none), else the one its normalized name matches. The list is a cache:
// a copy that can't be read is dropped until the next fetch.
//
// The providers and the cached list are documents in the hub's database
// (lib/hubdb), written at once. [Service] takes the database, an HTTP
// client, a logger and a clock, not the hub.
package providers
