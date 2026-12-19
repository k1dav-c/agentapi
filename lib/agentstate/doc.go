// Package agentstate holds the values that describe a native agent's state
// and what it waits on, as the HTTP API, the summary, webhooks and the
// state database carry them:
//
//   - [Capabilities] (which optional operations the agent supports; clients
//     decide from these, never from the agent type), [LoginRequired],
//     [Settings] and [AgentUsage], with the [AccountIdentity] whose rate
//     limits it reports ([AccountID] hashes the CLI's IDs for it);
//   - [Request] and [RequestState], the approvals, questions and plans the
//     agent waits on, with their status and response capability;
//   - [LimitStop] and [RetryWait], the usage limit stop or failed turn
//     that holds the queue;
//   - [ProviderHealth], how a model provider answered through the
//     provider proxy over the last hour;
//   - [DriftEntry], something the agent's CLI sent or its session log held
//     that Tendyard doesn't understand (lib/drift collects them);
//   - [ConversationState], the conversation's state that native.Observer
//     gets whole (StateChanged), with the [StoredState] that survives a
//     Tendyard restart.
//
// A new piece of conversation state is a field of ConversationState, or of
// StoredState if it survives a restart; follow the checklist in
// docs/architecture.md ("New state must follow the observer and
// persistence contracts").
//
// lib/native produces these values. lib/convstate, lib/httpapi,
// lib/instanceapi, lib/webhook, lib/statedb, lib/hub, lib/provider and
// lib/providerproxy use them without depending on lib/native. The package
// is a leaf: it imports only huma and lib/util, for the enums' Schema
// methods.
package agentstate
