// Package instanceapi is the contract between a Tendyard instance and the
// clients that watch many (the hub, agentapi list, the registry):
//
//   - who an instance is ([WebhookInstance], in its webhook events, its
//     summary and its registry entry), and {ip} in its public URL
//     ([ExpandPublicURL], [ExpandIP]);
//   - its summary ([SummaryBody]: GET /summary, summary_update), including
//     the agent CLI's version and update ([AgentCLI]) and its protocol
//     drift (agentstate.DriftEntry, from lib/drift);
//   - the envelope of its webhook events ([WebhookEvent], with
//     [EventInsightsBatch], the insights it sends a hub,
//     [EventTasksBatch], its [TaskCard]s, and [EventGitRepos], the
//     [GitRepo]s around it) and their
//     signature: [Sign] is the hex HMAC-SHA256 of "<timestamp>.<body>"
//     keyed with the secret, and [Verify] refuses one more than [MaxSkew]
//     (10 minutes) away from now. [SignRequest] signs any request that
//     way (a launcher's events and token requests, the providers' sync,
//     agentapi hub join's check); [SignRequestAt] signs a webhook event at
//     the time it was made, on every attempt;
//   - a machine's own key, which signs in place of the hub's shared secret
//     (machine.go): [DeriveMachineKey] from an X25519 exchange at
//     agentapi hub join (POST [EnrollPath]) or rotate ([RotatePath]), its
//     [Fingerprint], and [ClaimedMachine], the machine an event's instance
//     says it is on, whose key the hub checks it with;
//   - what an agent asks the hub through agentapi mcp ([AgentQuery], signed
//     with the machine's own key, at [AgentQueryPath]);
//   - what a hub shows of an instance ([StateOf], [AttentionKey]);
//   - [MinSupportedVersion], the oldest release the hub, its launchers and
//     agentapi hub join support as a peer;
//   - [AgentType] and [Agents]: the agents Tendyard runs, with the name
//     --type, the launcher and the dispatch know each by and its display
//     name. cmd/server, lib/host and lib/dispatch share it.
//
// It holds types and small pure functions only, so a client depends on it
// rather than on the server. It imports only lib/agentstate and lib/util of
// this repository, never lib/native or lib/httpapi. The OpenAPI schema
// names a type by its Go name, whichever package holds it.
package instanceapi
