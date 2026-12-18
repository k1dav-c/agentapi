// Package native drives coding agents through their own structured
// protocols instead of a terminal: Claude Code's stream-json, Codex's
// app-server JSON-RPC, Pi's RPC mode and the Agent Client Protocol of
// Antigravity CLI (agy acp). An [Adapter] speaks one agent's protocol; a
// [Conversation] turns its events into the conversation state the HTTP
// API serves.
//
// The adapters live in the subpackages claude, codex, pi, agy and demo (a
// simulated agent). agentio, jsonrpc and procutil hold what they share;
// nativetest has a scriptable fake adapter. lib/httpapi runs the
// conversation, cmd/server builds the factories, and internal/protorecord
// records and replays the adapters' protocols.
//
// # Adapters and the Sink contract
//
// A [Factory] creates an adapter for a [Resume]: a new session, a resumed
// one (Ref), a copy of one (Fork), or a new one that carries another
// session's messages (Carry). The adapter reports what its agent does
// through a [Sink]:
//
//   - Sink calls for one adapter never overlap; adapters make them from
//     their read loop. [SerialSink] serializes them for an adapter that
//     calls from more than one goroutine.
//   - Neither side holds a lock while it calls the other: the adapter
//     calls the Sink with its locks released, and the conversation calls
//     the adapter without its own lock.
//   - A rich message is sent whole each time it grows, not as a delta.
//   - Message and request IDs never repeat across the adapters of one
//     factory, as a conversation outlives its adapters ([IDPrefix]).
//   - The Sink copies what it keeps.
//
// Optional interfaces add what not every agent has: [Configurable]
// (settings, with changes the agent makes reported through
// [SettingsSink]), [Compacter], [UsageSink] and [ProviderRunner].
// agentstate.Capabilities tells clients which operations an agent offers;
// they never decide from the agent type.
//
// # Lifecycle
//
// The agent's lifecycle is a state machine with one owner, specified in
// docs/specs/native-lifecycle.md and implemented in machine.go. Every
// lifecycle event goes through one transition function, stepLocked, under
// the conversation's lock. It moves the phase and returns effects (a
// launch, a timer, an account lookup) that run unlocked and post their
// results back as events carrying their attempt; events of an older
// attempt are dropped. The factory runs inside a transition, so a stale
// launch never creates an adapter. Only machine.go changes the phase, the
// attempt and the adapter. TestLifecycleModel checks the spec's
// invariants with random event sequences.
//
// The [Supervisor] keeps the record of each replacement of the agent. The
// server's replacements begin with [Conversation.BeginRestart],
// [Conversation.BeginSwitch], [Conversation.BeginRelaunch] and
// [Conversation.BeginProviderSwitch] and run through [Replacement.Run];
// they refuse each other and take the place of the conversation's own (an
// exit, a provider recovery, a login retry, an account auto-switch). Each
// counts once (Generation) and is reported through
// [Observer.Replacement]. [Supervisor.Gate] decides whether a turn may
// start.
//
// An agent that exits on its own is started again on its session after
// the next of [Policy].RestartDelays (2, 10 and 30 s by default); the
// count starts over once an agent ran 5 minutes. A start that finds no
// login ([LoginRequiredError]) is tried again every LoginRetryInterval
// (5 s) or on [Conversation.RetryLogin].
//
// # Turns, requests and the queue hold
//
// A turn starts only while the agent is idle; otherwise StartTurn returns
// conv.ErrMessageValidationChanging and the server queues the message. A
// write the agent didn't confirm ([ErrUnconfirmed]) may still have reached
// it, so its turn or answer stays in flight until the agent's events end
// it. Requests (approvals, questions, plans) reach the adapter at most
// once and expire when the turn ends; secret answers are redacted
// everywhere except in what the agent gets.
//
// A turn a usage limit stopped, or one that failed on a transient error,
// holds the queue (hold.go): a conversation has at most one hold, which a
// turn ends. [ClassifyFailure] orders the reasons: a limit, then a login
// problem, then a transient error. [Conversation.ContinueIfDue] sends the
// continuation or retry on the server's queue tick. [Policy] holds
// --auto-continue, --account-auto-switch, --retry-delays and the restart
// delays.
//
// # Providers and accounts
//
// An adapter that implements [ProviderRunner] starts on Resume.Provider
// and switches with SwitchProvider, or returns a [RelaunchError] when the
// switch needs a new process (Claude Code back to its own provider; every
// Codex switch, with Carry). [Conversation.ApplySettingsAndRelaunch] then
// prepares the replacement in the settings lock and starts it once the
// lock is released; a settings change meanwhile gets [ErrReplacing]. After
// a switch that left the provider unknown, the conversation relaunches on
// the previous known provider once the turn ends. The agent reaches a
// provider only through the provider proxy ([ProviderEndpoint]), never
// with its key. Config.ProviderUsed reports which provider each session
// runs on, for the provider ledger.
//
// [Accounts] are directories the agent is pointed at (lib/accounts). The
// conversation resolves the chosen account before each launch
// (Resume.Account); a change of account is a replacement on the same
// session, allowed while the agent waits for a login. With
// Policy.AccountAutoSwitch a usage limit stop moves to the next account.
//
// # Locking
//
// Conversation.mu guards the conversation, the lifecycle and the
// supervisor's state; it is never held while an adapter is called. The
// settings lock, a one-slot semaphore, serializes settings changes and is
// taken before mu. The [Observer], the conv.Emitter and Config.ProviderUsed
// are called with mu held and must not block or call back into the
// conversation. The complete lock order, with the server's locks, is
// written once, on httpapi.Server.mu.
package native
