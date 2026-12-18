// Package providerproxy is the local proxy the agents call model providers
// through, so that an agent never gets a provider's API key.
//
// [Proxy.Endpoint] starts it on first use: it listens on 127.0.0.1:0 with a
// token of 32 random bytes made for the process, and returns the bases the
// agent calls ([Endpoint]: /<id>/anthropic for Claude Code, /<id>/openai for
// Codex) and the token, which the agent uses as its API key. A server whose
// agent never runs on a provider opens no port. Without a proxy, or one that
// can't listen, the launch or switch fails rather than hand over the key.
//
// # Calls
//
// A call must carry the token (Authorization: Bearer or x-api-key, compared
// in constant time), else it gets 401 and the provider isn't contacted.
// /<id>/anthropic/<rest> goes to the provider's ClaudeBaseURL()/<rest> and
// /<id>/openai/<rest> to its OpenAIBaseURL()/<rest>, with the query, for the
// provider [Providers].Lookup has now (404 without one; 400 for a . or ..
// segment, so a call stays under the base URL). The agent's credentials stay
// behind and Authorization: Bearer <key> is added. httputil.ReverseProxy
// streams both ways (full duplex, no flush delay); the agent's cancellation
// ends the upstream call. The upstream has 30 s to connect, 15 s for TLS and
// 10 minutes for its headers; the body has no limit.
//
// The client follows no redirect: a gateway could otherwise point a call at
// an address only the machine reaches and stream the answer back. A redirect
// answers 502 and counts as a failure rather than reach the agent, which would
// follow it with the token.
//
// # Health
//
// Each call that ends counts in its provider's health
// (agentstate.ProviderHealth, [Proxy.Health], [Proxy.AllHealth]): each
// minute's calls, failures (no answer, 5xx, 429, a body that broke off) and
// client errors (another 4xx) over the last hour, the time to the answer's
// headers of the latest 100 answers that weren't failures (p50, p95), and the
// last success and failure, with the provider's message from the first 4 KiB
// of the body. A call the agent cancelled before an answer doesn't count.
//
// A Proxy is safe for concurrent use.
//
// Users: cmd/server makes it over the provider.Source and gives it to the
// Claude Code and Codex adapters (through native.ProviderEndpoint) and to
// lib/httpapi, which reports the health in GET /settings and the summary's
// provider_health and closes the proxy on shutdown, after the agent stops.
// nativetest.ProviderProxy stands in for it in adapter tests.
package providerproxy
