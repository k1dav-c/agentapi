// Package provider describes the model providers Claude Code and Codex can
// run on instead of their own: endpoints such as a LiteLLM gateway that speak
// the Anthropic Messages API (Claude Code) or the OpenAI Responses API
// (Codex). A provider is defined in the providers section of
// ~/.agentapi/config.yaml ([ConfigKey]) or on the hub; a session switches to
// it like it switches models. [Default] is the agent's own provider.
//
// # Source
//
// A [Source] is the providers a server offers. [Source.List] reads the config
// file again when its modification time changed and returns its providers,
// then the hub's whose ID the file doesn't define: the file wins on an ID.
// [Source.Models] returns the models a provider defines, else those
// GET <base_url>/models lists ([ListModels]), kept 10 minutes per ID, URL and
// key and then refreshed in the background; a failed list isn't made again
// for a minute. [Provider.OpenAIBaseURL] and [Provider.ClaudeBaseURL] are the
// two APIs' bases. A provider's API key is never in its JSON. A Source is safe
// for concurrent use.
//
// # Prices
//
// [Provider].Prices holds its models' prices per million tokens ([ModelPrice],
// json:"-", so no API returns them): the config file's prices (source
// [SourceManual]) or those the hub resolved, which travel sealed with the
// providers. [Source.Prices] gives lib/sessions a [PriceTable].
//
// # The hub's providers
//
// [HubSync] posts [SyncPath] to the joined hub every minute ([HubSync.Start];
// lib/httpapi syncs once, 5 s at most, before the agent starts), naming
// its machine and signed with the webhook's secret as webhook events are:
// the machine's own key, or the hub's shared secret (lib/hubsync, which HubSync
// wraps). The answer is sealed
// with AES-256-GCM under a key derived from that secret ([Seal], [Open]) and carries
// a proof bound to the request's nonce, so an older answer can't be replayed;
// an answer without it is refused. Each answer is kept sealed in
// hub-providers.json beside the config file ([Source.HubCachePath]), and
// [HubSync.Restore] puts it back before the first sync; until the hub answers,
// [Source.HubSettled] is false. A new secret at the same URL is the same
// hub (the machine moved to its own key, or rotated it): a cache it can't
// open goes quietly. When the hub changes (another URL, or none), HubSync
// drops its providers and the cache and calls OnChange, so
// the agent leaves a provider of the previous hub (lib/httpapi has the
// conversation call native.Conversation.LeaveProviders). A HubSync is used
// by one goroutine.
//
// The hub HubSync trusts is the [JoinedHub]: the webhook the server started
// with, or the one agentapi hub join or leave wrote to the config file since.
// Never the webhook PUT /webhook set: a client of the API could otherwise
// point the agent at a hub of its own and keep it across restarts.
//
// [KeepKeyOnOrigin] drops the key (Authorization, x-api-key) when a model
// list's redirect leaves the provider's origin. The provider proxy
// (lib/providerproxy) follows no redirect at all.
//
// Users: cmd/server (the Source), lib/httpapi (settings, HubSync, the
// summary's spend), lib/native and the claude and codex adapters (switches,
// launches), lib/providerproxy, lib/sessions and lib/providerlog, and the hub
// (lib/hub, lib/hub/providers), which keeps its own providers and seals them
// for the sync.
package provider
