// Package convstate keeps the state of the conversation that Tendyard's
// clients read, apart from how they read it (lib/httpapi):
//
//   - EventEmitter stores the messages, rich messages, timeline, requests,
//     status and errors the agent's conversation reports, numbers every
//     change (epoch and seq), and replays and streams them to subscribers.
//   - It derives the tasks (tasks.go) and the summary (summary.go) from
//     them, and keeps the message queue as the server last reported it
//     (queue.go).
//   - With a Persister it hands every change to the state database.
//
// The emitter's lock guards all of it. A subscriber that falls behind its
// buffer is dropped, so nothing the emitter calls under its lock waits on
// one; the Persister, the status change handler and the instance function
// are called under it and must not block either. The lock order is the
// emitter's, then the webhook dispatcher's and the state database's (the
// whole order is written on lib/httpapi's Server.mu).
//
// # Seq and epoch
//
// Every change to a message, rich message, request, task or the queue gets
// the next seq. The epoch names the conversation's history and changes
// when it is rewritten (a message taken back, a reset, a restore after a
// crash): the emitter then closes its subscriptions, and clients reconnect
// for a full replay. [EventEmitter.SubscribeTo] replays only what changed
// since a seq when the epoch matches. A full replay to a client that wants
// session_sync sends the status and errors first, then the tasks the
// newest first. A resumed session with more rich messages than a quarter
// of a subscription's buffer ([EventEmitter.LoadRichMessages]) ends the
// subscriptions rather than streaming them.
//
// # Window
//
// With a state database ([WithHotTasks]) the emitter holds the rich
// messages and timeline events of the latest [DefaultHotTasks] tasks only
// (window.go); the messages and tasks stay whole. [EventEmitter.Page]
// turns a cursor into a run of tasks; the In methods read a page from
// memory and report when it reaches what was let go of, which lib/httpapi
// then reads from the database. A full replay holds the latest
// [DefaultRecentTasks] tasks.
//
// # Tasks and summary
//
// A user message starts a task; it ends when the agent is idle with no
// open request. After an answered request leaves the agent idle, the task
// ends 3 s later unless the agent works again. The server calls
// [EventEmitter.SendingMessage] before it sends one. The summary is worked
// out once per emitter call that changed the conversation, only while a
// summary subscriber exists, and sent as summary_update only when it
// differs. What the server works out beside the conversation (the spend,
// the providers' health, the protocol drift: SetSpend, SetProviderHealth,
// SetDrift) is set on the emitter and goes out the same way. The emitter
// keeps the pending requests and the
// agentstate.MaxClosedRequests that closed last.
//
// [EventEmitter.SetState] takes the native conversation's state whole
// (agentstate.ConversationState) and sends what changed as one
// status_change. Adding a piece of that state follows the checklist in
// docs/architecture.md ("New state must follow the observer and persistence
// contracts").
//
// lib/httpapi owns the emitter; lib/webhook reads it through
// subscriptions, like an /events client.
package convstate
