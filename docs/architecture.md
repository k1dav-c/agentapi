# Architecture

English | [繁體中文](architecture.zh-TW.md)

Tendyard ships one Go binary, `agentapi`, with separate roles for running an agent, coordinating
machines and launching issue jobs. Its implementation separates process control, state and clients.

- **Execution:** native adapters drive Claude Code, Codex, Pi and Antigravity CLI; each `agentapi server` runs one agent.
- **State:** the conversation emitter owns the state clients read, with queues and persistence around it.
- **Access:** the HTTP API, event streams and embedded chat expose that state through shared controls.
- **Coordination:** the hub monitors instances and dispatches issues; host launchers run jobs on workers.

This guide explains how the parts fit together. Each package's own comment (`go doc ./lib/<pkg>`,
in its `doc.go`) lists its types, files and locking rules; this guide links to the packages
instead of repeating them. See the [README](../README.md) for features and usage.

## Contents

- [Adapters report changes through one conversation emitter](#overview)
- [Packages separate transport, state and HTTP concerns](#repository-layout)
- [Startup wires the agent and server; shutdown closes their resources](#startup-and-shutdown)
- [HTTP handlers call the conversation and read the emitter](#the-http-server)
- [Native adapters translate each agent protocol into shared events](#the-native-transport)
  - [A local proxy keeps provider keys out of agent environments](#model-providers)
  - [Accounts are directories the agent is pointed at](#accounts)
- [The emitter keeps conversation state and notifies subscribers](#events-and-the-conversation-state)
  - [New state must follow the observer and persistence contracts](#adding-a-piece-of-conversation-state)
- [The queue serializes messages around agent readiness](#the-message-queue)
- [Stored state restores conversations and hub records after restarts](#persistence)
- [Restarts validate the replacement before handing work over](#restarts-and-updates)
- [The server owns a shared shell alongside the agent](#the-shell-terminal)
- [File endpoints read the workspace through bounded operations](#files)
- [Access controls protect the same capabilities the agent has](#security-model)
  - [Child processes inherit login settings without parent-session secrets](#child-process-environment)
- [The embedded chat reads the same HTTP API as other clients](#the-chat-ui)
  - [The hub page and its frames talk a versioned protocol](#frame-protocol)
- [Package, UI and end-to-end tests cover different boundaries](#testing)
- [Shared contracts keep agents and clients independent](#design-principles)

<a id="overview"></a>

## Adapters report changes through one conversation emitter

```mermaid
flowchart TB
  chat["Chat UI (/chat)"]
  tools["Scripts, bots, other agents"]
  subgraph server["agentapi server"]
    http["HTTP server<br/>lib/httpapi"]
    queue["Message queue"]
    emitter["EventEmitter<br/>lib/convstate"]
    db[("State DB<br/>lib/statedb")]
    shell["Shell terminal<br/>lib/shellterm"]
    native["Native<br/>lib/native"]
    sessions["Earlier sessions, subagents, costs<br/>lib/sessions"]
  end
  proto["claude -p, codex app-server,<br/>pi --mode rpc, agy acp"]
  chat -- "HTTP, SSE" --> http
  tools -- "HTTP, SSE" --> http
  http --> queue --> native
  http --> native
  http --> shell
  http <-- "state, events" --> emitter
  emitter --> db
  native --> proto
  native -. "updates" .-> emitter
  http --> sessions
  proto -. "session logs" .-> sessions
```

The server drives the agent through a `native.Conversation`, which reports changes to the event
emitter. Handlers call the conversation and read state from the emitter. The one path to the state
database is native → observer → emitter → `Persister`.

<a id="repository-layout"></a>

## Packages separate transport, state and HTTP concerns

| Area | Packages |
| --- | --- |
| CLI | [`cmd/`](../cmd/): `server`, `list`, `hub`, `host`, `account`, `restart`, `update`, `stats` |
| Server and HTTP | [`lib/httpapi`](../lib/httpapi/) (routes, queue, modules), [`lib/httpmw`](../lib/httpmw/) (what the server and the hub share: Host and origin checks, compression, the embedded chat and its CSP) |
| Conversation state | [`lib/convstate`](../lib/convstate/) (the emitter), [`lib/conversation`](../lib/conversation/), [`lib/transcript`](../lib/transcript/), [`lib/agentstate`](../lib/agentstate/) (the values native agents report; a leaf package) |
| Agents | [`lib/native`](../lib/native/) and one package per adapter (`claude`, `codex`, `pi`, `agy`, `demo`), with [`agentio`](../lib/native/agentio/), [`jsonrpc`](../lib/native/jsonrpc/), [`procutil`](../lib/native/procutil/) and [`nativetest`](../lib/native/nativetest/) |
| Sessions and cost | [`lib/agentlog`](../lib/agentlog/) (one log format per agent), [`lib/sessions`](../lib/sessions/), [`lib/pricing`](../lib/pricing/), [`lib/drift`](../lib/drift/) (protocol drift) |
| Providers and accounts | [`lib/provider`](../lib/provider/), [`lib/hublogin`](../lib/hublogin/) (the hub's login tokens), [`lib/hubsync`](../lib/hubsync/) (how both come from the hub), [`lib/hubjoin`](../lib/hubjoin/) (the machine's key), [`lib/providerproxy`](../lib/providerproxy/), [`lib/providerlog`](../lib/providerlog/), [`lib/accounts`](../lib/accounts/), [`lib/agenthome`](../lib/agenthome/), [`lib/procenv`](../lib/procenv/) |
| Persistence | [`lib/statedb`](../lib/statedb/) (conversations), [`lib/hubdb`](../lib/hubdb/) (the hub), [`lib/writeretry`](../lib/writeretry/), [`lib/atomicfile`](../lib/atomicfile/), [`lib/filelock`](../lib/filelock/) |
| Workspace | [`lib/workspacefs`](../lib/workspacefs/), [`lib/gitdraft`](../lib/gitdraft/), [`lib/gitrepos`](../lib/gitrepos/), [`lib/htmlpreview`](../lib/htmlpreview/), [`lib/shellterm`](../lib/shellterm/) |
| Webhooks and contracts | [`lib/webhook`](../lib/webhook/), [`lib/instanceapi`](../lib/instanceapi/) (instance ↔ hub), [`lib/hostapi`](../lib/hostapi/) (launcher ↔ hub), [`lib/handoff`](../lib/handoff/), [`lib/insights`](../lib/insights/) (the insights' vocabulary and counting; a leaf package) |
| Hub | [`lib/hub`](../lib/hub/) with [`activity`](../lib/hub/activity/), [`usage`](../lib/hub/usage/), [`limits`](../lib/hub/limits/), [`fleetdrift`](../lib/hub/fleetdrift/), [`insights`](../lib/hub/insights/), [`tasks`](../lib/hub/tasks/), [`repos`](../lib/hub/repos/), [`providers`](../lib/hub/providers/), [`logins`](../lib/hub/logins/), [`orgreport`](../lib/hub/orgreport/) and [`machinekeys`](../lib/hub/machinekeys/), [`lib/dispatch`](../lib/dispatch/), [`lib/github`](../lib/github/), [`lib/webpush`](../lib/webpush/), [`lib/jsonapi`](../lib/jsonapi/), [`lib/sse`](../lib/sse/), [`lib/netguard`](../lib/netguard/), [`lib/netaddr`](../lib/netaddr/) |
| Statistics | [`lib/orgstats`](../lib/orgstats/) (what a hub reports to an organization) and [`collector`](../lib/orgstats/collector/) (`agentapi stats serve`), [`lib/signinlimit`](../lib/signinlimit/) (the sign-in limit it shares with the hub) |
| Launcher | [`lib/host`](../lib/host/) |
| Machine | [`lib/userconfig`](../lib/userconfig/), [`lib/registry`](../lib/registry/), [`lib/selfupdate`](../lib/selfupdate/), [`lib/logctx`](../lib/logctx/), [`lib/util`](../lib/util/) |
| Internal | [`internal/version`](../internal/version/), [`internal/protorecord`](../internal/protorecord/) (recorded protocol fixtures), [`internal/docscheck`](../internal/docscheck/), [`internal/changelog`](../internal/changelog/) |
| Clients and tests | [`chat/`](../chat/) (Next.js), [`e2e/`](../e2e/) |

The internal imports point one way, from the commands to the leaves:

- `cmd/server` → `lib/httpapi` → `lib/convstate`, `lib/webhook`, `lib/native`, `lib/statedb`,
  `lib/httpmw`, `lib/workspacefs`, `lib/gitdraft`, `lib/gitrepos`. Only the server reaches `lib/native`.
- `lib/convstate`, `lib/webhook` → `lib/instanceapi` → `lib/agentstate` → `lib/util`. The native
  adapters and `lib/statedb` also depend on `lib/agentstate`, not on each other.
- `lib/statedb`, `lib/hubdb` and `lib/webhook` → `lib/writeretry`, which imports no package of the
  repository.
- `lib/httpapi`, `lib/hub` and `lib/hub/insights` → `lib/insights` → `lib/util`: the pages, the
  instances and the hub share one vocabulary of insights.
- `cmd/hub`, `lib/hub` → `lib/instanceapi`, `lib/httpmw`: the hub doesn't build the server.
- `lib/hub` → `lib/dispatch` → `lib/hostapi`, `lib/github`, `lib/jsonapi`: the hub doesn't build
  the launcher.
- `cmd/stats` → `lib/orgstats/collector` → `lib/orgstats` → `lib/insights`, and `lib/hub/orgreport` →
  `lib/orgstats`: the collector and the hub share only the report.
- `cmd/mcp` → `lib/hubmcp` → `lib/instanceapi`: a client of the hub, which imports neither the hub nor
  the server.
- `cmd/host` → `lib/host` → `lib/hostapi`, `lib/instanceapi`, `lib/jsonapi`, and `lib/sessions`
  and `lib/accounts` for the machine's usage: the launcher doesn't build the server or the hub.

<a id="startup-and-shutdown"></a>

## Startup wires the agent and server; shutdown closes their resources

`agentapi server [flags] -- <agent command>` (`cmd/server`):

1. Flags come from the command line, `AGENTAPI_*` variables or `~/.agentapi/config.yaml`
   (`--config`), in that order. A leading `~` is the home directory. `{port}` and `{hostname}`
   in `--state-db`, `--pid-file` and `--public-url` are filled in at startup. `{ip}` in
   `--public-url` stays: the webhook dispatcher fills it in for each event, summary and registry
   entry with the source address of the route to the webhook URL, looked up in the background.
   The agent type is `--type`, else the agent command's name; any other agent is refused. A
   server without `--state-db` gets one beside the config file, named after its port, agent and
   working directory (none on port 0; `off` turns it off).
2. The command builds a `native.Factory` for the agent type. Each adapter checks the agent's
   arguments first and refuses the ones that conflict with its protocol.
3. With a state database, `statedb.Open` opens it, takes its exclusive lock and migrates it.
4. `httpapi.NewServer` creates the emitter, restores the saved state (refusing a file written for
   another agent type or working directory), creates the conversation, registers the routes, and
   starts the conversation, the queue loop and the webhook dispatcher. `Start` listens, writes the
   registry entry and serves.
5. On SIGINT, SIGTERM or SIGHUP, the webhook sends `instance.stopped` (2 s at most) and the
   registry entry goes. A restart under way is cancelled, the HTTP server shuts down, the queue
   loop stops, the agent and the shell are closed, and the state database is flushed and closed.
   SIGUSR1 flushes the state database without stopping. An agent that exits doesn't stop the
   server: the conversation starts it again.
6. SIGUSR2, or an update through the API, restarts the server in place. The server first runs the
   new program with `--version`, then with its arguments plus the hidden `--validate`, 10 s each.
   `--validate` resolves the configuration as a start does and checks what it can without starting
   anything or writing a file. If a check fails, the server logs why and goes on. Otherwise it stops
   as in step 5, keeps its PID file and `exec`s the program again.

   A token a bare `--api-token` generated goes along in `AGENTAPI_GENERATED_API_TOKEN`, so clients
   stay signed in. Without a state database, the initial prompt's delivery and the agent's session
   go along in `AGENTAPI_INITIAL_PROMPT_SENT` and `AGENTAPI_RESUME_SESSION`: the new program reads
   the session's log as `POST /sessions/{id}/resume` does and resumes it. The queue, requests,
   chosen settings and holds aren't carried. Each registry entry says the server restarts in place
   (`restarts_in_place`), for `agentapi restart`.

<a id="the-http-server"></a>

## HTTP handlers call the conversation and read the emitter

[`lib/httpapi`](../lib/httpapi/) uses chi for routing and huma for typed operations. Huma also
produces the OpenAPI schema, which `make gen` writes to `openapi.json`. Requests pass through this
middleware in order:

1. Host authorization: the `Host` header must name an allowed host (the port is ignored).
2. Request logging. A successful read logs at Debug, so a client that polls `GET /status` doesn't
   fill the log; changes and refusals log at Info, server errors at Warn.
3. Compression of text, JSON, event streams and the chat's files. The hub uses the same middleware.
4. CORS for the allowed origins, with credentials, so the chat's cookie works from another origin.
5. Cross-origin protection: a state-changing browser request from an untrusted origin is refused.
   A WebSocket upgrade counts as one, though it is a GET.
6. Token auth, with `--api-token`: a Bearer token or the chat's session cookie. It runs after CORS,
   so preflights pass and a 401 carries the CORS headers the chat needs to read it.

`Server` holds the conversation core: the native conversation and its supervisor, the emitter,
the queue, the state database. `Server.mu` guards only the conversation. Every other feature (files,
git, terminal, uploads, auth, webhook, sessions, summary, providers, spend, accounts, the two
updates) is a module with its own fields and lock and a narrow view of the server. The updates reach
the conversation only through two interfaces, so the one step of each that needs the agent
idle runs under `Server.mu`.

The lock order is written once, on `Server.mu` in `lib/httpapi/server.go`: the conversation's
settings lock, `Server.mu`, the conversation's lock (which guards the supervisor too), one feature
module's lock, the emitter's, then the webhook dispatcher's and the state database's.

`lib/httpapi` wires three packages that don't know HTTP. Under its lock the emitter calls only what
doesn't block: the `Persister` (the state database queues the writes), the webhook's status handler
(which queues) and the instance in the summary. The webhook reads the emitter only through
subscriptions, like an `/events` client. The file viewer's reads go through
[`lib/workspacefs`](../lib/workspacefs/), whose refusals become 400, 403 or 404. Huma names a
schema after its Go type, whichever package declares it, so handlers use those packages' types
without aliases.

<a id="the-native-transport"></a>

## Native adapters translate each agent protocol into shared events

```go
// lib/conversation (imported as conv)
type Emitter interface {
	EmitMessages([]Message)
	EmitStatus(Status) // initializing, changing or stable
	EmitError(message string, level ErrorLevel)
}
```

`stable` becomes the API's `stable` status (the agent is idle, or only waits for an answer);
`initializing` and `changing` become `running`.

```mermaid
flowchart LR
  http["HTTP handlers"] -- "StartTurn, Steer, Interrupt,<br/>Respond, ApplySettings, Compact" --> conv["native.Conversation"]
  conv -- "calls" --> adapter["Adapter<br/>claude, codex, pi, agy, demo"]
  adapter -- "stdin" --> proc["Agent process"]
  proc -- "stdout" --> adapter
  adapter -- "Sink events" --> conv
  conv -- "Emitter: messages, status" --> emitter["EventEmitter"]
  conv -- "Observer: state, rich messages,<br/>requests, session" --> observer["nativeObserver"]
  observer --> emitter
  emitter -- "Persister" --> db[("State DB")]
```

[`lib/native`](../lib/native/)'s `Conversation` runs the conversation on top of an `Adapter`, one
per agent protocol:

```go
// lib/native
type Adapter interface {
	Start(ctx context.Context, sink Sink) error
	StartTurn(ctx context.Context, input Input) error
	Steer(ctx context.Context, input Input) error
	Interrupt(ctx context.Context) error
	Respond(ctx context.Context, requestID string, response Response) error
	Capabilities() Capabilities
	Wait() error
	Close() error
}

// Resume says which session an adapter opens: Ref, or a copy of it with
// Fork, or a new one when Ref is empty.
type Factory func(resume Resume) (Adapter, error)
```

- **Sink.** An adapter reports what its agent does through a `Sink`: turns, rich messages, timeline
  events, requests, the session's name and reference, a lost login, errors. Sink calls come from
  the adapter's read loop and never overlap. A rich message is sent whole each time it grows (a
  snapshot, not a delta). Message and request IDs never repeat across the adapters of one factory,
  because one conversation outlives its adapters.
- **Capabilities.** Optional interfaces add settings, compaction and usage. `Capabilities` says
  which of steer, interrupt, resume, images, settings and compact the agent supports. The API and
  the chat offer operations from these, not from the agent type.
- **Lifecycle.** The agent's lifecycle is a state machine with one owner. The spec is
  [native-lifecycle.md](specs/native-lifecycle.md). Every event that starts, replaces or loses the
  agent goes through one transition function under the conversation's lock. It moves the phase
  (`starting`, `running`, `waitingLogin`, `restartDelay`, `replacing`, `failed`, `closed`) and
  returns effects (a launch, a timer, an accounts lookup) that run without the lock and post their
  results back. Every adapter belongs to an attempt; events from an older adapter, timer or launch
  are dropped, and a replaced launch creates no adapter.
- **Logins and exits.** An adapter that finds no login returns `LoginRequiredError`: the
  conversation reports `login_required` and tries again every 5 seconds, or on
  `POST /login/retry`. An agent that exits on its own, or fails a start the conversation made by
  itself, starts again on its session after 2, 10 and 30 seconds. After the last the lifecycle is
  `failed` until a restart or a switch. An agent that ran 5 minutes starts the count over.
- **Turns.** A message starts a turn only while the agent is idle and not compacting; otherwise the
  server queues it. A message whose write the agent didn't confirm (`ErrUnconfirmed`: a timeout,
  a cancel, the agent's exit) may still reach it, so its turn stays active until the agent's events
  end it.
- **Requests.** Approvals, questions and plans become requests with a status (`pending`,
  `resolved`, `withdrawn`, `expired`). An answer reaches the adapter at most once; requests still
  open when a turn ends expire. Secret answers are redacted everywhere except the input sent to the
  agent.
- **Holds.** A turn the account's usage limit stopped ends with the `limited` stop reason; one that
  failed on an upstream error that may pass (5xx, 429, a failed connection) ends `transient`. The
  conversation keeps one hold, a limit stop or a retry wait, which holds the queue. A continuation
  at the reset (`--auto-continue`) or a retry after the next of `--retry-delays` goes out on the
  queue's tick before the queued messages. A turn ends the hold.
- **Observer.** Changes besides messages and status go to an `Observer`, which the server
  implements to update the emitter. The conversation's state (`agentstate.ConversationState`) is
  reported whole when a part changes. The observer is called with the conversation's lock held, so
  it must not call back into the conversation.
- **Drift.** Each log format is decoded in one place ([`lib/agentlog`](../lib/agentlog/)), for the
  adapters, the history and the costs alike. The adapters decode the protocol leniently: a field
  whose type changed is left out, not the record, since a lost turn end would leave a turn running
  for good. Unknown records, changed fields and odd behavior, and the session logs' unknown records,
  go to the server's one collector ([`lib/drift`](../lib/drift/)) with the agent, the CLI's version
  and a short key. It keeps 64 keys with their counts and times for the summary's `drift` and
  `GET /drift`, which the hub adds up across the fleet, and logs each key at Warn the first time,
  then at most hourly.
- **Processes.** [`procutil`](../lib/native/procutil/) starts the agent in its own process group,
  with the environment of [`lib/procenv`](../lib/procenv/). One loop goroutine per agent reads its
  output and calls the Sink. Before stopping the agent, the adapters interrupt a running turn and
  wait up to 3 seconds, so the session log doesn't end in a tool call without a result. Stopping
  closes stdin, sends the group SIGTERM after 3 seconds and SIGKILL 2 seconds later; the group is
  signaled until it is gone, however the agent exited.
- **Sessions and costs.** Earlier sessions, subagents and costs are read from the agents' session
  logs by [`lib/sessions`](../lib/sessions/), incrementally. `lib/pricing` prices each call, unless
  the call went to a model provider with a price for its model. Calls copied by a fork count once,
  in the earliest session.

The adapters:

| Adapter | Process | Protocol |
| --- | --- | --- |
| `claude` | `claude -p --input-format stream-json --output-format stream-json ...` | Stream-json messages on stdin and stdout, plus Claude Code's control protocol: `initialize`, `can_use_tool` (approvals, questions, plans), `set_permission_mode`, `set_model`, `apply_flag_settings`, `get_settings`, `get_context_usage`, `interrupt` |
| `codex` | `codex app-server` | JSON-RPC: `thread/start`, `thread/resume` or `thread/fork`, `thread/inject_items`, `turn/start`, `turn/steer`, `turn/interrupt`, `thread/compact/start`, `model/list`; approvals, questions and MCP elicitations arrive as server requests |
| `pi` | `pi --mode rpc --session-id <id>` (`--fork <id>` for a copy) | JSON lines: `prompt` (also for steering), `abort`, `get_state`, `get_available_models`, `set_model`, `set_thinking_level`, `compact`; extension dialogs arrive as UI requests |
| `agy` | `agy acp` | Agent Client Protocol over JSON-RPC: `initialize`, `session/new`, `session/resume` or `session/load`, `session/prompt` (its response ends the turn), `session/cancel`, `session/set_mode`, `session/set_model`, `session/set_config_option`; approvals arrive as `session/request_permission` |
| `demo` | none | A simulated agent that streams thinking, a tool call and a reply, and opens every kind of request |

<a id="model-providers"></a>

### A local proxy keeps provider keys out of agent environments

Claude Code and Codex can run on another model provider than their own
([Model providers](providers.md)): an endpoint such as a LiteLLM gateway, defined in the config
file's `providers` section or on the hub.

```mermaid
flowchart LR
  file["config.yaml<br/>providers"] --> source["provider.Source"]
  hub["hub: POST /api/providers/sync"] -- "HubSync, every minute" --> source
  source -- "Lookup, Models" --> conv["native.Conversation"]
  conv -- "SwitchProvider" --> adapter["ProviderRunner<br/>claude, codex"]
  adapter -. "RelaunchError" .-> http["PUT /settings"]
  http -- "BeginProviderSwitch" --> conv
  adapter -- "Endpoint" --> proxy["providerproxy.Proxy<br/>127.0.0.1"]
  agent["Claude Code, Codex"] -- "the proxy's token" --> proxy
  proxy -- "Lookup, the key" --> provider["the provider"]
  source --> proxy
```

- **Sources.** [`lib/provider`](../lib/provider/)'s `Source` lists the config file's providers,
  then the hub's whose ID the file doesn't have. The server syncs the hub's once before the agent
  starts, then every minute, from the hub it joined (the webhook it started with, or the one
  `agentapi hub join` wrote since; never one `PUT /webhook` set). The request names the machine and
  is signed with the machine's own key (or the hub's shared secret, for a machine that hasn't moved
  to a key); the answer is sealed with a key derived from it and bound to the request's nonce, so it
  can't be replayed or opened with another machine's key. When the joined hub's URL changes, its
  providers are dropped and an agent on one of them goes back to its own; a new key at the same
  URL keeps them.
- **The proxy.** The agent calls a provider through [`lib/providerproxy`](../lib/providerproxy/),
  never with its key. It listens on `127.0.0.1` with a random token per process; a call without
  the token gets 401 and reaches no provider. It forwards `/<id>/anthropic/…` and `/<id>/openai/…`
  to the provider's base URL with the key added, streams both ways and follows no redirect.
  Without a proxy that listens, the launch or switch fails rather than hand over the key. It also
  keeps each provider's health over the last hour, which `GET /settings` and the summary report.
- **A switch.** Claude Code switches while it runs (`apply_flag_settings` with the proxy's URL and
  token, then `set_model`). A definite failure rolls back; an unconfirmed one is an unknown state:
  the adapter takes no more turns, and a replacement starts on the previous known provider and
  model. Claude Code going back to its own provider, and every Codex switch, need a new process.
  The server then prepares a replacement in the conversation's settings lock and starts it after
  releasing the lock. Meanwhile a settings change gets 409 and messages wait in the queue. Codex
  binds a thread to its provider, so it starts a new thread that gets the conversation's messages
  as text.
- **Usage by provider.** Each model call counts toward the provider it went to. Codex's log names
  it. Claude Code's doesn't, so Tendyard records which provider each session ran on from when in
  the provider ledger ([`lib/providerlog`](../lib/providerlog/), see
  [Stored state restores conversations and hub records after restarts](#persistence)).
- **Prices.** A provider may carry prices for its models, from the config file or from the hub,
  which matches its models to OpenRouter's public price list. A call to such a model is priced at
  that price instead of `lib/pricing`'s.

<a id="accounts"></a>

### Accounts are directories the agent is pointed at

Claude Code and Codex keep their login and state in one directory, which a variable moves
(`CLAUDE_CONFIG_DIR`, `CODEX_HOME`). An account ([Accounts](agents.md#accounts)) is such a
directory, `~/.agentapi/accounts/<agent>/<name>` ([`lib/accounts`](../lib/accounts/)). The
agent's own directory is `default`. Switching accounts is starting the agent with another value.

- **Sharing.** Each account links the session logs, history and the user's settings to the default
  directory, so resume and `lib/sessions` work under any account. Credentials are never shared.
  An agent that saves a shared file by rename replaces the link with a file of the account's own.
- **The setting.** The chosen account is part of the chosen settings in the stored state. Before
  each launch the conversation resolves it and passes its environment to the adapter. An account
  that can't be used any more falls back to `default`.
- **A switch.** `PUT /settings` with another account replaces the agent on the same session, as a
  provider relaunch does. While the agent waits for a login, the account is the only setting that
  can change. Changing account and provider at once is refused.
- **Usage limits.** A limit stop records its account until the limit resets, or until the agent
  answers on it again. The limit holds every account with the same login (`accounts.Account.Identity`,
  read from the agent's files). Unless `--account-auto-switch=false`, the conversation moves to the next signed-in, unlimited account and
  makes the stop's continuation due now.
- **Adding one.** `POST /accounts` makes only a new account directory and links it; the next
  settings read lists it.

<a id="events-and-the-conversation-state"></a>

## The emitter keeps conversation state and notifies subscribers

The `EventEmitter` ([`lib/convstate`](../lib/convstate/)) stores what clients read: messages,
rich messages, the timeline, requests, tasks, the queue and the status snapshot (status, lifecycle,
server ID, turn, session, capabilities, settings, usage, a limit stop, a retry wait, login).

- Every change to a message, rich message, request, task or the queue gets
  the next `seq`. The conversation has an `epoch`, which changes when its history is rewritten (a
  message taken back, a reset, a restore after a crash). Such a change closes the subscriptions;
  clients reconnect with the old epoch and get a full replay.
- `GET /events` streams `message_update`, `status_change`, `rich_message_update`,
  `agent_error`, `request_update` and a `heartbeat` every 15 seconds. With `?sync=1` it starts with
  `session_sync`, adds `task_update` and `queue_update` (clients that don't opt in never get them),
  replays only what changed since `since=<seq>` when the epoch matches, and sets SSE IDs so an
  `EventSource` resumes from `Last-Event-ID`. A subscriber that falls behind its buffer is dropped
  and reconnects.
- With a state database the emitter holds the rich messages and timeline of the
  latest 100 tasks only; earlier pages are read from the database. A full replay holds the latest
  20 tasks, the newest first for `sync=1` clients, so the task the user looks at arrives whole
  first. Of closed requests it keeps the 50 that closed last.
- A user message starts a task; messages added during it steer it. It ends when the
  agent is idle with no open request, after a 3-second grace for work to resume. Rich messages get
  the running task's `task_id` on arrival.
- The emitter keeps a summary for clients that watch many instances: status,
  `attention` (why the agent needs the user), title, latest task, requests, queue, usage, `spend`,
  `drift` and `unread`. It is recalculated once per change, and `summary_update` goes to
  `/events?only=summary` only when it differs. The server works out `spend` once a minute from the
  session logs, also by provider; its `scope` lets a hub count two instances that read the same
  logs once. `POST /tasks/seen` records when a client last showed the conversation.
- [`lib/webhook`](../lib/webhook/) subscribes to the emitter like an `/events` client
  and turns its events into `task.*`, `request.*`, `message.*`, `tool.*`, `login.*`, `limit.*` and
  `agent.error` events, delivered one at a time with retries and signed with `--webhook-secret`.
  A status change between `running` and `stable` sends `run.status_changed`.
- With a state database, the emitter hands every change to its `Persister`, which
  encodes on its own goroutine, so a long message streaming in doesn't hold up the emitter.

<a id="adding-a-piece-of-conversation-state"></a>

### New state must follow the observer and persistence contracts

A value the agent reports or the conversation keeps (beyond messages and requests) goes through
the observer as part of the state:

1. Add a field to `agentstate.ConversationState` (`lib/agentstate/conversation.go`), or to
   `StoredState` if it survives a Tendyard instance restart, with its JSON name. `Clone` copies what it
   points to.
2. Set it in `lib/native` where it changes and call `stateChangedLocked`; `stateLocked` puts it in
   the state.
3. Show it in status updates: a field in `convstate.StatusChangeBody` (`lib/convstate/events.go`,
   with `omitempty` if it may be absent) and its diff in `EventEmitter.SetState`
   (`events_status.go`).
4. If clients that watch many need it, add it to `instanceapi.SummaryBody` (`summaryLocked` in
   `lib/convstate/summary.go`) and `instanceapi.WebhookInstanceState`, the data of the
   `instance.*` webhook events (`webhookInstanceState` in `lib/httpapi/webhook_api.go`).
5. Run `make gen` and `bun run gen:api` in `chat/`, and document it.

A field of `StoredState` is stored, restored and given back to the conversation without other
changes, inside version 2 of `conversation_state` (below).

<a id="the-message-queue"></a>

## The queue serializes messages around agent readiness

Messages sent while the agent is busy wait in the server's queue, and so does a human reply
(`POST /handoff/reply`). Every 500 ms a loop checks whether the first message can go. A continuation
or retry that is due goes first.

Whether a turn may start is decided in one place for every caller: the agent's supervisor
(`native.Supervisor.Gate`). It sees every replacement of the agent, whoever made it, and the holds
the update modules register. Nothing starts while Tendyard stops, restarts or replaces the agent:
`POST /message` queues the message and the human-reply protocol offers nothing. While an update
waits for the agent to be idle, continuations, retries and the queue wait too; a message the user
sends still goes to the agent. The head of the queue also waits for an idle agent and no hold.

A rejected message gets up to 5 attempts. A message whose write wasn't confirmed is dropped at
once, since it may have reached the agent. Stdin writes end with the call's context, so an agent
that stops reading can't hold the server's lock. The queue is stored with the conversation on
every change, so a message that went out or was deleted isn't sent again after a crash.

<a id="persistence"></a>

## Stored state restores conversations and hub records after restarts

[`lib/statedb`](../lib/statedb/) stores a conversation in SQLite (pure-Go `modernc.org/sqlite`,
so builds need no cgo).

- The tables are `messages`, `rich_messages`, `session_events`, `requests`, `queue`, `tasks`,
  `task_outbox` (the task cards the hub hasn't taken) and `meta`. `meta` holds the agent type and working directory, the epoch and seq, the session, the
  stored conversation state, the webhook settings changed through the API, `seen_at`, and which
  schema may write the file.
- Writes are queued and flushed every 200 ms in one transaction, so streaming never
  waits for the disk. A failed batch is merged with later writes and tried again, backing off from
  50 ms to 30 s; the chat gets a warning after four failures in a row and another when writes
  recover. Past 64 MiB kept, changes are dropped and the file isn't marked clean.
- A clean shutdown marks the file clean. After a crash the conversation gets a new
  epoch and clients load it again in full. The file is opened with an exclusive lock and WAL, mode
  0600.
- On startup the server restores the conversation, the queue and the session
  reference, so the agent resumes its own session. Requests that were open come back expired.
  Unreadable rows are logged and skipped.
- Numbered migrations update the schema, recorded in `PRAGMA user_version`. A migration that only adds
  keeps the oldest schema that may write the file; one that changes what an older Tendyard writes
  raises it, and the older one then refuses the file and names the version it needs.
- `conversation_state` holds the chosen settings, a limit stop and a retry wait
  as one JSON object, `{"version": 2, "settings": {...}, "limit_stop": {...}, "retry_wait": {...}}`.
  A field that would mislead an older Tendyard raises the version. Version 2 keeps provider and
  model together. A Tendyard that finds a higher version starts without stored state and keeps the
  unknown envelope rather than overwrite it.
- Uploads go to `<state-db>.uploads` (without a state database, to a temporary
  directory removed on stop), stored as `<checksum>/<name>`. Every hour, and after the conversation
  is cleared, the server removes the uploads that nothing in the conversation refers to and that
  are more than 7 days old.

The hub keeps its state in one SQLite database next to `--state`, named after it (`hub.db` for the
default `instances.json`), through [`lib/hubdb`](../lib/hubdb/). Each part of the hub (instances,
work spans, usage history, dispatch counts, usage limits, protocol drift, webhook delivery IDs, settings, push, providers, the dispatch) keeps its
state in memory and marks what changed. One background flusher writes every marked part in one
transaction within a second, so changes made together commit together. A change that must be kept
before it is answered (the providers, a new push key, the GitHub App) writes at once. Documents
carry a version; one of another version, or one that doesn't parse, stops the hub, except caches.
One hub opens the database at a time. A hub without a database refuses to start next to the JSON
files of a hub before 5.17 ([Storage, backup and downgrade](hub.md#storage-backup-and-downgrade)).
The hub snapshots the database with `VACUUM INTO` when it starts and daily into `backups` next to
it, keeps the newest of each of the last 7 days and 4 weeks, and sends the browsers a `backup` event
after each snapshot; `agentapi hub restore` copies one back with SQLite's backup API while it holds
the database's lock. An instance's `--state-db` has no backups: it holds one conversation, which the
agent's own session logs also keep.

- Push's VAPID key is made on the first start, so subscriptions outlive a restart. A device
  ends with the session that renewed it, or when the hub's token changes. A device removed in the
  settings is refused until its page turns push on again. At most 50 devices are kept.
- The usage history ([`lib/hub/usage`](../lib/hub/usage/)) is the one record of what the agents
  spent and worked: each spend scope's spend by model provider and model and each instance's work,
  hours for a year and a day, then UTC days for two years (`usage_*` tables, schema 2). The
  Activity card, the year in review ([`lib/hub/activity`](../lib/hub/activity/)) and Trends read
  it. Each scope is backfilled once from an instance's `GET /spend/history`, for the days before
  the hub's own hours, and each gap longer than the hours a report lists is filled from the same
  route with `from` and `before` (`usage_scopes.heard` and `gaps`). Rows carry a `source`
  (`instance`, `backfill`, `gap`, `launcher`, or `activity-import`: the activity ledger of hubs
  before 6.2, moved in by schema 5, counted only for what the history's own rows of an hour or UTC day lack)
  and the scopes their machine: a machine's launcher reports
  every scope of its machine (`POST /api/usage/report`), the same scope hash an instance in the
  directory has (`sessions.Store.SpendScope`), so a scope's hour is one row whoever reports it.
  `usage_machines` (schema 4) keeps when each machine's launcher last reported, and
  `usage_machine_scopes` (schema 6) its latest day and week figures of each scope while they count
  (15 minutes), so a restart keeps them.
- The dispatch's counts for the year in review (`dispatch_counts`, `dispatch_jobs`) keep a year
  and a day of the rounds that started, opened a pull request and ended done, each counted once.
- The usage limits keep each subscription account's windows as the summaries last reported them,
  the instances that use it, and 30 days of samples, at most one per window every 10 minutes.
- The protocol drift ([`lib/hub/fleetdrift`](../lib/hub/fleetdrift/)) keeps what each instance's
  summary reported of its drift, by instance and run (`drift_entries`, schema 6), for 30 days after
  each key was last seen, at most 500 rows.
- The insights ([`lib/hub/insights`](../lib/hub/insights/)) keep counts by UTC day, event and its
  properties (`insights_days`, schema 7), with the durations' sum and buckets, for 90 days, and
  whether they are on (the meta row `insights_enabled`). An instance keeps its own counts in
  memory only, at most 2,000 keys, until its next `insights.batch` (every 5 minutes) and as it
  stops (for at most a second); a crash loses what it hadn't sent, and an instance without a hub
  keeps none.
- The organization's report ([`lib/hub/orgreport`](../lib/hub/orgreport/)) keeps where it goes, the
  link's key and the last day sent (the document `org_report`). A day's numbers are put together
  from the usage history, the task cards and the insights when it is sent, and not kept.
- The task cards ([`lib/hub/tasks`](../lib/hub/tasks/)) keep each task with its prompt, reply,
  cost and review (`task_cards`), and what happened to it (`task_events`, both schema 8), until the
  user deletes it. A card's ID comes from the instance, the task's start and its message, so a task
  sent twice is one card; an ended card never runs again and a deleted one stays deleted. Whether
  they are kept is the meta row `tasks_enabled`. The database runs with SQLite's `secure_delete`,
  and a deletion truncates the WAL, so no deleted text is left in the files. The search is a scan
  of the cards with `LIKE`. The instance's side (`taskCards` in `lib/httpapi`) reads the emitter
  like the webhook's observer and keeps each card in its state database (`task_outbox`) until the
  hub took it ended.
- A task handed out from the hub's page has its card before it is sent: the page posts it to
  `/api/tasks`, which keeps a row with the status `queued` (`handoff.go`, schema 9), then sends the
  message itself, and takes the card back when that fails. The hub sends the instance no reference:
  the first task of that instance with the same text takes the queued row's place, its time and its
  link to the card it does again (`redo_of`; `thread` is the first card of the rounds). So it works with
  instances of any release that sends cards. The price is that a text changed in the agent's queue isn't
  recognized: the queued card says **Not started** once the agent is idle with an empty queue.
- An agent asks for the cards through `agentapi mcp` ([`lib/hubmcp`](../lib/hubmcp/)), a stdio MCP
  server that posts an `instanceapi.AgentQuery` to `POST /api/agents/query`, signed with the machine's
  own key. The hub answers it (`queryAgents` in `lib/hub`) while the meta row `tasks_agents` says so.
- The git repositories ([`lib/hub/repos`](../lib/hub/repos/)) are each instance's last `git.repos`, one
  versioned document. The instance finds them by reading git's own files ([`lib/gitrepos`](../lib/gitrepos/)),
  runs no git and keeps nothing. The page's hand-out box matches them in the browser
  (`chat/src/lib/hub-assign.ts`), and asks the hub for the tasks like the one typed (`Similar` in
  `lib/hub/tasks`).

The launcher keeps its jobs in `~/.agentapi/jobs.json`, written whole through `lib/atomicfile`; a
damaged file or one of another version stops it.

The provider ledger ([`lib/providerlog`](../lib/providerlog/)) is `provider-ledger.jsonl` beside
the config file, mode 0600, shared by the user's instances on the machine. Each line is
`{"at": "<RFC 3339>", "agent": "claude", "session": "<the agent's session ID>", "provider": "<ID or default>"}`,
appended in one write under a lock file. Entries older than 90 days are dropped at most once a day.
A reader reads only what was appended since, and starts over after a rewrite. A call whose
session's entry was dropped counts as the agent's own.

SIGUSR1 flushes the state database.

<a id="restarts-and-updates"></a>

## Restarts validate the replacement before handing work over

- One owner replaces the agent: the lifecycle's transition function, with the conversation's
  supervisor keeping the record of each replacement; the conversation's lock guards both (see
  [native-lifecycle.md](specs/native-lifecycle.md)). The server's replacements (a restart, another
  session, a provider or account switch, an update of the agent's CLI) refuse each other with 409
  and take the place of one the conversation makes by itself (after an exit, a recovery, a login
  check). Each counts once and goes to the observer as `replacing`, then `done` or `failed`.
- A replacement the server makes has two steps. It begins under `Server.mu`, which retires the old
  agent: its events are ignored from then on. While a turn runs or the context is compacted, a
  switch refuses with 409 and changes nothing. The old agent is closed and the new one started
  without `Server.mu`. Meanwhile the supervisor holds the queue; `/status`, `/handoff` and `/queue`
  still answer.
- `DELETE /messages` clears the conversation, requests and queue, and restarts the agent on a
  new session. Before the new agent starts, Tendyard runs the CLI's update command (`claude update`,
  `codex update`, `pi update --self`, `agy update`) for up to 3 minutes, under a lock in the user's
  cache directory, so instances that share a CLI update it one at a time.
- Tendyard restarts in place on SIGUSR2 (see
  [Startup wires the agent and server; shutdown closes their resources](#startup-and-shutdown)).
  `agentapi restart` signals the registered instances of this machine one at a time and waits until
  each registers again with a new server ID. One whose new binary failed the checks still runs as
  before; its log says why. The hub doesn't restart in place; its service manager restarts it.
- `POST /update` (with `--allow-update`) installs the latest release in the program's place
  ([`lib/selfupdate`](../lib/selfupdate/)), waits until the agent has no turn, compaction, open
  request or replacement, then restarts in place. `"now"` skips the wait; `DELETE /update` cancels
  until the restart begins. A failure leaves the state `failed` and the server serving. Every step
  changes the summary's `update`, so a hub sees it.
- `POST /agent/update` (with `--allow-update`) runs the CLI's update command, waits for the
  agent to be idle the same way, and starts the agent again on its session. It ends `done` without
  a restart when the version didn't change, or when an agent was launched after the install.
- `/status` reports `starting`, `ready`, `running`, `restarting`, `exited` or
  `failed`. The first three follow the conversation's status; the server sets the others from the
  supervisor's replacements.

<a id="the-shell-terminal"></a>

## The server owns a shared shell alongside the agent

[`lib/shellterm`](../lib/shellterm/) runs one login shell in a pseudo-terminal in the agent's
working directory, with the agent's environment minus Tendyard's own variables. It starts when the
first client subscribes and keeps running after all clients leave. Its output goes to a 256 KiB
scrollback and to each watcher's buffer; a watcher that falls behind is dropped and reconnects for
the scrollback. `GET /terminal` streams base64 `output` and `exit` events, `POST /terminal/input`
types (503 after 10 seconds if the shell doesn't read), and `/terminal/resize` sets the size.
`GET /terminal/ws` carries all three on one WebSocket, for clients behind a proxy that makes each
request slow; the chat falls back to the stream when the socket fails. Closing hangs up the
terminal and kills the shell's process group after 2 seconds.

<a id="files"></a>

## File endpoints read the workspace through bounded operations

The file viewer ([`lib/workspacefs`](../lib/workspacefs/)) reads paths inside the agent's working
directory, with symlinks followed and checked, or by absolute path inside the temporary directory
(`os.TempDir` and, on Unix, `/tmp`), opened through `os.Root` so a symlink can't lead out. Only
regular files are read, up to 1 MiB. `GET /files/find` looks for a file the agent named by the end
of its path, breadth-first, for at most 50,000 entries or 2 seconds.

Diffs and the Changes tab ([`lib/gitdraft`](../lib/gitdraft/)) never run what a repository
configures. Git only reads objects, refs and the index, with fsmonitor off and every transport
refused. Tendyard compares the working tree with the index itself, and diffs copies of both sides
with `git diff --no-index` in a temporary directory, without the user's or the system's git
configuration. A draft's patch is cut to 200,000 bytes shared fairly across the files. One draft
runs at a time, for at most 90 seconds, with the agent's CLI headless; see
[Security](security.md#drafts-run-the-agents-cli).

`GET /files/preview` ([`lib/htmlpreview`](../lib/htmlpreview/)) returns an HTML file with the
files it references by relative path inlined as data URLs (by matching extension, not hidden, up
to 4 MiB each and 16 MiB in all). The chat shows it in an iframe sandboxed without
`allow-same-origin`, which loads `preview-frame.html` with a Content-Security-Policy of its own. The
page has no origin, so its scripts can't read the chat or call the API with its cookie.
`GET /files/image` and `GET /files/pdf` (up to 50 MiB) send `nosniff` and a sandboxing policy.

Uploads are stored as `<checksum>/<name>`, the checksum being the first 8 bytes of the content's
SHA-256, so a path never changes; unused ones are removed after 7 days
([Stored state restores conversations and hub records after restarts](#persistence)).

<a id="security-model"></a>

## Access controls protect the same capabilities the agent has

The user guide is [security.md](security.md).

- There are no separate user accounts or roles. A client that passes the host and origin checks,
  and token authentication when enabled, has the agent's capabilities: agents start in the bypass
  permission mode, and the shell terminal runs commands.
- `--api-token` is compared in constant time. Browsers sign in with `POST /auth/session`, which
  sets an HttpOnly, SameSite=Strict cookie holding an HMAC of the token, so changing the token
  signs every browser out.
- `--bind` limits who can connect, `--allowed-hosts` which `Host` headers are accepted (`localhost`
  and any IP address by default, against DNS rebinding), and `--allowed-origins` which origins may
  call the API from a browser. A request that changes something from a page of another origin is
  refused unless that origin is listed; a WebSocket upgrade is checked the same way, on the server
  and on the hub. The checks are in [`lib/httpmw`](../lib/httpmw/).
- The server, the hub and the launcher give a client 10 seconds to send a request's headers and
  close a keep-alive connection after 2 idle minutes. The hub's routes signed with a machine's key
  instead of a session also get 10 seconds for the body.
- Uploads go to a private directory, and only images are served back. Files outside the working
  directory and the temporary directory can't be opened.
- The webhook sends its configured events, the conversation included, to its URL, which
  `PUT /webhook` can change; its HMAC secret is write-only.
- Updates through the API are off unless `--allow-update` turns them on. They install only the
  latest official release for the platform, checked against the release's `checksums.txt`, and a
  request can't name a version or a URL. Tendyard never runs `sudo`.
- Each machine signs with its own key ([`lib/hub/machinekeys`](../lib/hub/machinekeys/),
  [the spec](specs/machine-credentials.md)), which `agentapi hub join --code` gets for a join code
  and `rotate` replaces ([`lib/hubjoin`](../lib/hubjoin/)). The hub's page moves a machine off the
  shared secret through one of its instances: the instance offers a public key (`POST
  /hub/key/offer`), and the hub's code works for that key alone. The hub checks an event, a provider sync and a token request with the key
  of the machine it claims only, refuses a revoked machine, and takes the shared `--secret` from a
  machine without a key until `--refuse-shared-secret`. The hub keeps the keys (HMAC needs them)
  in its database, and join codes hashed. It remembers the events, token requests, usage reports
  and rotations it took until their signatures expire, also in its database, and refuses a copy.
  A job's GitHub token is sealed with the key like a provider sync's answer, to a launcher that
  sends a nonce (6.11 and later).
- The hub holds the instances' API tokens and sends them only to instance
  URLs from signed events (HMAC of the timestamp and body, at most 10 minutes old, each delivery
  once) or added by someone signed in. Its proxy forwards only to an instance it is connected to.
  An event moves only an instance whose URL is dead to the hub, and only one of the machine that
  signed it. A machine's key can still point a new instance ID of that machine at an address of its
  own and get `--instance-token`. A job's Tendyard gets its launcher's token instead, sent only to
  an instance at the address of that job's machine.
- The dispatch counts a job's `task.*` events only from its current
  run, read by the hub at an address of the run's machine. The hub calls instances, launchers and
  push services only at http or https URLs without credentials, never at link-local or unspecified
  addresses, and at loopback only with `--allow-loopback-instances` or
  `--allow-loopback-launchers`. The checks run on the URL and again at every connection, after the
  name is resolved, and the clients follow no redirect ([`lib/netguard`](../lib/netguard/)). Push
  endpoints must be of the browsers' push services or `--push-service-hosts`.
- Browsers sign in with the hub token for an HttpOnly, SameSite=Lax cookie,
  signed with the token and the sessions' epoch, good for 30 days.
  `POST /api/session/revoke-all` moves the epoch on, which ends every session without a new token.
  Ten wrong tokens in 10 minutes from one address get 429. The proxy drops the browser's cookies and
  `Authorization`, `Origin`, `Referer` and `Sec-Fetch-*` headers and the instances' `Set-Cookie`,
  marks every answer `Content-Security-Policy: sandbox`, and refuses changes to an instance's
  webhook. A signed-in browser makes join codes, and gets the hub's shared secret
  (`GET /api/join`) only from a hub with a token that still accepts it.
- Model providers' keys are in the config file, which Tendyard warns about when others can read
  it, and in the hub's database (0600). The hub's API never answers a key; the sync answers them
  only to a request signed with a machine's key (or the shared secret), sealed with AES-256-GCM
  under a key derived from it. Every joined machine gets every key. An agent never gets one: it calls the providers
  through the provider proxy with a token of the process. A process of the same user can read that
  token and use the proxy while Tendyard runs, but not see a key.
- Login tokens the hub gives out ([`lib/hub/logins`](../lib/hub/logins/), [`lib/hublogin`](../lib/hublogin/))
  travel the same way ([`lib/hubsync`](../lib/hubsync/)), with two differences: only a request signed with
  the own key of a machine picked for the token gets it, and the agent does get it, in its environment. It
  is used only when the CLI says it has no login of its own.
- Agents don't inherit the variables (one of them a secret) that a parent agent session sets for
  the commands it runs, nor Tendyard's secrets: its API token, the webhook and hub secrets and
  tokens ([`lib/procenv`](../lib/procenv/)).

<a id="child-process-environment"></a>

### Child processes inherit login settings without parent-session secrets

When Tendyard starts inside another agent session, it removes inherited session
markers and secrets before launching the agent, and before the
CLI's update (`claude update`, `codex update`, `pi update --self`, `agy update`), its `--version` and the
headless commit and pull request drafts (`claude -p`, `codex exec`), so a
child agent doesn't inherit the parent session's identity or sandbox markers.
The filter is in [lib/procenv/procenv.go](../lib/procenv/procenv.go).

**Claude Code session variables**

| Variable |
| --- |
| `CLAUDECODE` |
| `CLAUDE_CODE_ENTRYPOINT` |
| `CLAUDE_CODE_SESSION_ID` |
| `CLAUDE_CODE_CHILD_SESSION` |
| `CLAUDE_CODE_SESSION_ATTENDED` |
| `CLAUDE_CODE_EXECPATH` |
| `CLAUDE_CODE_MESSAGING_SOCKET` |
| `CLAUDE_CODE_MESSAGING_TOKEN` |
| `CLAUDE_CODE_SSE_PORT` |
| `CLAUDE_PID` |
| `CLAUDE_EFFORT` |
| `CLAUDE_AGENT_SDK_VERSION` |
| `CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS` |
| `CLAUDE_CODE_SDK_READS_SESSION_STATE` |

**Codex session variables**

| Variable |
| --- |
| `CODEX_THREAD_ID` |
| `CODEX_SANDBOX` |
| `CODEX_SANDBOX_NETWORK_DISABLED` |
| `CODEX_CI` |
| `CODEX_INTERNAL_ORIGINATOR_OVERRIDE` |
| `CODEX_TUI_RECORD_SESSION` |
| `CODEX_TUI_SESSION_LOG_PATH` |

**Other removed variables**

| Variable |
| --- |
| `PI_CODING_AGENT` |
| `AI_AGENT` |
| Tendyard's secrets: `AGENTAPI_*_TOKEN` and `AGENTAPI_*_SECRET` (`AGENTAPI_API_TOKEN`, `AGENTAPI_WEBHOOK_SECRET`, `AGENTAPI_HUB_SECRET`, `AGENTAPI_HUB_TOKEN`, `AGENTAPI_HUB_INSTANCE_TOKEN`, `AGENTAPI_GENERATED_API_TOKEN`), and `AGENTAPI_HUB_JOIN_CODE` |

Configuration such as `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `PI_CODING_AGENT_DIR`,
and `ANTHROPIC_*` is preserved. After filtering, the Claude Code adapter
sets `CLAUDE_CODE_ENTRYPOINT=sdk-cli` and `CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1`
again, with the values its protocol relies on. The shared shell also removes
Tendyard's own `AGENTAPI_*` variables.

<a id="the-chat-ui"></a>

## The embedded chat reads the same HTTP API as other clients

`chat/` is a Next.js and React app, built with bun as a static export. `make embed` copies the
build into `lib/httpmw/chat/`, which the binary embeds. The build uses a placeholder base path that
the server rewrites to `--chat-base-path` (default `/chat`). Every answer carries a
Content-Security-Policy whose inline-script hashes are worked out at startup, after the base path
and version are filled in; see
[Security](security.md#a-content-security-policy-limits-what-the-chat-and-hub-pages-run). The
chat's code layout is in [chat/README.md](../chat/README.md#the-code-separates-rendering-state-and-generated-api-types).

- The chat reads `/events?sync=1` and keeps the last `seq` for incremental replay.
  A stream that ends is opened again; one that fails, after a backoff; one that goes quiet, by a
  watchdog. Each event is checked and applied on its own; a malformed one is skipped with a
  warning. IndexedDB keeps the latest 20 tasks of each server for the next visit.
- The conversation is one reducer, tested without React. Components read state in
  slices, so a component renders again only when its slice changes. Earlier tasks are read a page
  at a time as the reader scrolls up.
- The API's types are generated from `openapi.json`, and a request names its route
  and method from them, so a route the server drops fails to typecheck. The hub's wire types are
  generated the same way from `lib/hub/hub-schema.json`.
- `/chat/hub/` is the hub's page, served by `agentapi hub serve` from the same
  build. It opens each agent's chat in a frame (`/chat/embed?hub=1`) and keeps the frames of the
  last agents opened (4, 2 on a phone), hidden. A hidden chat neither marks its tasks seen nor
  alerts, and suspends its streams after 3 seconds (30 seconds in a background tab), so the frames
  don't use up the browser's connections to the hub. The hub's list, badges and alerts come from
  its own `/api/events`, not from the frames. So do the Usage page's cards: the stream's `limits`,
  `usage` and `activity` events, coalesced by the hub (`lib/hub/live.go`), have them read their
  figures again, and `drift` carries the protocol drift the hub kept; with a hub that sends none,
  the cards read on a timer.

<a id="frame-protocol"></a>

### The hub page and its frames talk a versioned protocol

The hub's page and the chat in each of its frames exchange window messages
(`chat/src/lib/hub-frame-messages.ts`). Both are served by the hub, so they share its origin; each side checks
a message's origin, that it came from the other's window, and `source: "agentapi.hub"`, and reads it
field by field (`parseToFrame` in the chat, `parseFromFrame` in the hub). A message it doesn't know,
and a field it doesn't know, is left out, so a chat and a hub page of different builds get along:
without `favorites` the composer shows no ☆.

| Message | From | Fields | Since |
| --- | --- | --- | --- |
| `ready` | chat | `v`, `app` (protocol 1) | 0 |
| `instance` | hub | `instance` (the bar's: ID, name, state, label, tab, and optional agent, host, versions, update, the machine's agents); `v`, `app` (protocol 1) | 0 |
| `favorites` | hub | `favorites`, all of them, for the composer's ☆ (`components/message-input/favorites-menu.tsx`) | 0 (chat 3.5) |
| `shown` | hub | `shown`: whether the hub shows the frame | 0 (chat 4.5) |
| `task` | hub | `task`: the task to show, from its [card](hub.md#tasks) (`id` its message, `startedAt`, and `ask`, which grows with each ask, so one sent again counts once) | 0 (chat 6.6) |
| `back`, `home`, `cancel-update`, `manage-favorites` | chat | none | 0 |
| `open` | chat | `id`: another agent of the machine | 0 |

The chat says `ready` on every load, a reload too; the hub answers with `instance`, `favorites` and
`shown`, and sends each again when it changes. The handshake carries the protocol's version,
`FRAME_PROTOCOL`: `v`, an integer, and `app`, the Tendyard build the sender's page came with. The
program that serves a page fills its version into the page's `tendyard-version` meta tag; only
pages, which a browser checks on every load, hold it, not the build's assets. A message without `v`
is from an end before protocol 1 and counts as protocol 0, of an unknown build. A change an older
end would misread takes the next version, and the end that knows both reads the other's `v` first;
a field an older end can do without doesn't.

A kept frame learns nothing when the hub restarts on another release under an open page; the page
does, from its stream's `hub_version`. A frame whose build isn't the hub's loads again the next time
it shows: not while out of sight, so the kept frames don't all load at once, and not while in sight,
where someone may be typing. The page itself offers a reload in a toast.

<a id="testing"></a>

## Package, UI and end-to-end tests cover different boundaries

- Go tests sit next to the code and run with `CGO_ENABLED=0`; code that depends on time uses
  `coder/quartz` clocks. `TestLifecycleModel` checks the native lifecycle's invariants with random
  event sequences.
- The adapters have harnesses that fake the agent process, replay tests built from sanitized
  captures of the real CLIs, and parity tests that compare their rich messages with what the
  session-log parsers produce. `nativetest` provides a fake adapter for the conversation and HTTP
  tests.
- Recorded protocol tests catch a CLI release that changes its protocol. `make record-fixtures`
  drives each adapter against the real, signed-in CLI through a few cheap scenarios and records
  every stdin and stdout line. The scrubber removes paths, names, credentials, account fields and
  IDs before the fixture is written to `lib/native/<agent>/testdata/recorded/`.
  [`protoreplay`](../internal/protorecord/protoreplay/) plays the CLI's side back without the CLI:
  the adapter's writes must match, and a drift warning fails the test. After a CLI update, record
  again and run the tests. `TestFixturesAreScrubbed` fails on a fixture with anything that looks
  like a secret or a home directory, or with a signed-in account's email, organization, workspace,
  plan or IDs that aren't `REDACTED`.
- `e2e/` runs the server binary against `e2e/fakeclaude`, a scripted Claude Code, through a restart
  in place.
- CI runs `golangci-lint` (with the exhaustive check over enums), `paralleltestctx`, `make gen`
  (the generated schemas and the chat's types must match the code), and the chat's eslint,
  `bun test` and `tsc`. The tests of `lib/` and `cmd/` also run with the race detector. The test jobs
  run on the repository's self-hosted Linux runner; nothing tests macOS or Windows. Pull requests
  from forks don't run, since their code would run on the runner's machine.
- A push to `main` releases from its Conventional Commit messages. The Release workflow
  first asks `release-version.sh` whether the commit releases anything, then runs the tests
  (`go-test.yml`, as a reusable workflow) and releases only once they pass. It runs on a runner of
  its own (MAINTAINERS.md), checks that each binary is built for its platform, and moves
  `CHANGELOG.md`'s `## Unreleased` entries under the new version. A push that a later push's release
  already holds, or that is no longer on `main`, releases nothing.

<a id="design-principles"></a>

## Shared contracts keep agents and clients independent

- Tendyard drives Claude Code, Codex, Pi and Antigravity CLI through their structured
  protocols, not their terminal UIs.
- Clients decide what to offer from capabilities, never from the agent type.
- Adapters report full snapshots; the conversation and the emitter turn them
  into updates.
- Attempt IDs and unique IDs keep a replaced agent from changing the
  conversation.
- What reaches the browser can be replayed: every change to a message, rich
  message or request has a sequence number, the rest is replayed whole, and a
  client that fell behind loads the state again.
