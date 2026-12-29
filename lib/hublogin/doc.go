// Package hublogin is the login tokens the hub gives its machines: a token
// the user made for Claude Code (claude setup-token) or Codex (a ChatGPT
// access token) and entered once on the hub, for the machines they picked.
// An agent without a login of its own runs on it.
//
// A [Source] holds the token for one agent type. [Source.Sync] is the
// hubsync.Sync that keeps it the hub's: POST [SyncPath] every minute, sealed
// for the machine. The hub answers a machine with a key of its own alone,
// only with the tokens it was picked for; lib/hub answers with [AnswerSync].
// The answer is kept, sealed, in hub-logins.json beside the config file
// ([CachePath]).
//
// # When it is used
//
// The agent's own login always wins: the claude and codex adapters ask the
// CLI first, and only when it says it isn't logged in do they take
// [Source.Take]'s token and start it with [Login.Env]. That matters for
// Claude Code, whose variable would otherwise outrank its /login. Only the
// default account of lib/accounts takes one: a named account waits for the
// login the user is making for it. A token past its last day isn't used,
// and one the agent's service refused ([Source.Refused]) not again for 5
// minutes, unless the hub has another by then: an agent that waits for a
// login starts every few seconds.
//
// The token is in the agent's environment, where the agent and the
// commands it runs can read it, like a login's files. It is never logged.
// A token the hub took back stays with the agent that runs on it until that
// starts again.
//
// Source.mu guards a Source, and nothing else is locked under it. Users:
// cmd/server (the Source), lib/httpapi (the sync), lib/native/claude and
// lib/native/codex, lib/gitdraft (through [Source.Env]) and lib/hub.
package hublogin
