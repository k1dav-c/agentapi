// Package httpapi is the HTTP server of `agentapi server`: the API one
// Tendyard instance serves for its agent, and the embedded chat.
//
// [NewServer] builds the server from a [ServerConfig] ([NativeConfig] holds
// the agent's factory, its native.Policy, its providers and accounts);
// [Server.Start] listens and serves, [Server.Stop] shuts down. cmd/server
// is the only user. [CheckConfig] checks a configuration without starting
// anything, for the hidden --validate.
//
// # Routing
//
// chi routes and huma registers the typed operations, from which `make gen`
// writes openapi.json. Every request goes through, in order: the Host check
// (lib/httpmw), request logging, compression, CORS, the cross-origin check
// and, with --api-token, token auth (newRouter in server.go). Token auth
// runs after CORS so a 401 carries the CORS headers. Routes outside huma
// serve the chat (/chat/*), uploaded images (/uploads/{checksum}/{name}),
// workspace images and PDFs (/files/image, /files/pdf) and the terminal's
// WebSocket (/terminal/ws).
//
// Huma names a schema after the Go type, whichever package declares it, so
// the handlers use types such as convstate.StatusChangeBody,
// instanceapi.SummaryBody and webhook.Config as they are, without aliases.
//
// # Conversation core and feature modules
//
// [Server] holds the conversation: the native.Conversation and its
// native.Supervisor, the convstate.EventEmitter, the message queue, the
// state database and the modules it wires. Server.mu guards only the
// conversation: messages and their queue, answers, handoff replies, the
// start of a replacement of the agent.
//
// Every other feature is a module with its own fields, its own lock and a
// narrow view of the server: fileAPI (over lib/workspacefs), gitAPI (over
// lib/gitdraft), terminalAPI (lib/shellterm), uploadAPI, authAPI,
// webhookAPI (lib/webhook), hubKeyAPI (hub_key.go: the machine's own key
// from its hub, in the config file every server follows), sessionAPI (lib/sessions), summaryAPI,
// accountAPI, modelProviders, spendReporter, driftReporter (the summary's
// drift and GET /drift, from the lib/drift collector cmd/server makes),
// insightsAPI (insights.go: POST /insights, the chat's usage events, and
// what the instance sees of its agent, read from the emitter like the
// webhook's observer, counted by day and sent to the hub every 5 minutes
// as insights.batch, and once more as the server stops; nothing is kept
// without a hub or while the hub's insights are off), taskCards
// (taskcards.go: each task as it starts and ends, sent to the hub as
// tasks.batch and kept in the state database until the hub took it), gitRepoReporter
// (gitrepos.go: the lib/gitrepos around the working directory, sent to the
// hub as git.repos now and then), uploadPruner and instanceRegistry. The two updates, updater (POST /update) and agentCLI
// (POST /agent/update), reach the conversation only through updateHost and
// relaunchHost, which Server implements; both wait for the agent to be
// idle with one run (idleRun, idleWaiter in idle_restart.go) and register
// their holds on the supervisor (registerHolds).
//
// # Locking
//
// The lock order is written once, on the mu field of Server (server.go):
// the conversation's settings lock, Server.mu, the conversation's lock,
// one feature module's lock, the emitter's lock, then the webhook
// dispatcher's and the state database's. The queue's, the handoff's, the
// upload store's and the ledger writer's locks are taken last, with
// nothing called while they are held.
//
// Under the emitter's lock only non-blocking calls are made: the state
// database's Persister, the dispatcher's StatusChanged and Instance.
//
// # The queue and turns
//
// Messages sent while the agent is busy, and a human reply to its last
// message (POST /handoff/reply), wait in the queue (queue.go). A loop
// tries the head every 500 ms; a continuation or retry that is due goes
// first (beforeQueue). A rejected message gets up to 5 attempts; one that may
// have been delivered (native.ErrUnconfirmed) is dropped at once. Every
// caller asks turnGateLocked (turngate.go) whether a turn may start, which
// asks native.Supervisor.Gate. The queue is stored on every change
// (queueStore in statedb.go), so a message that went out isn't sent again
// after a crash.
//
// # Events
//
// GET /events streams the emitter's events as server-sent events, with a
// heartbeat every 15 s. task_update, queue_update and session_sync go only
// to clients with ?sync=1; summary_update goes only to ?only=summary.
// The lists (/messages, /rich-messages, /timeline, /tasks) come a page of
// tasks at a time (history.go), from memory or the state database.
package httpapi
