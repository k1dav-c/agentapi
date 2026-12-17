# Architecture

English | [繁體中文](architecture.zh-TW.md)

Tendyard ships one Go binary, `agentapi`, with separate roles for running an agent, coordinating
machines and launching issue jobs. Its implementation separates process control, state and clients.

- **Execution:** native adapters drive Claude Code, Codex, Pi and Antigravity CLI; each `agentapi server` runs one agent.
- **State:** the conversation emitter owns the state clients read, with queues and persistence around it.
- **Access:** the HTTP API, event streams and embedded chat expose that state through shared controls.
- **Coordination:** the hub monitors instances and dispatches issues; host launchers run jobs on workers.

This guide explains the implementation; see the [README](../README.md) for features and usage.

## Contents

- [Adapters report changes through one conversation emitter](#overview)
- [Packages separate transport, state and HTTP concerns](#repository-layout)
- [Startup wires the agent and server; shutdown closes their resources](#startup-and-shutdown)
- [HTTP handlers call the conversation and read the emitter](#the-http-server)
- [Native adapters translate each agent protocol into shared events](#the-native-transport)
  - [A local proxy keeps provider keys out of agent environments](#model-providers)
- [The emitter keeps conversation state and notifies subscribers](#events-and-the-conversation-state)
- [The queue serializes messages around agent readiness](#the-message-queue)
- [Stored state restores conversations and hub records after restarts](#persistence)
- [Restarts validate the replacement before handing work over](#restarts-and-updates)
- [The server owns a shared shell alongside the agent](#the-shell-terminal)
- [File endpoints read the workspace through bounded operations](#files)
- [Access controls protect the same capabilities the agent has](#security-model)
  - [Child processes inherit login settings without parent-session secrets](#child-process-environment)
- [The embedded chat reads the same HTTP API as other clients](#the-chat-ui)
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
emitter. Handlers call the conversation and read state from the emitter.

<a id="repository-layout"></a>

## Packages separate transport, state and HTTP concerns

| Path | What it holds |
| --- | --- |
| `main.go`, `cmd/` | The Cobra CLI: `server` (flags, agent type, starting the agent, signals, restarting in place), `list` (the registered Tendyard instances and their summaries), `hub` (`serve`: the hub; `join`, `leave` and `status`: a hub's webhook in the config file and in the running Tendyard instances), `restart` (has registered Tendyard instances restart in place), `update` (self-update with checksum verification), `account` (`add`, `list` and `remove` of the [accounts](#accounts)) and `host` (`cmd/host`: the issue dispatch's launcher, `serve`, `status`, `install` and `uninstall` of its systemd user service, and the hidden `git-credential` and `gh-token` its jobs run) |
| `lib/httpapi/` | The HTTP server: routes and handlers, the queue, token auth, CORS, the event streams, the files, terminal and webhook endpoints; it wires the three packages below |
| `lib/httpmw/` | What the server and the hub share of HTTP: the `Host` check and the parsing of `--allowed-hosts`, `--allowed-origins` and `--bind`, cross-origin protection, compression, and the embedded chat UI's file server (`lib/httpmw/chat/`) |
| `lib/convstate/` | The conversation state clients read, without HTTP: the `EventEmitter` (its changes numbered by epoch and seq, subscriptions and replay), the tasks and the summary it derives, the queue as the server reported it, and the `Persister` it hands every change to |
| `lib/webhook/` | Webhook delivery (`Dispatcher`: queue, retries, signatures, heartbeats, `{ip}` in the public URL) and the observer that turns the emitter's events into webhook events (`Observe`, through `Source`) |
| `lib/workspacefs/` | What the file viewer reads of the working directory (`Dir`), and by absolute path of the temporary directory (`TempDirs`): a file's text, its diff through git, an HTML preview, a file to serve (an image, a PDF), the search for a path; a refusal is an `Error` whose kind `lib/httpapi` turns into a status |
| `lib/gitdraft/` | The Explorer's Changes tab: the uncommitted changes of the working directory's repository, read without running anything the repository configures, and the commit message or pull request description the agent's CLI drafts from them, run headless (`Drafter`, `Agent`: `Claude`, `Codex`, `Demo`) |
| `lib/conversation/` | Shared types (imported as `conv`): messages, roles, status and error levels, and the `Emitter` the agent's conversation (`lib/native`) reports changes to |
| `lib/transcript/` | The structured transcript's types: rich messages with their content blocks, and timeline events |
| `lib/agentlog/` | The agents' session-log formats, one package each (`claudelog`, `codexlog`, `pilog`): their records, the parsers into rich messages and timeline events (the adapters use them too), prompts and injected context, model calls and file layout; plus `MessageEvents` (the timeline events of rich messages, which the `pi` and `agy` adapters use), line reading, the incremental file index and format-drift warnings |
| `lib/sessions/` | A server-held `Store` reads earlier sessions and their conversations (`history.go`), subagents (`subagents.go`) and costs (`cost.go`; the sums in `cost_sum.go`, the prices of the calls in `cost_price.go`) for a directory |
| `lib/pricing/` | Model prices per million tokens (built-in `prices.json` and a `--prices` file), and per-call cost calculation |
| `lib/native/` | The native transport: `Conversation`, the `Adapter` and `Sink` contracts, requests, settings, usage, logins, the queue's hold (`hold.go`: a usage limit stop or a failed turn that waits to be tried again), its `Policy` (`policy.go`: continue, retry and restart delays), `ClassifyFailure` (a failed turn's stop reason), the switch of model providers (`provider.go`) and of accounts (`account.go`) |
| `lib/agentstate/` | The values a native agent reports and the API serves: capabilities, login, settings, usage, requests, the limit stop and the retry wait, and `ConversationState`, the conversation's state the observer gets whole, with the `StoredState` that survives a restart. A leaf package (huma and `lib/util` only), so the packages that serve them don't depend on `lib/native` |
| `lib/native/claude`, `codex`, `pi`, `agy` | One adapter per agent protocol |
| `lib/provider/` | The [model providers](#model-providers) an agent can run on instead of its own: `Provider` and its checks, its models' prices (`prices.go`: `ModelPrice`, `PriceTable`, `Source.Prices`), `Source` (the config file's `providers` section, read again when it changes, then the hub's; the models a provider lists, kept 10 minutes) and `HubSync`, which gets the hub's every minute, sealed with the hub's secret (`Seal`, `Open`) |
| `lib/providerproxy/` | The [provider proxy](#model-providers) the agents call the model providers through, so they never get a key: on `127.0.0.1` from the first `Endpoint`, a token per process, `/<id>/anthropic/…` and `/<id>/openai/…` sent on to the provider with its key, and each provider's health over the last hour |
| `lib/accounts/` | The [accounts](#accounts) Claude Code and Codex can run on: one directory each under `~/.agentapi/accounts/<agent>/`, the agent's own directory being `default`; creating one with links to what the accounts share (`Store.Add`, `Link`; `Store.Create`, only a new one, for `POST /accounts`), listing them with whether each is signed in, removing one, the variables that start the agent on one (`Env`) and the next account after a usage limit (`Next`) |
| `lib/providerlog/` | The provider ledger, `provider-ledger.jsonl` beside the config file: which [model provider](#model-providers) each Claude Code or Codex session ran on, from when, which attributes Claude Code's calls to their provider |
| `lib/native/agentio` | What those adapters share to run their agent: the process and its loop (`Host`), writing to its stdin, matching its responses to the requests waiting for them, where the answer to one of its requests stands (`Answer`), lenient decoding with drift warnings, the snapshot throttle, `TurnGate`, the turn bookkeeping (whether a turn runs, its number, whether it was interrupted), and `Session`, the skeleton the `pi` and `agy` adapters run on: the process and its loop, whether the agent started and exited, the turn, the end of its output, the close that interrupts a running turn first, the snapshot and interrupt wake; each adapter plugs in its protocol with `SessionHooks` |
| `lib/native/jsonrpc` | The JSON-RPC 2.0 the `codex` and `agy` adapters speak: its messages, and a `Client` that sends requests, notifications and responses and matches the responses to the requests waiting for them |
| `lib/native/demo` | `native-demo`, a simulated agent for working on the chat |
| `lib/native/nativetest` | A scriptable fake adapter for tests |
| `lib/native/procutil` | Child process groups and graceful shutdown |
| `lib/statedb/` | SQLite persistence for `--state-db` |
| `lib/instanceapi/` | The contract between a Tendyard instance and the clients that watch many: who it is (`WebhookInstance`, in its webhook events, summary and registry entry, with its `AgentType`), its summary, the webhook envelope with its signature (`Sign`, `Verify`, `SignRequest`, `SignRequestAt`), the state a hub shows of each instance (`StateOf`), the oldest Tendyard release the hub supports (`MinSupportedVersion`, the page's `hubLimits.min_instance_version`, which marks an older one unsupported), and the agents Tendyard runs with their names and display names (`Agents`), which `cmd/server`, `lib/host` and `lib/dispatch` share. It imports only `lib/agentstate` and `lib/util` |
| `lib/hub/` | `agentapi hub serve`, over `lib/instanceapi` and `lib/httpmw` rather than the server: the instances, the groups and pins set on its page, when each last changed what its row shows and when the hub saw each working (`store.go`, `work.go`, kept in the hub's database by `store_db.go`; the store is a state machine that emits typed changes after it unlocks, `changes.go`, which the activity, the dispatch's sightings (`sightings.go`), push and the browsers subscribe to), the activity, handed the store's changes by `activity_follow.go` (`lib/hub/activity`), the favorite prompts (`favorites.go`, `GET`/`PUT /api/favorites`, among the hub's settings in the database), `POST /api/providers/sync`, which seals the model providers (`lib/hub/providers`) for the Tendyard instances (`providers_sync.go`), the schema of its wire types (`schema.go`, `hub-schema.json`, for the page's types), the signed webhook receiver (`webhook.go`), each instance's summary stream (`watch.go`), sign-in, the routes and the upkeep ticker (`hub.go`), the database, which refuses the JSON files of a hub before it (`storage.go`), the instances' API (`instances_api.go`), the browser's event stream (`events.go`), the proxy to the instances (`proxy.go`), where machines join it (`join.go`: its addresses for `GET /api/join` and the startup log), and Web Push to the devices that subscribed (`push.go`, the pusher that sends; `push_store.go`, the key and the devices; `push_api.go`, `/api/push` and `/api/push/devices`; each device's settings in `push_prefs.go`; the notifiers in `push_notify.go`: what needs you and the finished tasks from the store's changes, the issues' work from the dispatch's); the user guide is [hub.md](hub.md) |
| `lib/dispatch/` | The hub's issue dispatch, which `lib/hub` mounts: the machines whose launchers report (`host.*` events; each name pinned to the launcher token it first came with), the jobs with their runs' costs (the tasks from `task.*` events; the spend and work time from what the hub reads of the run's Tendyard, `Saw`) and the last 50 messages their agents were sent (`send`, from the hub's page, a review or an `/agent` comment), `POST /api/dispatch` (a start answers once its job is `starting`; the hub calls the launcher in the background and keeps the start until it ends, adopting it from the machine's next report if the answer was lost), the GitHub App, kept through a `Store` (the hub's database; `dispatch.json` and `github-app.json` without one). `Subscribe` and `Board` give the hub's stream the machines and jobs after each change (its `dispatch` event, marshalled once per change, `BoardJSON`); whether a run's Tendyard is on its machine is looked up once a minute at most (`machines.go`); the spec is [issue-dispatch.zh-TW.md](specs/issue-dispatch.zh-TW.md) |
| `lib/host/` | `agentapi host`, the launcher on each machine: its settings (the `host` section of the config file), the repositories it has or clones, a git worktree and a Tendyard instance for each job the hub starts (restarted after it exits, kept in `jobs.json`), its API for the hub behind its token (`server.go`), its `host.*` events and heartbeats to the hub (`hub.go`), and each job's GitHub token over a unix socket for its `git` and `gh` (`credentials.go`) |
| `lib/hostapi/` | The contract between the launcher and the hub that calls it: a job's key, the launcher API's bodies, the jobs as the launcher tells of them, its `host.*` events and token requests; types and small pure functions that import only `lib/util` |
| `lib/github/` | The hub's GitHub App, with no dependency beyond the standard library: registering it from a manifest, its JWT, installation tokens for one repository (kept until five minutes before they expire) or all, and the REST calls the dispatch makes as the app |
| `lib/webpush/` | Web Push with the standard library only: a subscription's check, the payload encrypted for the browser (RFC 8291, `aes128gcm`), the VAPID key and its ES256 token (RFC 8292), and `Sender.Send`, which posts to the push service and tells an ended subscription (404, 410: `ErrGone`) from another refusal; `Decrypt` is the browser's side, for tests |
| `lib/jsonapi/` | The JSON plumbing the hub, the dispatch and the launcher share: reading a body (1 MiB at most, or the endpoint's own limit), writing an answer, and `Error`, a refusal with its status and a code, answered as `{"code", "message", "error"}` (`WriteStatus`: one with its status's own code, as most of the hub's are) |
| `lib/hub/activity` | The hub's activity of the last year hour by hour (`activity.go`, `activity_db.go`, `GET /api/activity`: the work, and each scope's spend from the summaries' `spend.hours`) with its breakdown by agent type, project and the dispatch's counts (`activity_by.go`) and the year in review (`wrapped.go`, `GET /api/wrapped`). It takes the hub's database, the store's spans of work and spend hours (`AddWork`, `SetSpend`), the work going on (`Ongoing`) and a clock, not the `Hub` |
| `lib/hub/providers` | The hub's model providers (`providers.go`, `GET`/`PUT /api/providers`, `POST /api/providers/check` for the editor's Check connection) and their models' prices from OpenRouter (`prices.go`, `openrouter.go`, `POST /api/providers/prices`, `GET /api/providers/openrouter`); `Service.Mount` adds the routes, `Synced` is what `POST /api/providers/sync` seals. It takes the hub's database, an HTTP client, a logger and a clock |
| `lib/hub/schemagen` | The command `go generate` runs to write `lib/hub/hub-schema.json` from `hub.Schema` |
| `lib/sse/` | Server-sent events as the HTML standard defines them: a reader (data: lines joined, comments skipped, CR, LF or CRLF line ends) and a writer, used by the hub for the instances' summary streams and the browser's stream. `lib/httpapi` writes its streams with huma's `sse` |
| `lib/netaddr/` | The machine's IPv4 addresses: those other machines may reach it at (the hub's join URLs), and the one it reaches a host from (`Resolver`, for `{ip}` in `--public-url`) |
| `lib/netguard/` | The addresses the hub connects to at a URL others name (a launcher's, an instance's): `Policy` refuses loopback (unless allowed), link-local, unspecified and multicast addresses, in the URL (`CheckHost`) and at every connection (the dialer's `Control`), and its `Client` follows no redirect |
| `lib/userconfig/` | The user's settings file, `~/.agentapi/config.yaml`: flags by name, read by `agentapi server`, written by `agentapi hub` |
| `lib/registry/` | The entries of the Tendyard instances running on a machine (`~/.agentapi/instances`): writing one atomically, listing them and removing those whose process is gone, or whose PID another process got (its start time differs, on Linux and macOS) |
| `lib/atomicfile/` | Replacing a file at once so a crash leaves the old data or the new: a temporary file, synced, renamed into place, then the directory synced (the settings file, registry entries, the launcher's `jobs.json` and instance token, the hub's model providers an instance keeps, the provider ledger's rewrite) |
| `lib/hubdb/` | The hub's SQLite database, `hub.db` (modernc, WAL, synchronous FULL, an exclusive lock, 0600, migrations by `user_version`): the parts of the hub mark what changed and one background flusher writes every marked part in one transaction; `Update` writes at once; documents for state kept whole, each with its version (`LoadDocument`, `SaveDocument`), and rows read with `Each` and `CloseRows`, which `lib/statedb` uses too |
| `lib/writeretry/` | The state of a write that keeps failing, which `lib/statedb` and `lib/hubdb` share: the attempts in a row that failed, when the next is due (`Backoff`: a base delay doubled up to a maximum, or a fixed one), whether the failure was reported, and what a write that goes through again ends; with a clock tests replace. `lib/webhook` waits between a delivery's attempts by its `Backoff` |
| `lib/selfupdate/` | Installs the latest release of k1dav-c/agentapi in place of the program (`agentapi update`, `POST /update`): the lookup on GitHub, the binary for the platform, its check against the release's `checksums.txt` and that it runs as that version, and the rename under a lock file next to the program, the file and then the directory synced to disk (`Install`); whether the user can replace the program, with the one-time fix (`Program.Blocked`); `selfupdatetest` serves a fake release for tests |
| `lib/shellterm/` | The shared shell terminal |
| `lib/htmlpreview/` | Makes HTML previews self-contained for `GET /files/preview` by embedding resources referenced by relative paths as data: URLs |
| `lib/filelock/` | The flock that Tendyard instances on one machine take in turn: replacing the program (`selfupdate`), an agent CLI updating itself before a restart |
| `lib/procenv/` | The environment of the processes Tendyard starts: the agent, the terminal's shell |
| `lib/agenthome/` | Where the agents keep their state (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `PI_CODING_AGENT_DIR`) |
| `lib/handoff/` | Types of the human-reply API |
| `lib/logctx/`, `lib/util/` | Context-based logging and shared helpers |
| `internal/version/` | The version, stamped at build time |
| `internal/protorecord/` | Recorded protocol fixtures of the native adapters: the recorder (a tee around an adapter's `StartProcess`), the scrubber, `protoreplay` (plays a fixture back to an adapter) and `record` (`make record-fixtures`) |
| `chat/` | The chat UI (Next.js) |
| `e2e/` | End-to-end tests against a scripted Claude Code (`e2e/fakeclaude`) |

The internal imports point one way, from the commands to the leaves:

- `cmd/server` → `lib/httpapi` → `lib/convstate`, `lib/webhook`, `lib/native`, `lib/statedb`,
  `lib/httpmw`, `lib/workspacefs`, `lib/gitdraft`
- `lib/convstate`, `lib/webhook` → `lib/instanceapi` → `lib/agentstate` → `lib/util`
- `lib/native` and its adapters, `lib/statedb` → `lib/agentstate`: only the server reaches
  `lib/native`
- `lib/hub` and its subpackages, `lib/statedb` → `lib/hubdb`: the documents' and rows' helpers;
  `lib/statedb`, `lib/hubdb` and `lib/webhook` →
  `lib/writeretry`, which imports no package of the repository
- `lib/native`, `lib/hub` → `lib/provider` → `lib/userconfig`, `lib/instanceapi`,
  `lib/agentstate`, `lib/pricing`, `lib/atomicfile`
- `lib/native` → `lib/providerproxy` → `lib/provider`, `lib/agentstate`
- `cmd/account`, `cmd/server`, `lib/native` → `lib/accounts` → `lib/agenthome`, `lib/atomicfile`
- `cmd/hub`, `lib/hub` → `lib/instanceapi`, `lib/httpmw`, which imports only `internal/version`:
  the hub doesn't build the server
- `lib/hub` → `lib/dispatch` → `lib/hostapi`, `lib/github`, `lib/jsonapi`: the dispatch uses the
  launcher's types from `lib/hostapi`, so the hub doesn't build the launcher; `lib/github` and
  `lib/jsonapi` import no package of the repository
- `lib/hub`, `lib/dispatch` → `lib/netguard`, which imports no package of the repository: the
  address checks of the instances' and the launchers' clients
- `cmd/host` → `lib/host` → `lib/hostapi`, `lib/instanceapi`, `lib/jsonapi`, `lib/userconfig`,
  `lib/procenv`, `lib/netaddr`, `lib/atomicfile`: the launcher doesn't build the server or the hub

<a id="startup-and-shutdown"></a>

## Startup wires the agent and server; shutdown closes their resources

`agentapi server [flags] -- <agent command>` (`cmd/server/server.go`):

1. Flags come from the command line, `AGENTAPI_*` environment variables or
   `~/.agentapi/config.yaml` (`--config`), in that order (viper).
   `cmd/server/userconfig.go` reports names that aren't flags and ignores a
   file it can't read, and a `state-db` or `pid-file` in it without `{port}`:
   every server reads the file, and only one can lock the database or write
   the PID file. A leading `~` in a path setting is the home directory, and
   `{port}` and `{hostname}` in `--state-db`, `--pid-file` and `--public-url`
   are filled in (`instanceapi.ExpandPlaceholders`). `{ip}` in `--public-url`
   stays: it changes while the server runs (DHCP). The webhook dispatcher
   fills it in whenever it builds the instance for an event, the summary or
   the registry entry (`publicURL` in `lib/webhook/dispatcher.go`), with the
   source address of the route to the webhook URL. `refreshIP` looks that
   address up through `netaddr.Resolver` (kept 30 s, each lookup bounded by
   `netaddr.DialTimeout`), outside the emitter's lock: before
   `instance.started`, after a configuration change, before each heartbeat
   and every 30 s. The events only read the last address found.
   The agent type is `--type`, else the agent command's name (`claude`,
   `codex`, `pi`, `agy` or `native-demo`); any other agent is refused.
   Once the type is known, a server without `--state-db` gets a default one
   (`defaultStateDB` in `cmd/server/options.go`):
   `state/<port>-<agent>-<directory>.db` beside the config file, where
   `<directory>` is the start of the working directory's SHA-256, since step 4
   refuses a file another agent or directory wrote. None on port 0; `off`,
   `none` or an empty value turn the state database off.
2. `nativeFactory` builds a `native.Factory` for the agent type (Claude
   Code, Codex, Pi, Antigravity CLI or `native-demo`) from its `agentSpec`
   (`cmd/server/agents.go`), beside the agents of `instanceapi.Agents`
   (their names and display names). Each adapter checks the agent's
   arguments first and refuses the ones that conflict with its protocol.
3. With a state database (the default), `statedb.Open` opens the file, takes its exclusive
   lock and migrates its schema.
4. `httpapi.NewServer` creates the emitter, restores the saved state (refusing
   a file written for another agent type or working directory, or one
   AgentAPI 2 kept for a PTY agent),
   creates the conversation, registers the routes, and starts the conversation,
   the queue loop and the webhook dispatcher.
   `Start` listens, then writes the registry entry (unless `--registry=false`)
   and serves.
5. On SIGINT, SIGTERM or SIGHUP, the webhook sends
   `instance.stopped` (waiting for it at most 2 s, and no more than half of
   `Stop`'s 5 s) and the registry entry is removed. A restart under way is
   cancelled, the HTTP server shuts down, and the queue loop stops. The
   agent and the shell terminal are closed, and the state DB is flushed and
   closed. SIGUSR1 flushes the state DB without stopping. An agent that exits
   doesn't stop the server: the conversation starts it again (see
   [Native adapters translate each agent protocol into shared events](#the-native-transport)).
6. SIGUSR2, or an update through the API, restarts the server in place
   (`cmd/server/reexec.go`, `selfExec.restart`). `selfExec` is the first
   thing the server sets up. It catches SIGUSR2, whose default action ends
   the process, so one that comes while the server starts or stops doesn't
   end it (one that comes before serving restarts the server once it
   serves). It also takes the arguments, the environment and the program
   then: once an update replaced the file, `/proc/self/exe` names a deleted
   one. The program is argv[0] as the shell found it (a path, or a name on
   `PATH`) if that is the running file, so a symlink an update repoints is
   followed; else `os.Executable`.

   Before it stops, the server runs the
   program with `--version`, then with the arguments and environment it will
   run with plus the hidden `--validate` (`cmd/server/validate.go`), 10 s each.
   `--validate` resolves the flags, variables and config file as a start
   does and checks what it can without starting anything: values,
   placeholders, the port, agent type and transport, the agent's
   arguments, the prices file, the allowed hosts
   and origins, the bind address, the webhook (`httpapi.CheckConfig`) and
   the state DB, read without locks and not migrated (`statedb.Check`). It
   doesn't listen, start the agent or write a file, and prints
   `ok state-db-schema=N` or exits non-zero with the reason. The state DB
   the server holds open can't be read by another process, so the new
   program skips it and the server checks it against N
   (`statedb.DB.CheckWriter`). If a check fails, the server logs why (the
   last line the program wrote) and goes on. Otherwise the server stops as in step 5, keeps its PID file (the PID
   stays), and `syscall.Exec` runs the program again with stdin, stdout and
   stderr; every other file Go opened closes on exec.

   A token a bare
   `--api-token` generated goes along in `AGENTAPI_GENERATED_API_TOKEN`,
   which the new program takes instead of generating one and removes from
   its environment, so clients stay signed in. Without a state DB, an
   initial prompt that went out is marked in `AGENTAPI_INITIAL_PROMPT_SENT`,
   so the agent doesn't get it again; with one, the restored
   conversation has it. Without a state DB, the session the conversation is
   in (`native.Conversation.SessionRef`, read as the program runs again) goes
   along in `AGENTAPI_RESUME_SESSION` as `<agent type>:<session>`. The new
   program takes it out of its environment before it starts the agent, and
   ignores it with a state DB or for another agent type
   (`carriedSession`). `httpapi.NewServer` gets it as
   `ServerConfig.ResumeSession`: it reads the session's log as
   `POST /sessions/{id}/resume` does (`resumeCarriedSession`), reports its
   messages, rich messages and name, and starts the agent resuming it. A
   session whose log it can't read (gone, or an agent without session
   logs) isn't resumed: the agent starts a new session and the chat gets a
   warning. The queue, requests, chosen settings and holds aren't carried. A shutdown signal
   during the stop wins. Each registry entry says the server restarts in
   place (`restarts_in_place`), for `agentapi restart`.

<a id="the-http-server"></a>

## HTTP handlers call the conversation and read the emitter

`lib/httpapi` uses chi for routing and huma for typed API operations. Huma also produces the OpenAPI
schema, which `make gen` writes to `openapi.json`. Requests pass through the following middleware
in order:

1. Host authorization: the `Host` header must name an allowed host (the port
   is ignored).
2. Request logging, which skips static files, event streams and the terminal.
   A read that worked (`GET`, `HEAD` or `OPTIONS` below 400) logs at Debug,
   which only `--log-level debug` shows: a client that polls `GET /status`
   would fill the log. Changes and refused requests log at Info, server
   errors at Warn.
3. Compression (`lib/httpmw`'s `Compress`): text, JSON, the event streams (flushed event by
   event) and the chat's files are gzipped for clients that take it; images
   go as they are. The hub uses the same middleware, and its proxy passes an
   instance's compressed responses on as they are.
4. CORS for the allowed origins, with credentials, so the chat's cookie works
   from another origin.
5. Cross-origin protection (`lib/httpmw.CrossOriginProtection`): reject state-changing browser
   requests unless their origin is trusted. A WebSocket upgrade counts as one, though it is a GET:
   the page that opens a socket can write to it and read it whatever CORS says.
6. Token auth, with `--api-token`: a Bearer token or the chat's session
   cookie. It runs after CORS, so preflights pass and a 401 carries the CORS
   headers the chat needs to read it.

The handlers are grouped by file:

| File | Handles |
| --- | --- |
| `server.go`, `routes.go`, `middleware.go` | The server's setup, start and stop, with `lib/httpmw`'s host, cross-origin and compression middleware; the routes, which each feature registers; request logging |
| `conversation_api.go`, `queue.go`, `turngate.go`, `sse.go` | Messages, status and timeline; the queue, its dispatch (with a continuation that is due first, `beforeQueue`) and `queue_update`; whether a turn may start now (`turnGateLocked`, which asks the agent's supervisor); `GET /events` |
| `tasks_api.go` | `GET /tasks`: the tasks the emitter derives (`lib/convstate`) |
| `history.go` | The pages of the lists (`before`, `limit`, `has_more`), read from memory or the state database; `GET /timeline/export` |
| `summary_api.go`, `spend.go`, `registry.go` | `GET /summary` and `POST /tasks/seen`, the summary the emitter keeps for clients that watch many Tendyard instances (`summaryAPI`); the spend worked out once a minute (`spendReporter`); the server's registry entry (`instanceRegistry`) |
| `native.go` | Delivering a message, requests, settings, interrupt, compaction, login retry; the observer (`nativeObserver`) |
| `limit.go`, `retry.go`, `sessions.go`, `subagents.go` | A turn a usage limit stopped (`/limit`); a failed turn that waits to be tried again (`/retry`); the agent's earlier sessions and what they cost (`/sessions`, `/cost`: `sessionAPI`); its subagents (`/subagents`) |
| `terminal.go`, `terminal_ws.go`, `files_api.go` | The shell terminal (`terminalAPI`), also over a WebSocket; the file viewer and the search for a file the agent named relative to a repository (`fileAPI`, over `lib/workspacefs`) |
| `git_api.go` | The uncommitted changes and the drafts (`GET /git/changes`, `POST /git/draft`; `gitAPI`, over `lib/gitdraft`) |
| `webhook_api.go`, `handoff.go` | The webhook's configuration (`GET`/`PUT /webhook`, `POST /webhook/test`), the instance it describes and its start (`lib/webhook` delivers); the human-reply API |
| `auth.go` | Token auth and the chat's sign-in (`authAPI`) |
| `restart.go`, `statedb.go` | Restarts (`beginRestart`); restoring and persisting the state |
| `update.go` | Updating Tendyard through its API (`POST /update`, `DELETE /update`, the `updater` module with its holds) and the summary's `update`; see [Restarts validate the replacement before handing work over](#restarts-and-updates) |
| `agent_update.go` | The agent CLI's version and its update through the API (`POST /agent/update`, `DELETE /agent/update`, `agentCLI`), the status's and summary's `agent_cli` |
| `idle_restart.go` | The run both updates share, which restarts once the agent is idle (`idleRun`, `idleWaiter`) |
| `provider_health.go`, `provider_ledger.go`, `provider_hub.go` | The model providers (`modelProviders`): the hub's providers kept in sync, the provider ledger, each provider's health; switching the agent off a provider the hub dropped |
| `models.go` | The API's types |
| `uploads.go`, `upload_prune.go` | Uploaded files (`uploadAPI`: `POST /upload`, and the images `GET /uploads` serves); removing the ones the conversation no longer refers to (`uploadPruner`) |

Chi routes outside huma serve the chat (`/chat/*`, with `/` redirecting there), uploaded images
(`/uploads/{checksum}/{name}`) and workspace images and PDFs (`/files/image`, `/files/pdf`).

`Server` holds the conversation: the native conversation and its supervisor, the emitter, the queue
and its lock (`s.mu`), the state DB, and the modules it wires. `s.mu` guards only the conversation.
The lock order is written down once, on `Server.mu`: the conversation's settings lock, `s.mu`, the
conversation's lock (which guards the supervisor's state), one feature module's lock, the
emitter's, then the dispatcher's and the state DB's.

Every other feature is a module with its own fields and lock, and a narrow view of the server.
Created during route registration: `fileAPI` (the working directory), `gitAPI` (the working
directory and the drafter), `terminalAPI` (the shell), `uploadAPI` (the upload store), `authAPI`
(the token check), `webhookAPI` (the dispatcher and state DB), `accountAPI`, `sessionAPI` (the
session logs and the providers' names) and `summaryAPI` (the emitter). Created with the server:
`modelProviders`, `spendReporter`, `uploadPruner` (handed `scanUploadRefs`, which reads the
conversation under `s.mu`), `instanceRegistry`, and the two updates, `updater` and `agentCLI`. The
updates register their holds on the supervisor themselves and reach the conversation only through
`updateHost` and `relaunchHost`, which `Server` implements: the one step of each that needs the
agent idle runs under `s.mu`.

`lib/httpapi` wires three packages that don't know HTTP:

- `lib/convstate` holds the conversation's state. Under its lock the
  emitter calls only what doesn't block or take it: the `Persister` (the
  state DB queues the writes), the status change handler
  (`webhook.Dispatcher.StatusChanged`, which queues without waiting) and
  the instance in the summary (`Dispatcher.Instance`, which reads the last
  `{ip}` found). The lock order is the emitter's, then the
  dispatcher's and the state DB's.
- `lib/webhook` reads the emitter only through subscriptions (`Source`),
  like an `/events` client, on goroutines of its own.
- `lib/workspacefs` reads the working directory; `fileAPI` turns its
  refusals into 400, 403 and 404.

Huma names an OpenAPI schema after its Go type's name, whichever package
declares it, so the handlers use `convstate.StatusChangeBody`,
`instanceapi.SummaryBody` or `webhook.Config` as they are, without aliases.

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

`stable` becomes the API's backward-compatible `stable` status (the agent is idle, or only waits for
an answer); `initializing` and `changing` become `running`.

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

`native.Conversation` runs the conversation on top of an `Adapter`, one per agent protocol:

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

- **Sink.** An adapter reports what its agent does through a `Sink`: turns
  started and completed, rich messages, timeline events, requests opened and
  closed, the session name and the reference that resumes the session, a
  lost login, errors. Sink calls come from the adapter's read loop and never
  overlap. A rich message is sent whole each time it grows (a snapshot, not a
  delta), and message and request IDs never repeat across the adapters of one
  factory, because one conversation outlives its adapters.
- **Optional parts.** An adapter that implements `Configurable` has settings
  (permission mode, model, reasoning effort) and reports the ones the agent
  changes by itself through `SettingsSink`; `Compacter` compacts the context
  on request; `UsageSink` takes the context and rate limit usage.
  `Capabilities` says which of steer, interrupt, resume, images, settings and
  compact the agent supports. The API and chat offer operations from these
  capabilities, not from the agent type.
- **Attempts.** The agent's lifecycle is a state machine with one owner
  (`lib/native/machine.go`; spec: [native-lifecycle.md](specs/native-lifecycle.md)).
  Every event that starts, replaces or loses the agent goes through one
  transition function under the conversation's lock. It moves the phase
  (`starting`, `running`, `waitingLogin`, `restartDelay`, `replacing`,
  `failed`, `closed`) and returns the effects (a launch, a timer, a lookup of
  the accounts), which run without the lock and post their results back as
  events. Every adapter belongs to an attempt. Restarting or replacing the
  agent starts a new one, and events from an older adapter, timer or launch
  are ignored. The factory runs only inside the transition for the current
  attempt, so an agent that was replaced can't change the conversation, and
  a replaced launch creates no adapter.
- **Lifecycle.** Launching an adapter starts the process and its session, new
  or resumed from the session reference. An adapter that finds no login
  returns `LoginRequiredError`: the conversation reports `login_required` and
  launches it again every 5 seconds, or when `POST /login/retry` asks. Once
  the agent runs, the conversation gives it the settings chosen for the
  session, reports its capabilities and sends the initial prompt. `Restart`
  replaces it with a new session. `Switch` opens another session, or a copy
  of it, with that session's messages. The server reads them from the agent's session log
  (`sessions.Store.ReadHistory`; `GET /sessions` lists the sessions). The
  subagents the agent ran in the session are read the same way, from their
  own logs (`sessions.Store.Subagents`), for `GET /subagents` and the chat's
  Lineage panel. Their state comes from the Agent tool call that started
  them. A subagent's timeline events and messages (`GET /timeline?subagents`,
  `GET /subagents/{id}`) are kept until its log changes.
- **Exits.** An agent that exits on its own, or fails a start the
  conversation made by itself (the first, after an exit or a wait for a
  login), is launched again on its session after the next of
  `RestartDelays` (2, 10 and 30 seconds), as a new attempt. The observer
  hears of each attempt (`AgentExited`; the server shows the lifecycle
  `restarting`) and of the conversation giving up after the last (`failed`);
  no agent runs then until a replacement. Once an agent has run 5 minutes,
  the count starts over. One that reported a lost login before it exited
  waits for the login instead. A start a caller waits for (`Replacement.Start`)
  isn't made again: the caller gets its error.
- **Costs.** `sessions.Store.Costs` reads the model calls of every session in
  the directory, its subagents' included, from the same logs (`GET /sessions`,
  `GET /cost`): Claude Code's assistant messages (one per message id), Codex's
  token counts, Pi's reported costs. `lib/pricing` prices each call, except a call
  to a provider that has a price for its model, which gets that price
  ([Prices](#model-providers)); Claude
  Code's `cost-state` records add the tokens its log doesn't list
  (compaction) as unitemized calls at the same prices; a cost that differs
  for the same tokens adds nothing and is logged once per model. Each call has its model provider
  ([Usage by provider](#model-providers)): Codex's from its log, Claude Code's from the provider
  ledger, which the reading asks for what was appended since (a ledger that changed attributes
  again only the sessions whose entries did). Calls copied by a fork count once, in the earliest
  session, by the logs' creation times (statx on Linux, stat on macOS;
  elsewhere their first lines'). The Store indexes each log's size, read
  offset and reader state, with its calls priced. It reads only complete new
  lines from growing logs, prices only the calls they add or complete, and
  rereads logs that shrink or are replaced. A reading in which no log's calls
  changed returns the last result; otherwise it works out again only the
  sessions whose logs changed, and adds up the sessions' costs. Concurrent
  requests share the read. The index's size limit doesn't apply to the logs a
  cost reading goes through (`agentlog.Pass`): every reading reads all of them
  in the same order, and a limit that forgot the log read longest ago would
  forget each one just before it is read again. The index removes logs that no
  longer exist.
- **Log formats.** Each format is decoded in one place (`lib/agentlog`):
  what is a prompt, injected context or a tool result is decided once, for
  the adapters, the history and the costs alike.
  Records a parser doesn't know, lines it can't decode, and model calls
  without a model or usage, or whose usage reads as no tokens (a renamed
  field, which would cost $0 without a word), are logged once per log and
  kind at Warn with the CLI version the log records, so a changed format
  shows in the server's log. Claude Code's own messages (`<synthetic>`),
  Codex's counts of the rate limits alone and Pi's failed and aborted calls
  use no tokens, and don't count.
- **Protocol drift.** The adapters decode what the agent sends with
  `agentio.Decode`: a field whose value changed type is left out, not the
  record, as a lost turn end would leave the turn running for good. Record
  types an adapter doesn't know, changed fields and records that don't
  decode are counted per process (`agentio.Drift`) and logged once each at
  Warn, with the CLI version from the handshake, as is behavior an adapter
  works around (`Drift.Unexpected`): Pi refusing a prompt as busy while no
  run was reported, or a Pi run that ends with `agent_end` (`willRetry`
  false) and no `agent_settled`, whose turn the adapter ends once Pi has
  been quiet for 10 seconds (not while it compacts or retries).
- **Usage limits.** When the account's usage limit stops a turn, the adapter
  ends it with the `limited` stop reason (Claude Code's limit messages and a
  `rejected` rate limit event, Codex's `usageLimitExceeded`, a quota error of
  Pi's provider, an agy error that says the quota is used up). The conversation keeps it as a `LimitStop` with the reset
  time until a turn starts: the server's queue waits while it holds
  (`HoldsQueue`), and a continuation scheduled for the reset
  (`ScheduleContinue`, `--auto-continue`) goes out on the queue's tick before
  the queued messages. A limit stop and a retry wait (below) are one hold
  (`hold.go`), of which a conversation has at most one: a turn ends it, and
  a turn whose message doesn't reach the agent gives it back. A continuation
  or retry that `ContinueIfDue` sends is decided and begun under the
  conversation's lock; the turn records the hold it continues, so a
  continuation the limit stops again is scheduled again, and the record goes
  with the turn's agent on a restart, a switch or an exit.
- **Transient errors.** A turn that fails on an upstream error that may pass,
  after the agent's own retries, ends with the `transient` stop reason: an
  HTTP 5xx or 429 (Claude Code's `api_error_status`, the `httpStatusCode` of
  Codex's `codexErrorInfo`), Codex's `serverOverloaded`, a connection that
  failed, Pi's `auto_retry_end` without success, or text `IsTransientError`
  matches. Usage limits and login problems are classified first
  (`ClassifyFailure`, which all four adapters call). The conversation
  keeps a `RetryWait` with the next retry's time
  (`Policy.RetryDelays`, `--retry-delays`), warns instead of reporting an
  error, and holds the queue (`HoldsQueue`). `ContinueIfDue` sends
  `ContinuePrompt` on the queue's tick once it is due; if that turn fails the
  same way, the next delay follows (the hold it continued counts them), and after the
  last the failure is an error. A turn that starts ends the wait; `RetryNow`
  and `CancelRetry` back `POST` and `DELETE /retry`.
- **Turns.** A message starts a turn only while the agent is idle; otherwise
  `StartTurn` returns `ErrMessageValidationChanging` and the server queues the
  message. Turns wait the same way while the agent compacts its context. A
  message whose write the agent didn't confirm (`ErrUnconfirmed`: a timeout,
  a cancel, the agent's exit) may still reach it, so it stays in the
  conversation and its turn stays active until the agent's events end it.
  `Interrupt` ends such a turn if the agent never started it.
- **Requests.** Approvals, questions and plans become `RequestState`s with a
  status (`pending`, `resolved`, `withdrawn`, `expired`) and a
  `response_capability` (`live`, `message`, `not_resumable`). An answer
  reaches the adapter at most once, and requests still open when a turn ends
  expire. An answer the agent didn't confirm may still reach it, so the
  request takes no other answer: it stays pending until the agent closes it
  or the turn ends. Secret answers are redacted everywhere except the input sent to the agent.
- **Observer.** Changes besides messages and status go to an `Observer`,
  which the server implements to update the emitter. The conversation's
  state (`agentstate.ConversationState`: capabilities, login, the agent's
  settings, usage, and its `StoredState`: the settings chosen, a limit stop,
  a retry wait) is reported as a whole through `StateChanged`. It is sent only when a part changes;
  related changes are reported together. The rest are
  events: an agent accepts turns (`Started`), rich messages, the timeline,
  requests, the session's name and reference, an exit. It is called with
  the conversation's lock held, so it must not call back into the
  conversation. A restart restores the stored state through
  `native.Config.State`.
- **Processes.** `procutil` starts the agent in its own process group, with the
  environment the adapter builds with `lib/procenv`, which leaves out the
  variables of a parent agent session. `agentio.Host` runs the process for
  the adapter. It doesn't start one once the adapter was closed, and hands
  its output, line by line, to one loop goroutine, which also runs the
  functions posted to it and one timer: for the snapshots the throttle held
  back (`agentio.Throttle`, 100 ms) and the 10-second wait for an
  interrupted turn to end (`agentio.InterruptDeadline`), which starts when
  the agent accepts the interrupt, even after `Interrupt` stopped waiting for
  that answer. That goroutine calls the Sink. The `pi` and `agy` adapters
  run on `agentio.Session`, which owns that loop, the exit (what waits on
  the agent's answer is dropped under the adapter's lock, then the calls
  fail and the held-back snapshots go out) and the close, so a fix to
  either reaches both. The agent has exited, for
  `Wait`, once the process is gone and the loop has handled its output, or
  2 seconds after the process is gone: a process the agent started can keep
  the output open. Stopping the agent
  closes its input, then sends the group SIGTERM after 3 seconds and SIGKILL
  2 seconds later. Before that, the adapters interrupt a running turn and
  wait up to 3 seconds for it to end, so the agent's session log doesn't end
  in a tool call without result. The group outlives the agent while a
  process in it runs, so however the agent exits (on its own, stopped, in a
  restart), `procutil` then sends the group SIGTERM and 2 seconds later
  SIGKILL (`GroupGrace`), and stops signaling it once it is gone.

The adapters:

| Adapter | Process | Protocol |
| --- | --- | --- |
| `claude` | `claude -p --input-format stream-json --output-format stream-json ...` | Stream-json messages on stdin and stdout, plus Claude Code's control protocol: `initialize`, `can_use_tool` (approvals, questions, plans), `set_permission_mode`, `set_model`, `apply_flag_settings`, `get_settings`, `get_context_usage`, `interrupt` |
| `codex` | `codex app-server` | JSON-RPC: `thread/start`, `thread/resume` or `thread/fork`, `thread/inject_items` (the conversation a new thread gets from another provider), `turn/start` (carrying the settings), `turn/steer`, `turn/interrupt`, `thread/compact/start`, `model/list`; approvals, questions and MCP elicitations arrive as server requests; the plan mode is a collaboration mode |
| `pi` | `pi --mode rpc --session-id <id>` (`--fork <id>` for a copy) | JSON lines: `prompt` (also for steering), `abort`, `get_state`, `get_available_models`, `set_model`, `set_thinking_level`, `compact`; extension dialogs arrive as UI requests and are answered with `extension_ui_response` |
| `agy` | `agy acp` | Agent Client Protocol, JSON-RPC: `initialize`, `session/new`, `session/resume` or `session/load`, `session/prompt` (its response ends the turn; another one during the turn steers it), `session/cancel`, `session/set_mode`, `session/set_model`, `session/set_config_option` (the thinking level); `session/update` notifications stream the reply and tool calls, and approvals arrive as `session/request_permission`, which the adapter approves itself in bypass, and only edits in the working directory in agy's `accept-edits` |
| `demo` | none | A simulated agent that streams thinking, a tool call and a reply, and opens every kind of request |

<a id="model-providers"></a>

### A local proxy keeps provider keys out of agent environments

Claude Code and Codex can run on another model provider than their own
([Model providers](providers.md)): an endpoint such as a LiteLLM gateway, defined
in the config file's `providers` section or on the hub.

```mermaid
flowchart LR
  file["config.yaml<br/>providers"] --> source["provider.Source"]
  hub["hub: POST /api/providers/sync"] -- "HubSync, every minute" --> source
  source -- "Lookup, Models" --> conv["native.Conversation"]
  conv -- "SwitchProvider" --> adapter["ProviderRunner<br/>claude, codex"]
  adapter -. "RelaunchError" .-> http["PUT /settings<br/>prepareProviderRelaunch"]
  http -- "BeginProviderSwitch" --> conv
  adapter -- "Endpoint" --> proxy["providerproxy.Proxy<br/>127.0.0.1"]
  agent["Claude Code, Codex"] -- "the proxy's token" --> proxy
  proxy -- "Lookup, the key" --> provider["the provider"]
  source --> proxy
```

- **Where they come from.** `cmd/server` gives a Claude Code or Codex server a `provider.Source`
  (`NativeConfig.Providers`). `List` reads the config file again when its modification time
  changed, and returns its providers, then the hub's whose ID the file doesn't have. A provider
  that defines no models offers those `GET <base_url>/models` lists, kept 10 minutes per ID, URL
  and key. `cmd/server/userconfig.go` leaves the `providers` section to `lib/provider`, so it
  isn't an unknown setting, and warns when others can read a file that has it.
- **The hub's.** `HubSync` posts `/api/providers/sync` to the joined hub (`JoinedHub`: the
  webhook URL and secret the server started with, or those `agentapi hub join` or `leave` wrote to
  the config file since, which it reads at each sync; never the webhook `PUT /webhook` set, or a
  client of the API could have the agent use its own hub's providers, and keep them across
  restarts through the state database), signed with its secret as events are, and opens the answer with the same secret. The answer also proves
  that the sealed provider list belongs to that request's nonce, so a network observer can't replay
  an earlier list over HTTP; an answer without that proof is refused. The server syncs once (5 s at
  most) before the agent starts, which may start on one of the hub's, then every minute. Each answer is kept, sealed, in `hub-providers.json` beside the config file (`HubCachePath`),
  and `Restore` puts it back before the first sync: until the hub answers, `Source.HubSettled` is false.
  When the hub changes (another URL or secret than the one the providers came from, or none; a
  cache of another hub at `Restore`), `HubSync` drops them and the cache, then calls `OnChange`:
  the server has the conversation leave a chosen provider no longer listed
  (`native.Conversation.LeaveProviders`) and switches a running agent to its own provider,
  trying again every 10 s while a turn runs (`leaveHubProviders`), so a provider chosen from one
  hub never quietly becomes another hub's provider with the same ID.
- **Model lists.** `Source.Models` keeps what a provider listed for 10 minutes, then answers with it
  while it lists again in the background; a failed list isn't made again for a minute. Each list waits
  3 seconds at most, and `SettingOptions` asks the providers at once.
- **Settings.** `agentstate.Settings.Provider` is the provider the agent runs on, `default` for
  its own; it is set only for an adapter that implements `ProviderRunner`. `SettingOptions`
  lists the providers (`ProviderOption`: ID, name, `config` or `hub` origin, models), and the
  chosen provider is part of the chosen settings, kept in the stored state. Each launch gets it as
  `Resume.Provider` (`ProviderRun`: the provider and the model to start on). A chosen provider
  that is no longer defined is dropped with a warning, and the agent starts on its own. Before the
  hub answered (`HubSettled`), a chosen provider the hub may have stays chosen while the agent starts on its own,
  without the chosen model, which is that provider's.
- **The proxy.** The agent calls a provider through `lib/providerproxy`, never with its key.
  `cmd/server` makes the `Proxy` over the `Source` and gives it to the Claude Code and Codex
  adapters (`Config.ProviderProxy`) and to the server (`NativeConfig.ProviderProxy`), which closes
  it on shutdown, after the agent stops. `native.ProviderEndpoint` asks it where the agent calls a
  provider: the first time, it listens on `127.0.0.1:0` with a token of 32 random bytes; without
  a proxy, or one that can't listen, the launch or switch fails rather than hand over the key. A
  call must carry the token (`Authorization: Bearer` or `x-api-key`, compared in constant time),
  else it gets 401 and the provider isn't contacted. `/<id>/anthropic/<rest>` goes to
  `ClaudeBaseURL()/<rest>` and `/<id>/openai/<rest>` to `OpenAIBaseURL()/<rest>`, with the query,
  for the provider `Source.Lookup` has now (404 without one; 400 for a `.` or `..` segment, so a
  call stays under the base URL): the agent's credentials and the hop-by-hop headers stay behind,
  the others go on, and `Authorization: Bearer <key>` is added, the way the agents send one.
  `httputil.ReverseProxy` streams both ways (`FlushInterval: -1`, full duplex, an upgraded
  connection as it is), and the agent's cancellation ends the upstream call. Its client follows
  no redirect (`http.ErrUseLastResponse`): a gateway could otherwise point a call at an address
  only the machine reaches and have the answer stream back, and a 301 or 302 would turn a POST into
  a GET. A redirect answers 502 and counts as a failure rather than reach the agent, which would
  resolve a relative `Location` against the proxy and follow an absolute one with the token. Model
  lists still follow redirects with `provider.KeepKeyOnOrigin`: the key only to the same origin. The upstream has 30 s to connect, 15 s for TLS and 10 minutes for its headers,
  as long as Claude Code waits; the body has no limit. Each call that ends counts in its provider's
  health (`agentstate.ProviderHealth`): each minute's calls, failures (no answer, 5xx, 429, a body
  that broke off) and client errors (another 4xx) of the last 60 minutes, the time to the answer's
  headers of the latest 100 answers that weren't failures (p50, p95), and the last success and
  failure (its kind, status and the provider's message, from the first 4 KiB of the body). A call
  the agent cancelled before an answer doesn't count. `GET /settings` puts it in each
  `ProviderOption.Health`, and `provider_health.go` in the summary's `provider_health` every 30
  seconds and on `GET /summary`.
- **A switch.** `ApplySettings` with a provider checks the provider and the model (its first when
  none is given; back on the agent's own, the model it had before), then calls
  `SwitchProvider`. Claude Code switches while it runs: `apply_flag_settings` sets
  `ANTHROPIC_BASE_URL` (the proxy's `/<id>/anthropic`), `ANTHROPIC_AUTH_TOKEN` (the proxy's token), an empty
  `ANTHROPIC_API_KEY` and the model in `ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU}_MODEL`,
  `ANTHROPIC_SMALL_FAST_MODEL` and `CLAUDE_CODE_SUBAGENT_MODEL`, then `set_model`. Settings and
  provider mutations of one adapter run one at a time, so an older rollback can't overwrite a newer
  answer. A definite failure restores the previous environment and model. An unconfirmed answer or a
  failed rollback is an unknown state, not proof that nothing changed: the current adapter can't take
  more turns, and a replacement starts on the previous known provider and model. When the server
  can't relaunch then (a turn or compaction runs, it restarts), the conversation starts that
  replacement by itself once the turn ends (`evRecover`). An agent that starts
  on a provider gets these variables (and `ANTHROPIC_MODEL`) at launch, and skips the login check.
- **A relaunch.** An adapter that can't make the switch while it runs returns a `RelaunchError`:
  Claude Code going back to its own provider, whose environment only a new process has, and
  every Codex switch. `ApplySettingsAndRelaunch` then has the server prepare the replacement in the
  conversation's settings lock (`prepareProviderRelaunch`, under `s.mu`, as a restart begins), which
  calls `BeginProviderSwitch`. That refuses with `ErrTurnActive` (409) while a turn runs or the
  context is compacted, chooses the settings, and returns the `Replacement` the server starts once
  the settings lock is released: a start can take minutes, and a settings change meanwhile gets
  409 (`ErrReplacing`) rather than waiting for it, while messages wait in the queue. Once the new
  agent runs, it is checked to run on the provider asked for. It starts on the same session (`Resume.Ref`), or with `Carry` on a new
  one that gets the conversation's messages (`Resume.Carry`). Codex binds a thread to its
  provider, and an OpenAI thread holds items others refuse (additional tools, encrypted
  reasoning): app-server starts with `-c model_providers.agentapi-<id>={…}` (the Responses API at
  the proxy's `/<id>/openai`, the proxy's token in `AGENTAPI_PROVIDER_API_KEY`) and
  `-c model_provider="agentapi-<id>"`, and the new
  thread gets the messages as text through `thread/inject_items`, the latest that fit in 200,000
  characters.
- **Usage by provider.** Each model call counts toward the provider it went to (`ModelCall.provider`,
  `SessionCost.providers`, the summary's `spend.providers`). Codex's log names it: `session_meta`
  has the thread's `model_provider` and each `thread_settings_applied` event the one it changed to;
  `agentapi-<id>` is provider `<id>` (`codexlog.ProviderID`), any other is the agent's own. Claude
  Code's log doesn't, as its endpoint comes from the environment, so Tendyard records it in the
  provider ledger (`lib/providerlog`, see [Stored state restores conversations and hub records after restarts](#persistence)). `native.Config.ProviderUsed`
  reports `ProviderUse` (the session, the provider, since when) once an agent that can switch
  providers started and its session is known, when the session becomes known later (dated from
  the start, so a new session's first calls count), and after a switch in place; never the session
  a fork copies. `lib/httpapi` (`provider_ledger.go`) appends each report in the background, in
  order, as the conversation reports it with its lock held. `sessions.Store` gives each call of a
  Claude Code session (its subagents' included; a fork's copy of an earlier call counts in that
  session) the provider of the session's latest entry at or before the call, and the agent's own
  before the first entry or without one. Pi doesn't support Tendyard's provider switching, so its
  calls are attributed to its own provider.
- **Prices.** A provider carries prices of its models (`Provider.Prices`, by model ID, per million
  tokens, with their `source`): the config file's `prices`, or the hub's, which travel sealed with
  the providers (`wireProvider.prices`). `sessions.Config.ProviderPrices` (`Source.Prices`) gives the cost reading a
  `provider.PriceTable`; once the calls are attributed, `atProviderPrices` prices a call to a provider
  with a price of its model at that price, and a call it priced so before at `lib/pricing`'s again when
  the provider's price is gone (on a copy, as attributing does). The reading keeps a digest of the table (`pricesKey`): when it
  changes, every session is priced again, though no log changed. On the hub, `lib/hub/providers/prices.go`
  keeps OpenRouter's list (`openrouter.go`: fetched within 30 s, `pricing` per token converted to per
  million, models without a price, and routers with one below zero, left out) in the hub's database,
  gets it again when a day old (checked every 10 minutes while the hub has providers; an hour after a
  failure) and on `POST /api/providers/prices`; each refresh also lists the models of the providers
  that define none (`provider.ListModels`). Each model's price is the OpenRouter model the providers' document
  picks for it (`openrouter`: an ID, or `none`), else the one whose normalized name (lowercase,
  without the vendor prefix and a precision suffix such as `-nvfp4`) is the model's, among those
  without `:` or a leading `~`, and only if one is.

<a id="accounts"></a>

### Accounts are directories the agent is pointed at

Claude Code and Codex keep their login and state in one directory, which a variable moves
(`CLAUDE_CONFIG_DIR`, `CODEX_HOME`). An account ([Accounts](agents.md#accounts)) is such a
directory, `~/.agentapi/accounts/<agent>/<name>` (`lib/accounts`), and switching accounts is
starting the agent with another value.

- **Sharing.** `Store.Link` makes each shared entry of the account a symlink to the default
  directory's: the history (Claude Code's `projects`, `todos`, `file-history`, `plans` and others;
  Codex's `sessions`, `archived_sessions`, `history.jsonl`, `session_index.jsonl`), created in the
  default directory when it isn't there yet so the link has a target, and what the user set up
  (`settings.json`, `CLAUDE.md`, `config.toml`, `AGENTS.md`, `skills`, …) when the default has it.
  An entry the account has of its own is kept: a non-empty directory, a file, or a link elsewhere.
  An agent that saves a shared file with a rename (Claude Code's settings, Codex's config) replaces
  the link in the account with a file of its own, which diverges from then on but never writes
  through to the default's. Codex's thread databases are shared by `CODEX_SQLITE_HOME`, set to the
  default directory unless the server has one of its own. Credentials stay in the account. Claude Code's `.claude.json`, which names the
  signed-in account, can't be shared; `Add` gives a new account the MCP servers, a few choices and
  each project's trust and allowed tools from the default's, once. Because the session logs are in
  the default directory, `lib/sessions` and `lib/agentlog` read them there, with the server's own
  environment, whichever account wrote them.
- **The setting.** `agentstate.Settings.Account` is the account the agent runs on, set for a
  conversation with accounts (`native.Config.Accounts`, `cmd/server`'s `accountSource` for Claude
  Code and Codex); `SettingOptions.Accounts` lists them with whether each is signed in and until
  when a usage limit holds it. The chosen account is part of the chosen settings in the stored
  state. Before each launch the conversation resolves it (`launchAccount`, without its lock, since
  `Env` links the directory first) and passes it as `Resume.Account`, whose `Env` the Claude Code
  and Codex adapters add to the process's environment; their login hint then puts the variable in
  front of the command. An account that can't be used any more falls back to `default`.
- **A switch.** `ApplySettings` with another account returns `ErrProviderRelaunch`, and
  `ApplySettingsAndRelaunch` replaces the agent as for a provider relaunch: `beginAccountSwitch`
  (`ReasonAccount`) starts one on the same session (`restartResumeLocked`), drops the hold of a
  limit stop and forgets the old account's rate limits. A change of account and provider at once is
  refused.
- **During a login wait.** The status reports the new account once a switch is accepted
  (`onAccountLocked`, which a launch calls too, so the account an agent waits for the login of is
  the setting). While the agent waits for a login, no agent takes settings, so `applySettings` lets
  only an account change through (`accountChangeAwaitingLogin`) and `SettingOptions` lists the
  accounts only;
  `beginAccountSwitch` then replaces the waiting conversation like a running one: retiring ends the
  wait and its retry timer (the attempt moves on, so a start of it already under way is
  dropped before it creates an adapter), and the old account's login is cleared. A login that completes first leaves a running
  agent, which the switch replaces as usual.
- **Adding one.** `POST /accounts` (`lib/httpapi/accounts_api.go`, through `httpapi.Accounts`, the
  conversation's `native.Accounts` with `Create`) makes an account with `Store.Create`: the name
  checked by `CheckName`, the directory made with `Mkdir` so an existing one (or a link in its place)
  is refused, then linked as `Add` does. It doesn't touch the conversation; the next
  `SettingOptions` lists it. A switch to an account that isn't signed in leaves the agent waiting for
  its login, without the options the agent knows, so `PUT /settings` answers with the accounts only.
- **Usage limits.** A limit stop records the account it happened on until the limit resets
  (`StoredState.AccountLimits`; an hour when the agent didn't say). With `Policy.AccountAutoSwitch`
  (`--account-auto-switch`), an effect lists the accounts without the conversation's lock
  (`fxAccounts`), then `evAccounts`, if the attempt and the stop are still the ones it was listed
  for and no turn started, picks the next
  account (`accounts.Next`: in order after the current one, signed in, not limited), replaces the
  agent by itself (`ReasonAccountLimit`, an automatic replacement the server's take the place of)
  and turns the stop's continuation due now. The queue's tick sends it once the new agent is ready
  (`ContinueIfDue`). That continuation is marked (`hold.switched`), so a stop of it is scheduled
  again only with `--auto-continue`.

<a id="events-and-the-conversation-state"></a>

## The emitter keeps conversation state and notifies subscribers

The `EventEmitter` (`lib/convstate`) stores the state clients read: the messages, rich
messages, the timeline, requests, the tasks, the queue, the status snapshot (status, lifecycle,
server ID, turn, the agent's session ID, capabilities, settings, usage with the prompt cache, a
usage limit stop, a retry wait, login).

- Every change to a message, a rich message, a request, a task or the queue
  gets the next sequence number (`seq`); the status and errors
  are replayed whole, and the timeline is read with `GET /timeline`. The
  conversation is identified by an `epoch`, which changes when its history is
  rewritten: a message taken back, a reset, a restore after a crash. Rich
  messages are found by their key through an index, so a resumed session of
  tens of thousands of them loads at once.
- `GET /events` streams the changes as server-sent events: `message_update`,
  `status_change`, `rich_message_update`, `agent_error`, `request_update`, and
  a `heartbeat` every 15 seconds. With `?sync=1` the stream starts with a
  `session_sync` event, adds `task_update` and `queue_update` (which clients
  that don't opt in never get: some reject event types they don't know),
  replays only what changed since `since=<seq>` when the epoch matches, and
  gives events SSE IDs, so a reconnecting `EventSource` resumes from
  `Last-Event-ID`.
- Changes that updates can't express, such as retracting a message, create
  a new epoch and close the conversation's subscriptions. Clients reconnect
  with the old epoch to receive a full replay with the correct SSE IDs.
  Subscriptions also close if they fall behind their buffer, or if opening
  a session would stream more than a quarter of a buffer of rich messages.
- The emitter holds a window of the conversation (`window.go`). With a
  state database (`WithHotTasks`) it holds the rich messages and timeline
  events of the latest 100 tasks only (`DefaultHotTasks`): when a task
  starts, `trimLocked` lets go of the earlier ones, which come first in
  both lists: it moves the rest into new slices, so the old ones are freed,
  and rebuilds the index.
  The messages and the tasks stay; the tasks are derived from all the
  messages. `richBase` is the stored position of the first rich message
  held, so the persister's positions don't change. `Page` turns a cursor
  into a run of tasks (`PageRange`: the tasks with their numbers, the
  first and next task's IDs and starts, whether it reaches the start);
  `MessagesIn`, `RichMessagesIn` and `SessionEventsIn` read a page from
  memory, the last two reporting when it reaches what the emitter let go
  of, which `lib/httpapi` then reads from the state database.
- A full replay holds the latest 20 tasks (`DefaultRecentTasks`, the
  `recentLocked` page) and has the current seq. A replay since a seq holds
  every later change the emitter has, of earlier tasks too; one from
  before `coldSeq`, the latest change of a rich message it let go of, is
  full instead. Tasks carry their `number`, set where the emitter hands
  them out (`numbered`) and not stored.
- A full replay to a `sync=1` client sends the status and errors first,
  then the tasks the newest first, each with its messages in ID order and
  then its rich messages, and what came before the first task last
  (`newestTaskFirstLocked`): the task the user looks at arrives whole
  before the earlier ones. A rich message without a `task_id` goes with
  the one before it. Other replays keep their order: the messages, the
  status, the rich messages.
- The emitter keeps the pending requests and the 50 that closed last
  (`native.MaxClosedRequests`). It drops an older closed request without an
  event, so a client that resumes with `since=` keeps the same bound: of the
  closed requests it holds, the 50 with the latest `closed_at`, which is what
  a full replay gives. The chat does this in `mergeRequests`.
- The emitter derives tasks (`tasks.go`). A user message
  starts a task; messages added during it steer the task. It ends when the
  agent is idle with no open request. After an answer
  leaves the agent idle, a timer allows 3 seconds for work to resume before
  ending the task; a message sent then starts a new task, since the agent
  isn't working. The server tells the emitter before it sends the message
  (`SendingMessage`). Rich messages get
  the running task's `task_id` on arrival. Restored and resumed messages are
  treated as completed history.
- The emitter maintains a conversation summary (`summary.go`) with the
  instance, status, `attention` (why the agent needs the user), title, latest
  task, pending requests, queue and usage. While a summary subscriber exists,
  it recalculates once per emitter call that changed the conversation,
  after all the call's changes (a turn's end stops the agent and ends its
  task in one call), and sends `summary_update` only if the summary differs.
  Growing reply text therefore sends no summary update. Only
  `/events?only=summary` subscribes to these updates; its stream also sends
  heartbeats. `PUT /webhook` triggers another
  check, and rewrites the registry entry, because it can change the instance
  ID and URL.
- For an agent whose session logs it reads, the server works out the summary's
  `spend` once a minute (`spend.go`): `sessions.Store.Costs` reads the logs
  incrementally, and the hours of its total that end within the last 24 hours
  and 7 days are added up, their cost and their tokens (each hour of a
  `SessionCost` keeps both, so a call's tokens count once, where its cost
  does). Each provider's hours (`ProviderCost.Hourly`) are added up the same
  way into `providers`, for the providers with calls in the last 7 days.
  `EventEmitter.SetSpend` sends the summary only when the amounts, tokens or
  providers change; `updated_at` says when they did. Its `scope` hashes the
  machine's host name and ID with `sessions.Store.Scope` (the agent, the
  directory's real path, where the agent keeps its logs), so a hub counts two
  Tendyard instances that read the same logs once.
- The emitter also records when a client last showed the conversation
  (`POST /tasks/seen`, which the chat calls while it shows it). The latest
  task is `unread` when it ended after that. The state DB keeps the time; a
  restore without it marks the restored tasks as seen.
- A status change between `running` and `stable` triggers the
  `run.status_changed` webhook event. While the webhook sends events of the
  conversation (`task.*`, `request.*`, `message.*`, `tool.*`, `login.*`,
  `limit.*`, `agent.error`; one that sends only `instance.*`, a hub's
  default, doesn't), the
  webhook observer subscribes to the emitter like an `/events` client and
  turns its events into them: the emitter's task updates into `task.*`, an
  agent message once the next one starts or the turn ends. `PUT /webhook`
  starts and stops it. It doesn't send what the emitter held when the
  observer subscribed, or messages older than Tendyard's start (a resumed
  session's). A subscription the emitter ended is taken up again from the
  seq the observer got to, as a client resumes with `since`. It keeps only
  how far it got through the messages and tasks, the tool calls waiting for
  their result (at most 64), those that returned in the latest 64 messages
  with results, and the open requests, and forgets the conversation on a
  reset. The dispatcher delivers the events one at a time from a queue, with
  retries, and signs them with `--webhook-secret`.
- `SetState` takes the conversation's state whole and diffs it against the
  last: what changed of it goes out as one `status_change`, each part absent
  until the agent reported it (an agent without settings shows none), and the
  capabilities and usage stay while no agent runs.
- With a state DB, the emitter hands every change to its `Persister`, which
  encodes messages and rich messages on its writer goroutine from a copy, so
  a long message streaming in doesn't hold up the emitter. That is the one
  path to the state DB: native → observer → emitter → `Persister`. The
  stored state is handed over when it changed (`SetStoredState`), the session
  reference every time it is reported (a reset deleted it, also when it stays
  the same).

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

Messages sent while the agent is busy wait in `s.queue`, and so does a human reply to the agent's
last message (`POST /handoff/reply`), which goes out the same way. The queue has its
own lock so reads don't wait on the server lock; mutations also hold `s.mu`. Every 500 ms, a loop
checks whether the first message can be delivered. A continuation or retry that is due goes out
first (`beforeQueue`).

`turnGateLocked` (`turngate.go`) decides whether a turn may start, for every caller, by asking the
agent's supervisor (`native.Supervisor.Gate`, below), which sees every replacement of the agent,
whoever made it, and the holds the update modules register with it (`registerHolds`: an update that restarts
Tendyard, an update that waits for the agent). Nothing starts while Tendyard stops, restarts for an
update or replaces the agent, an agent that exited and starts again included: `POST /message`
queues the message, the human-reply protocol offers nothing, and a restart is refused (but one
takes the place of the conversation's own start of an agent that exited). While an update waits for
the agent, a continuation, a retry and the queued messages wait too; a message the user sends goes
to the agent. The head of the queue also waits until the agent is idle and no usage limit stop or
failed turn holds the queue.

Rejected messages get up to 5 attempts. Messages that might be delivered twice are dropped
immediately: a write without confirmation (`native.ErrUnconfirmed`, caused by timeout,
cancellation or agent exit). Stdin writes end with the call's context, so an agent that stops
reading can't hold `s.mu`.

Messages can also steer or interrupt a running turn. Queue changes reach the emitter as
`queue_update` events outside the queue lock, with versions to discard late reports of older changes.
The queue is persisted with the conversation, on every change (`storeQueue`, from the queue's
`onChange`): a message that went out or was deleted isn't sent again after a crash.

<a id="persistence"></a>

## Stored state restores conversations and hub records after restarts

`lib/statedb` stores conversations in SQLite using the pure-Go `modernc.org/sqlite`, which supports
`CGO_ENABLED=0` builds. The emitter sends it every change.

- The tables are `messages`, `rich_messages`, `session_events`, `requests`,
  `queue`, `tasks` (each as the server encoded it, by the ID of the message
  that started it), and `meta`, which holds the agent type, transport and working
  directory, the epoch and seq, the session reference and name, the
  conversation's stored state (`conversation_state`, below), the webhook settings
  changed through the API (with a fingerprint of the startup flags, which win
  when they change) and when a
  client last showed the conversation (`seen_at`), and which Tendyard may
  write the file and last did (below).
- Writes are queued and flushed every 200 ms in a transaction, so streaming
  never waits for the disk. A clean shutdown marks the file clean; after a
  crash the conversation gets a new epoch and clients load it again in full.
- A batch that fails to commit is put back before the writes queued since, merged with them by
  key, and tried again after 50 ms, doubling up to 30 s (`write.go`). `Flush` (SIGUSR1, the history
  reads) tries at once and returns the error. After four failures in a row `OnWriteError` is called
  once, and `OnWriteRecovered` when a write goes through again; `restoreState` turns them into
  warnings in the chat. A kept write holds its row encoded (a message or rich message is encoded when
  first tried, and the retries reuse it). Kept writes over 64 MiB (`maxKeptBytes`: their rows plus
  256 bytes each; keyed writes replace each other, so these are rows changed since the outage began)
  are dropped: an error wrapping `ErrChangesDropped`, reported and returned by `Close`. `Close` tries a failing final write three
  times and waits at most 10 s for it; changes it couldn't write keep the file from being marked
  clean, so the next start gives the conversation a new epoch.
- `LoadRecent` loads the messages and tasks, and the rich messages and
  timeline events of the latest tasks only (`Snapshot.Window`, with
  `RichBase`). The rich messages are in the order of their tasks by
  position and the events in the order of their times by ID, so
  `history.go` finds a task's first ones by a binary search that reads one
  row's `task_id` or `time` at a time (`json_extract`), without a schema
  change. `RichMessagesOf` and `SessionEventsOf` read a page, and
  `EachSessionEvent` and `EachEarlier` go through the rows 500 at a time,
  so the writes, which wait for the database's one connection, go on in
  between. They serve the timeline export and the upload pruning, which
  reads the earlier rich messages and events outside the server's lock.
- The file is opened in exclusive locking mode with WAL, so no second
  Tendyard can use it, and is created with mode 0600.
- On startup the server restores the conversation, the queue and the session
  reference, which the conversation passes to the factory so the agent
  resumes its own session. Requests that were open come back expired.
- Unreadable rows are logged and skipped so the server can start. Numbered
  migrations update the schema; `PRAGMA user_version` records its version.
- Each migration names the oldest schema that may write the file once it
  ran. One that only adds a table or a column keeps the value before it, so
  an older Tendyard goes on with a file a newer one migrated and leaves its
  schema as it is. One that changes what an older Tendyard writes raises it
  and records it in `meta` (`min_writer_schema`, with the release that
  brought it); an older Tendyard then refuses the file and names the
  version it needs. `meta` also records the instance that last closed the
  file (`writer_version`).
- `conversation_state` holds the settings chosen for the session, a usage
  limit stop and a retry wait as one JSON object,
  `{"version": 2, "settings": {...}, "limit_stop": {...}, "retry_wait": {...}}`;
  a reset keeps it. A field added to it keeps the version, which an older
  Tendyard reads as far as it knows; one that would mislead it raises the
  version. Version 2 carries the provider/model pair together because restoring only the model can
  select it on the wrong endpoint. A
  Tendyard that finds a higher version starts without stored state, and preserves the unknown envelope
  through later status changes and a clean close instead of replacing it with defaults.
- What an older Tendyard doesn't know, its resets and truncations don't
  clear. A restored task whose message is gone or is another one now is
  dropped, as is one whose message row couldn't be read.
- Uploads go to `<state-db>.uploads`, kept with the file (without a state
  database, to a temporary directory removed on stop). On start, every hour
  and after a restart or a switch of sessions cleared the conversation,
  `upload_prune.go` removes the checksum directories that nothing in the
  conversation refers to (messages, rich messages, timeline, requests,
  queue: any run of hex digits holding the checksum counts, which covers
  paths, `/uploads` URLs and JSON) and that are more than 7 days old, both
  by modification time and since this server last stored them. The 7 days
  cover a browser's drafts, whose attachments aren't in the conversation
  yet. Only a
  real directory named by a checksum and holding regular files is removed,
  through `os.Root`; symlinks and anything else are left alone. A prune that
  removed something logs the count and bytes at Info.

The hub keeps its state in one SQLite database next to `--state`, named after it (`DatabasePath`:
`hub.db` for the default `instances.json`, `<name>.db` for `<name>.json`; `lib/hubdb`;
`lib/hub/storage.go` opens it). Each part of the hub (the store, the activity, the
delivery IDs, push, the dispatch's state) keeps its state in memory, marks what changed, and
implements `hubdb.Part`: a background flusher writes every marked part in one transaction within
the shortest delay any of them asked for (a second), so changes made together commit together; a
part whose transaction failed writes it again a second later. `Update` writes at once, for a change
answered only once it is kept (the providers, a new push key, the GitHub App). `Close` writes what is
left. The store writes only the instances that changed, as rows (`instances`: the record as JSON,
its stopped flag, activity key, confirmed URL and when its ongoing span started) and each span of
work as a row of its own (`work_spans`), inserted once when it ends and deleted when older than the
7 days kept. The hub's settings (`"favorites"`, `hubSettings`, changed through `store.updateSettings`)
are a document. The delivery IDs of the webhook events it took are rows (`deliveries`), each until
its signature no longer holds, so a copy replayed after a restart is refused too; they expire by
time, not by count. Schema versions are `PRAGMA user_version` migrations; a database of a newer hub
stops the hub. One hub opens the database at a time (`locking_mode=EXCLUSIVE`, `ErrInUse`).

Hubs before 5.17 kept JSON files instead, which 5.17 to 5.24 imported on their first start. A hub
without a database yet refuses to start next to one of them (`checkLegacyFiles`), and next to the
`hub.db` of a 5.17 hub with another `--state` that left a `<name>.json.pre-sqlite`, rather than start
empty ([Storage, backup and downgrade](hub.md#storage-backup-and-downgrade)).

Push keeps a document in the database (`push_store.go`): the VAPID private key, made and
written when the hub first starts so a browser's subscription outlives a restart, the devices, and
the IDs of those removed from the settings (`revoked`, the last 200), written by a `hubdb.DocumentWriter`
within a second of a change and on `Close`, so a push's answer costs no write of its own. A device is a subscription with its label, its settings
(`PushPrefs`, `push_prefs.go`), when its push service last took a push or refused one, and
`expires_at`. A page renews it on each load (`PUT /api/push/subscription`), and with the session
cookie it ends with that session (issued + 30 days). `token_id`, an HMAC of the hub token, makes a
hub started with another token forget it.
Removing a device from the settings (`revoke`) makes its page's renewals 410 until that page turns
push on again (`enable`), and its page then turns push off; signing out with the endpoint
(`DELETE /api/session`) removes the device on the hub, whatever the browser's own unsubscribe does.
Past 50 devices, a new one replaces those whose session ended, then the oldest. The API names a device by the first 8 bytes of its
endpoint's SHA-256, so the endpoint, which lets whoever holds it push, never leaves the hub.

The notifiers are in `push_notify.go`. One subscribes to the store like a browser's stream and
remembers, per instance, what it waits for (`instanceapi.AttentionKey`) and its latest task. The
first time it sees an instance it only records that. A new attention, or the task it saw running
ending without one, arms a timer of 5 seconds (`pushDelay`, on the hub's clock); when it fires, the
instance is pushed only if that still holds: needing you for the same thing and not muted, or the
same task ended and unread. The other follows the dispatch (`Subscribe`, `Board`) and pushes a job
whose pull request appears, or that turns `failed` or `done`, at once. Each device that wants the
push (`PushPrefs.wants`: its kind, the agent's group or pin, counting only the groups agents are in
now, its quiet hours in its time zone) gets
the payload (`{"kind", "title", "body", "id", "issue", "tag", "badge"}`, `badge` the number of
agents that need you then) encrypted for it, with a `Topic` per instance or issue so a push service still
holding an older one replaces it, and a VAPID token per push service kept until an hour before it
expires; one whose push service answers 404 or 410 is removed. The pushes go out in the background
through the pusher (`goSendAll`), which `Run` waits for (`stop`) before it returns. The page's
service worker (`chat/public/hub/sw.js`) sets the app icon's badge, and shows the push unless a
window of the hub's page is focused (Safari always shows it, since it ends a subscription whose
pushes show nothing). A click focuses a window of the hub's page, which opens the agent or the
issue (`usePush`), or, with none open, opens the page at `#<id>` or `?issue=<key>`. The page sets
the badge itself while it is open.

The activity (`lib/hub/activity`: `activity.go`, `activity_db.go`) is rows in the database, written with the other
parts and only the rows that changed: up to a year of hours (`activity_hours`), each keyed by its
start in Unix seconds. Work goes in as each span ends, split across the
hours it covers, and the activity keeps where it counted each instance up to (`counted`), so a span
is never added twice: not by the backfill from the instances' spans at startup, nor by a request
that adds the spans going on. A scope's spend stays apart (`recent`) while summaries may still list
its hours (48 hours), and is set rather than added; past that, it folds into the hours' totals. An
`activity.json` that doesn't parse, or of another version, isn't imported, and a new activity starts:
it holds statistics, not what the hub needs to run.

Beside the hours, the activity keeps a breakdown by UTC day (`activity_by.go`, `activity_by` rows,
since `by_since`): rows of work seconds, USD and a count under `agent/<type>`, `project/<name>`
and `dispatch/issues`, `dispatch/pull_requests`, `dispatch/merged`. Work goes in with the totals'
(`AddWork` takes the instance's `activity.Who`, which `followActivity` hands it from the store's `changeWork`); a scope's spend goes in when it folds, to the agent
and project of the instance that last set its hours (`scopes`, kept while the scope is
in `recent`). `Activity.CountIssues` follows the dispatch's board as `notifyIssues` does and counts each
job round once (`countJobs`): the activity keeps where each job stood when it last counted it
(`activity_jobs`), and a count and that mark commit in the same transaction, so a hub killed at any
moment counts each round once, from where the database has it; on the first start of a database
the jobs only set where they stand. The breakdown keeps at most 500 keys (`maxActivityKeys`; the agents' and the
dispatch's always) and the hours' year. `GET /api/wrapped` (`wrapped.go`) counts the year's days
with `activity.totals`, as `GET /api/activity` does, sums the breakdown over them (a UTC day counts
in the local day of its noon), and leaves the rest to `summarizeYear`, a pure function.

Each document of the hub's database has the version of its kind in the `documents` table, which
`hubdb.LoadDocument` checks: one of another version, or one that doesn't parse, stops the hub
(`settings`, `push`, `providers`), but for `openrouter`, a cache ignored until the next refresh
replaces it. The dispatch reads its own (`dispatch`, whose JSON `version` `decodeState` checks, and
`github_app`), and doesn't start on one it can't read either. The launcher's `jobs.json` is
read the same way (`loadStore` in `lib/host/jobs.go`: a damaged file, or one of another version,
stops the launcher) and written whole through `lib/atomicfile`.

The provider ledger (`lib/providerlog`) is `provider-ledger.jsonl` beside the config file
(`~/.agentapi/provider-ledger.jsonl` by default), mode 0600, shared by every instance of the user on
the machine. Each line is an entry,
`{"at": "<RFC 3339>", "agent": "claude", "session": "<the agent's session ID>", "provider": "<ID or default>"}`,
appended with `O_APPEND` in one write. A Tendyard instance drops the entries older than 90 days at its first
append, then at most once a day, rewriting the file through `atomicfile` only when one is that old;
appends and the rewrite take `provider-ledger.jsonl.lock` (`lib/filelock`) in turn, so none is lost
to it. A reader reads only what was appended since it last read, and reads the file again from the
start when it shrank or the line where it stopped is gone (a rewrite). A call whose session's entry
was dropped counts as the agent's own; each start of the agent records a new entry, so only a
session that ran on a provider for 90 days without a restart or switch loses its entry.

SIGUSR1 flushes the state database.

<a id="restarts-and-updates"></a>

## Restarts validate the replacement before handing work over

- `DELETE /messages` clears the conversation, requests and queue and restarts
  the agent; before the new agent starts, Tendyard runs `claude update`,
  `codex update`, `pi update --self` or `agy update` (`agentSpec.update` in
  `cmd/server/agents.go`, only for the CLI itself, not a wrapper), for up to
  3 minutes, in its own process group, and under a lock in the user's cache
  directory (`~/.cache/agentapi/codex-update.lock` on Linux), so the Tendyard
  instances that run one CLI update it one at a time. The agent is closed and
  `Restart` starts a new session; the CLI's `--version` is read again.
- One owner replaces the agent: the lifecycle's transition function
  (`lib/native/machine.go`), with the conversation's supervisor
  (`native.Supervisor`, `lib/native/supervisor.go`) keeping the record of
  each replacement; the conversation's lock guards both. Every replacement
  begins through them: the
  server's (a restart, opening another session, a switch of providers, an
  update of the agent's CLI) and the conversation's own (an agent that
  exited started again, the recovery after a failed switch of providers, a
  login check that starts a new agent). The server's refuse each other
  with 409 and take the place of one the conversation makes by itself;
  each counts once, with a generation that only grows, and goes to the
  `Observer` as `replacing`, then `done` (the new agent accepts turns or
  waits for a login) or `failed`. `Launches` counts the agents whose start
  began.
- A replacement the server makes has two steps. `BeginRestart`,
  `BeginSwitch`, `BeginRelaunch` and `BeginProviderSwitch` begin it with the
  supervisor and retire the agent under `s.mu`, and its events are ignored
  from then on. While a turn runs or the context is compacted, `BeginSwitch`
  refuses with `ErrTurnActive` and changes nothing. `Replacement.Run` then
  closes the old agent, updates the CLI and starts the new one without
  `s.mu` (`runReplacementLocked`); one that fails or panics before the new
  agent's start began is `failed`, and its old agent is closed. Meanwhile the supervisor holds the
  queue, and other replacements and the human-reply protocol get 409 or
  nothing. Requests that don't take `s.mu` (`/status`, `/handoff`,
  `/queue`) answer. Stop cancels a restart under way. A resumed session's
  history is read before `s.mu` is taken.
- An agent that exits is started again by its conversation (see
  [Native adapters translate each agent protocol into shared events](#the-native-transport)), without `s.mu`: one
  replacement from the exit until an agent runs again, however many starts
  it takes, so messages wait in the queue meanwhile. After the last failed
  attempt the server goes on serving, with the lifecycle `failed`, until a
  restart or a switch starts an agent.
- Tendyard itself restarts in place on SIGUSR2 (see
  [Startup wires the agent and server; shutdown closes their resources](#startup-and-shutdown)), into the binary an update
  put where it was started from. With `--state-db` the conversation is
  restored and the agent resumes its session; without it the agent
  resumes its session (`AGENTAPI_RESUME_SESSION`), and the conversation is
  read back from the session's log. `agentapi restart [port…|--all]`
  (`cmd/restart`) reads the registry (the invoking user's, also under
  `sudo`: `SUDO_USER`'s home) and keeps the entries of this machine that
  restart in place and whose process is the user's and runs
  `agentapi server` (`/proc/<pid>`, `ps` elsewhere). It signals them one at
  a time, the one it runs under last, and waits until each registers again
  with a new server ID and answers `GET /status` on its port. One whose
  new binary failed the checks before the stop (`--version`, `--validate`)
  still runs as before, which the command reports once `--timeout` passes;
  its log says why. `agentapi update --restart` does that for the
  Tendyard instances that run the binary it replaced.
  The hub doesn't restart in place; its service manager restarts it.
- With `--allow-update`, `POST /update` (`update.go`) updates Tendyard to the
  latest release and restarts it in place. A goroutine bound to the server's
  life drives it. `checking` looks up the release and runs the program on
  disk with `--version`. `downloading` installs the release in the
  program's place (`lib/selfupdate`), unless the program on disk is that
  new already because another Tendyard that shares it updated it.
  `waiting` holds the queue, and continuations and retries that fall due,
  until the agent has no turn, compaction or open request
  (`native.Conversation.Busy`; an agent that exited has none) and no
  replacement runs. The wait (`idleWaiter` in `idle_restart.go`, which the
  update of the agent's CLI shares) checks again at each status change, at
  each change of a replacement (`Supervisor.Changes`: one may end without a
  status change), when hurried with `"now"`, and every second. `restarting` begins
  under `s.mu`: from then on messages wait in the queue, no agent restart
  begins and the human-reply protocol offers nothing. It calls the restart
  SIGUSR2 uses. `"now"` skips the wait, and `DELETE /update` cancels the
  update until it restarts. A failure, a failed restart check included (a
  new release that wouldn't start with these settings or this state DB),
  leaves the state `failed` with the error, and the server serving. Every
  step changes the summary's `update`, so `summary_update` carries it to a
  hub. The program's path is resolved
  again on each request, and once a minute for `blocked`, so a symlink set
  up meanwhile counts at once.
- With `--allow-update` too, `POST /agent/update` (`agent_update.go`)
  updates the agent's CLI and restarts the agent on its session. The
  server's `agentCLI` keeps `agent_cli`: the version, read from the CLI's
  `--version` at start, after an update and after a restart that updated it
  (`httpapi.AgentCLIConfig.Version`, one run at a time, 10 s), and the update,
  published with `SetAgentCLI`, which sends `status_change` and changes the
  summary. A goroutine bound to the server's life runs the CLI's update
  command (`AgentCLIConfig.Update`: `agentUpdate` in `cmd/server`, the same
  command and lock as the restart's), reads the version, and ends `done`
  without a restart when it didn't change. `waiting` holds the queue, as the
  update of Tendyard does and with the same wait, until the agent isn't
  `Busy` and no replacement runs; `"now"` skips the wait. `restarting`
  retires the agent with `native.Conversation.BeginRelaunch` (the
  conversation stays, and the new agent resumes its session, as one started
  again after an exit) and runs `runReplacementLocked` with
  `Replacement.Start` alone, so the CLI isn't updated twice. An agent
  launched after the CLI was installed (`Supervisor.Launches`), by whichever
  replacement, runs the new CLI already: the update ends `done` without
  restarting it again.
  `DELETE /agent/update` cancels only while `waiting`.
- `/status` reports the lifecycle: `starting`, `ready`, `running`,
  `restarting`, `exited` or `failed`. `EmitStatus` derives the first three
  from the conversation's status; the server sets the others
  (`SetLifecycle`) from the supervisor's events (`nativeObserver.Replacement`:
  `restarting` while a replacement runs, `failed` when it failed), which the
  status doesn't replace (the old agent may still report while it restarts)
  until `ReleaseLifecycle`, when the replacement is done.

<a id="the-shell-terminal"></a>

## The server owns a shared shell alongside the agent

`lib/shellterm` runs one login shell in a pseudo-terminal (`creack/pty`) in the agent's working
directory, with the agent's environment minus Tendyard's own variables. It starts when the first
client subscribes and keeps running after all clients disconnect. Its output goes to a 256 KiB
scrollback, trimmed at a line start, and to each watcher's buffer. The scrollback is a ring, so adding
output takes time in proportion to the output, not to the scrollback. A watcher that falls 512 chunks
behind is dropped and reconnects for the scrollback. `GET /terminal` streams base64-encoded `output`
and `exit` events. `POST /terminal/input` sends input, one request at a time; when a program
doesn't read it and the terminal's buffers are full, the request waits 10 seconds, then gives up
with 503 (also when the client leaves). `/terminal/resize` changes the
dimensions; the most recent resize applies. `GET /terminal/ws` (`terminal_ws.go`, a chi route,
since huma serves no WebSockets, with `github.com/coder/websocket`) carries all three on one
connection as JSON messages, for clients behind a proxy that makes every request slow. It reads
the same watcher channel as the stream, so a slow socket never holds up the shell; a reader
goroutine types the input in order, and the server pings every 25 seconds. The chat
(`lib/terminal-connection.ts`) uses the socket and falls back to the stream and requests when the
socket closes before its first message. Closing hangs up the terminal and kills the shell's
process group after 2 seconds.

<a id="files"></a>

## File endpoints read the workspace through bounded operations

`GET /files/content` and `GET /files/diff` serve the chat's file viewer. When a path isn't there,
the viewer asks `GET /files/find` for the files below the working directory whose path ends with it,
ignoring case. The search walks breadth-first, leaves out hidden directories, dependencies and Go's
module cache unless the path goes into them, and stops after 50,000 entries or 2 seconds. Paths
resolve inside the agent's working directory, with symlinks followed and checked, or by absolute path
inside the machine's temporary directory (`TempDirs`: `os.TempDir` and, on Unix, `/tmp`), where
agents write scratch files; a file there is opened inside that directory (`os.Root`), so a symlink
can't lead out. Only regular files are read, up to 1 MiB. The diff runs git read-only in the repository (`rev-parse`, `ls-files`,
`cat-file`, with fsmonitor off) and compares copies of the committed and current file with
`git diff --no-index` in a temporary directory, without the user's or the system's git
configuration, so repository-configured programs are not executed.

`GET /git/changes` and `POST /git/draft` (`lib/gitdraft`) follow the same rule for the whole
repository. Git only lists trees and the index (`ls-tree`, `ls-files --stage --debug`,
`ls-files --others`), prints objects (`cat-file --batch`, no filters) and reads refs and commits
(`rev-parse`, `symbolic-ref`, `merge-base`, `log` without signatures), with fsmonitor off, lazy
fetches and every transport refused (`GIT_NO_LAZY_FETCH`, `GIT_ALLOW_PROTOCOL`). Tendyard compares
the index with the working tree itself: the index's stat data (size and mtime, unless the file
changed when the index was written, "racily clean"), else a hash of the file's bytes as git hashes a
blob. A file a filter changes (Git LFS, line endings) therefore shows as modified once its stat data
changed. A draft's patch is made from copies of both sides in a temporary directory, as the file
viewer's diff is: at most 300 files, 1 MiB per side and 32 MiB in all, then cut to 200,000 bytes
shared fairly across the files on line boundaries (`TruncateDiff`), so one large generated file
can't crowd out the rest. `Drafter` runs one draft at a time, for at most 90 seconds, with the
agent's CLI as `cmd/server` names it (`gitDraftAgent`: the program the adapter runs), the prompt on
stdin and `procenv.ForAgent`'s environment; see
[Security](security.md#drafts-run-the-agents-cli).

Previews use the same roots. `GET /files/preview` (`lib/htmlpreview`) returns an
HTML file with the stylesheets, scripts, images, fonts and media it references by relative path
embedded as data URLs: only files whose extension matches their resource type (a stylesheet must be
`.css`, a script `.js`), none in a hidden directory or outside the file's root, up to 4 MiB
each and 16 MiB in all. Each file is read once, however often stylesheets import it; once the
16 MiB are spent nothing more is read, and a request that ends stops the work. The chat shows the
page in an iframe sandboxed with `allow-scripts` but without `allow-same-origin`, which loads
`preview-frame.html` (`chat/public/`) and writes the page the chat posts it into itself: a
`srcdoc` would inherit the chat's Content-Security-Policy, which runs no inline script but the
chat's own, while the server sends this page a policy of its own (`previewCSP` in
`lib/httpmw/csp.go`, the same as the page's `PREVIEW_CSP` meta). The page has no
origin, so its scripts can't read the chat, send its
session cookie or call the API with it, and nothing it refers to is loaded from Tendyard (which a
proxy's cookie wouldn't reach either). `GET /files/image` serves raster images judged by content, as
`GET /uploads` does, and SVG judged by extension, which `GET /uploads` never serves; both send
`nosniff` and a sandboxing Content-Security-Policy. `GET /files/pdf` serves only a regular file with
`%PDF-` in its first KiB, up to 50 MiB (else 413), as `application/pdf` with the same headers;
`http.ServeContent` answers ranges. The chat draws it with pdf.js, whose worker the bundler emits as
a chunk of the chat, so the chat's policy (`worker-src 'self'`) needs nothing more; pdf.js runs
without WebAssembly, so the policy has no `'wasm-unsafe-eval'`.

Uploads are stored as `<checksum>/<name>` (`upload_store.go`), the checksum being the first 8 bytes
of the content's SHA-256, so a path never changes; unused ones are removed after 7 days
([Stored state restores conversations and hub records after restarts](#persistence)).

<a id="security-model"></a>

## Access controls protect the same capabilities the agent has

- There are no separate user accounts or roles. A client that passes the
  host and origin checks, and token authentication when enabled, has the
  agent's capabilities: agents start in the bypass permission mode,
  and the shell terminal runs commands.
- `--api-token`: compared in constant time. Browsers sign in with
  `POST /auth/session`, which sets an HttpOnly, SameSite=Strict cookie holding
  an HMAC of the token rather than the token, so changing the token signs
  every browser out. The static chat files and `/auth/session` skip the
  token check; signing in checks the token itself.
- `--bind` limits who can connect, `--allowed-hosts` which `Host` headers are
  accepted (`localhost` and any IP address by default, to prevent DNS rebinding), and `--allowed-origins` which origins may call the API from a
  browser. A request that changes something (not GET, HEAD or OPTIONS) from
  a page of another origin is refused unless that origin is listed; `*`
  trusts none (`lib/httpmw/crossorigin.go`: net/http's
  `CrossOriginProtection`, and the listed origins that hold a `*`). A
  WebSocket upgrade is checked the same way, on the server and on the hub,
  whose session cookie is only SameSite=Lax.
- The server, the hub and the launcher give a client 10 seconds to send a
  request's headers and close a keep-alive connection after 2 idle minutes.
  Nothing limits how long an answer takes to write, as the event streams stay
  open. The hub's routes signed with its secret instead of a session (`/hooks`,
  `POST /api/providers/sync`, a launcher's token request) also get 10 seconds
  for the body (`boundBodyRead`).
- Uploads go to a private directory, and only images are served back. Files
  outside the working directory and the temporary directory (`/tmp`,
  `$TMPDIR`, by absolute path) can't be opened.
- The webhook sends its configured events, the conversation included, to
  its URL, which `PUT /webhook` can change; its HMAC secret is write-only.
- Updates through the API are off unless `--allow-update` (or
  `allow-update: true` in the config file) turns them on. They install only
  the latest official release of k1dav-c/agentapi for the platform, from
  GitHub: the download must match the release's `checksums.txt` and run as
  that version, and a request can't name a version or a URL. Tendyard never
  runs `sudo`. It replaces only a program whose directory its user can write
  to, and otherwise reports the one-time fix (`blocked`). `POST /update`
  changes something, so a page of another origin can't send it, and it needs
  the token like every endpoint.
- The hub (`lib/hub`) holds the instances' API tokens and sends them only to
  instance URLs from events signed with its secret (HMAC of the timestamp and
  body, at most 10 minutes old, each delivery once) or added by someone signed
  in. Its proxy forwards only to an instance it is connected to (it reads
  that instance's summary at its URL), so not while it connects, nor where
  another Tendyard (another instance ID in the summary) answers. An event
  must name its run (`server_id`), and moves only an instance whose URL is
  dead to the hub (it failed there past the connect grace, or another
  Tendyard answers there), never one it is connected or connecting to, or
  one added by hand; a moved instance leaves its own token behind. The file
  keeps the URL where the hub last read each summary, which a restarted hub
  follows first. Every joined machine has the same secret, so any of them
  can still point a new instance ID, or one whose address stopped answering,
  at an address of its own and get `--instance-token`; a key per machine
  would close that. A job's Tendyard takes its launcher's token instead
  (`instance.token`, in the launcher's `host.*` events, which its launcher
  token pins), which the hub sends only to an instance whose ID is a job's
  and whose URL is at the address of that job's machine's launcher.
- The dispatch (`lib/dispatch`) takes a job's `task.*` events only from its
  current run's Tendyard process (`server_id`) as the hub reads it: the hub
  passes the URL where it reads that instance's summary as that run
  (`taskInstanceURL`), and `TaskEvent` checks that this URL is on an address of
  the launcher URL of the run's machine, which the launcher's pinned token vouches
  for (`sameMachine`). A machine that announces a job's instance ID at its own
  address can't move or charge the job; one that copies the instance's ID and
  run still can, since the shared secret signs every event. The hub calls a
  launcher only at an http or https URL without credentials, on an address
  `checkLauncherAddr` allows (not loopback without `--allow-loopback-launchers`,
  link-local or unspecified), checked in `HostEvent` and, after a name is
  resolved, at every connection (the dialer's `Control` in
  `newLauncherClient`, which uses no proxy and follows no redirect,
  `launcher.go`). LAN addresses stay allowed, so a machine with the secret
  can still point the hub's launcher calls at another machine there. The
  instances get the same checks (`lib/hub/instance_url.go`): `receiveWebhook`
  refuses (400) a URL that isn't http or https, has credentials, a query or a
  fragment, or names an address `netguard` never allows, and keeps one on
  loopback without `--allow-loopback-instances`, which `follow` then shows
  unreachable at once with the flag in its error; `readSummaries`,
  `fetchSummary` and the proxy check the URL before every request
  (`checkInstanceURL`), and the default client (`newInstanceClient`) checks
  every connection but those to the environment's proxy, and follows no
  redirect.

  A push endpoint is a URL a signed-in page gives the hub to POST to, so the
  hub takes only those of the browsers' push services (`checkPushService`:
  `pushServiceHosts`, `*.googleapis.com`, `*.push.apple.com`,
  `*.push.services.mozilla.com`, `*.notify.windows.com`, and
  `--push-service-hosts`), when a page subscribes and again before each push,
  and its push client follows no redirect (`newPushClient`).

  Browsers sign in with the hub token for an HttpOnly, SameSite=Lax cookie
  that holds its issue time, signed with the token and the sessions' epoch,
  which the hub refuses after 30 days. `POST /api/session/revoke-all`
  (`session_epoch.go`) moves the epoch on, kept in the database's meta
  `session_epoch`, so every cookie stops working without a new token; the
  requests those cookies keep open end with it (`requireSession` ties them to
  the epoch's context), and the push devices their sessions renewed go
  (`pushStore.endSessions`). Wrong tokens, at sign-in and as bearer tokens
  (`authorize` in `session.go`, which every route that takes one goes
  through: `requireSession`, `GET /api/session` and `POST /api/dispatch`,
  where the dispatch token is right too), count per connection address
  (an IPv6 one's /64) in `signin_limit.go`: 10 in 10 minutes refuse the
  address (429, `Retry-After`) until the oldest leaves the window, at most
  4,096 addresses kept. The proxy drops their cookies and `Authorization`, `Origin`,
  `Referer` and `Sec-Fetch-*` headers and the instances' `Set-Cookie`, so
  neither side's credentials reach the other. The hub refuses requests that
  change something from pages of other origins, as Tendyard does, and with
  `--allowed-hosts` answers browsers only by those names and by address. The
  proxy marks every answer `Content-Security-Policy: sandbox`, so nothing an
  instance serves runs as a page of the hub's, and refuses changes to an
  instance's webhook, which names where the hub sends its token. A signed-in
  browser gets the secret, for joining a machine (`GET /api/join`), only from
  a hub with a token; the startup log never has it.
- Model providers' keys are in the config file, which Tendyard warns about when others can read
  it, and in the hub's database (`hub.db`, 0600). The hub's API never answers a key (`has_key`
  says whether there is one); `POST /api/providers/sync` answers them, to a request signed with
  the hub's secret, sealed with AES-256-GCM under a key derived from the secret (HKDF-SHA256), so
  they don't cross plain HTTP in the clear. Every machine with the secret gets every key. An
  agent never gets one: it calls the providers with a token of the process, through the provider
  proxy on `127.0.0.1`, which adds the key. A process of the same user can read that token in the
  agent's environment and call the providers through the proxy while Tendyard runs, but not see
  a key.
- Agents don't inherit the variables (one of them a
  secret) that a parent agent session sets for the commands it runs, nor
  Tendyard's secrets: its API token, the webhook and hub secrets and tokens
  (`lib/procenv`).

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
| Tendyard's secrets: `AGENTAPI_*_TOKEN` and `AGENTAPI_*_SECRET` (`AGENTAPI_API_TOKEN`, `AGENTAPI_WEBHOOK_SECRET`, `AGENTAPI_HUB_SECRET`, `AGENTAPI_HUB_TOKEN`, `AGENTAPI_HUB_INSTANCE_TOKEN`, `AGENTAPI_GENERATED_API_TOKEN`) |

Configuration such as `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `PI_CODING_AGENT_DIR`,
and `ANTHROPIC_*` is preserved. After filtering, the Claude Code adapter
sets `CLAUDE_CODE_ENTRYPOINT=sdk-cli` and `CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1`
again, with the values its protocol relies on. The shared shell also removes
Tendyard's own `AGENTAPI_*` variables.

<a id="the-chat-ui"></a>

## The embedded chat reads the same HTTP API as other clients

`chat/` is a Next.js 15 and React 19 app, built with bun as a static export. `make embed` copies the
build into `lib/httpmw/chat/`, which `fileserver.go` embeds with `go:embed`. The build uses a
placeholder base path that the server rewrites to `--chat-base-path` (default `/chat`). Every
answer carries a Content-Security-Policy (`csp.go`): each page's lists the SHA-256 hashes of its
inline scripts, worked out at startup from the pages as served, after the base path and the
program's version are filled in (the inline scripts hold both, so a hash made at build time would
match one base path and version only), and
lets the origins of `--allowed-origins` frame it; see [Security](security.md#a-content-security-policy-limits-what-the-chat-and-hub-pages-run). The UI also
runs as a standalone development server (`bun run dev`, with `?url=<server>`), and `/chat/embed` is
a variant for embedding in other pages (`hub=1`: in the hub's frame it draws the hub's bar for the
instance, from what the hub sends it in window messages, `lib/hub-frame-messages.ts`; see
[the frame protocol](#frame-protocol)). The hub keeps the frames of the last agents opened (4, 2 on a phone;
`components/hub/hub-frames.tsx`, `lib/hub-frames.ts`), hidden and inert, in a DOM order that never
changes, since a browser reloads a moved frame. It sends each kept frame `shown`, so a hidden chat
neither marks its tasks seen nor alerts (`components/hub/frame-shown.ts`), and takes the user's
requests (`back`, `open`, …) only from the frame shown. A hidden chat also suspends after 3 s
(`lib/chat-activity.ts`, `components/use-chat-activity.ts`), as one in a background tab does after
30 s: it closes its `/events` stream (`ChatStream.suspend`, `EventSourceConnection.suspend`) and the
terminal's socket or stream, and stops its polls (cost, the agent's CLI, Lineage, an older server's
queue), so the frames all on the hub's origin don't take the browser's six HTTP/1.1 connections to
it. Shown again, it resumes from its `since=`/`epoch=` without a notice. The hub's list, badges and
alerts come from its own `/api/events`, not from the frames. A suspended chat the hub shows (its tab
in the background) alerts from the instance's state the hub forwards in its `instance` messages
(`components/hub/frame-state.ts`, `alertForHubTransition`: a turn that ended leaves the instance
`unread`, however short); the live stream drives the alerts otherwise, so each change alerts once.
A suspended chat on its own reads `GET /status` every 15 s (`use-suspended-status.ts`) and raises
a turn that started and ended between two reads from the status's `turn` count (`missedFinish`,
`lib/alert-bus.ts`).

`/chat/hub/` is the hub's page (`components/hub-view.tsx`, its parts and hooks in `components/hub/`, the rows' shared
props in `HubListContext`; its logic in `lib/hub.ts`, the instance, its state and the stream's
events, and beside it `lib/hub-groups.ts`, `hub-machines.ts`, `hub-filter.ts`, `hub-format.ts`,
`hub-spend.ts`, `hub-work.ts`, `hub-version.ts` and `hub-order.ts`; the changes it makes through
`lib/hub-api.ts`; what the browser keeps through `lib/hub-settings.ts`; push through
`lib/hub-push.ts` (the hub's side) and `lib/hub-push-browser.ts` (the browser's), and the
alerts, the bell's menu among them, through `components/hub/use-hub-alerts.ts`
(`alerts-menu.tsx`, `use-push.ts`, `push-settings.tsx`), with the service worker, the web app manifest
and its icons in `public/hub/`, drawn by `scripts/hub-icons.mjs`), which `agentapi hub serve`
serves with the same build. Each agent opened, and the Issues page, is a page of its own in the
browser's history (`lib/hub-route.ts`, `useHubRoute`). Its Issues page
(`components/hub/issues/`: the view, its cards, the detail with its status and the runs' timeline,
the assign menu; `use-dispatch.ts` reads the issues and acts) works on the board model of
`lib/hub-issues.ts` (the cards by section, the suggested agent and machine, the timeline), with the
dispatch's calls in `lib/hub-dispatch.ts`, which checks each answer as it comes. The hub's GitHub
App is read once for Issues and the settings' GitHub tab (`lib/hub-github-store.ts`,
`useHubGitHub`), and again whenever the page shows again. The settings' Providers tab
(`components/hub/providers-settings.tsx`, its data in `use-providers.ts`, the editor and its
connection check in `provider-editor.tsx`, its logic in `lib/hub-providers.ts`) edits the model
providers, whose list it shares with the overview's Providers card (`lib/hub-providers-store.ts`,
`useHubProviders`), and `components/hub/provider-prices.tsx` shows and picks their models' prices. The machines and jobs come with the stream's
`dispatch` event, which also feeds the badge on the Issues button and the list rows' issue chips
(`HubListContext.jobs`); an action's answer shows on the board until the stream has the
job as new.

The hub's API isn't huma's: its wire types are generated, `make gen`
writing `lib/hub/hub-schema.json` from the Go types (`hub.Schema`) and `bun run gen:api` writing
`lib/hub-schema.ts` from it, with `hubLimits`, the limits the page checks; `parseHubEvent` reads
each event of `/api/events`.

- `components/chat-provider.tsx` composes the client state and API operations.
  Actions and API calls come from `useChatActions()`, an object that never
  changes, so components that only act don't render again; state is read in
  slices with `useChatSelector` (`lib/store.ts`), so a component renders again
  only when its slice changes. The conversation (messages, rich messages,
  requests, tasks and the point of the server's conversation they are at) is
  one `useReducer`: `conversationReducer` in `lib/conversation-state.ts`
  applies every change to it, tested without React. The hooks
  `use-event-stream.ts`, `use-queue.ts`, `use-drafts.ts` and
  `use-session-cache.ts` dispatch the events, the cached conversation and a
  reset, follow the queued messages, send messages and keep their drafts until
  the server has them, and cache the transcript; `use-earlier-tasks.ts` reads
  the earlier tasks a page at a time, `use-session-reset.ts` starts the
  conversation over unless the server's new epoch did, and
  `use-agent-answers.ts` answers a request or checks a login again.
- The event stream uses `/events?sync=1` and keeps the last sequence number
  for incremental replay (`lib/chat-stream.ts`). A long replay shows its
  progress every 1.5 seconds, but the requests and the tasks, which come
  after the messages, keep the chat's earlier ones until the replay's own
  replace them. Those of another conversation go at once: a task whose
  message the replay sends as another one, a request made before the
  replay's earliest message. A replay that comes the newest task first is
  put back in the conversation's order whatever its batches
  (`PendingEvents`: a message with a lower ID than the one before it starts
  an earlier task, and each rich message goes with the task it came with,
  `richOrder`). `EventSourceConnection`
  (`lib/event-source.ts`, and the `use-event-source.ts` hook) keeps it, the
  hub page's stream and the shell terminal's fallback stream open: a stream that ends is opened
  again at once, without a notice, unless that keeps failing; one that fails
  (a 401, a proxy's 502), after a backoff; one with heartbeats that goes
  quiet, by a watchdog; and any when the browser comes back online or to the
  tab. A suspended connection holds no stream and waits for nothing until it
  resumes. Each event is checked for what its type needs and applied on its
  own: a malformed one is skipped with a warning and still counts toward the
  end of the replay. The payload types come from
  the generated schema (`lib/events.ts`), and null lists are made empty where
  events arrive. A task or subagent status the chat doesn't know, from a
  newer server (the hub serves its own build to instances of every
  version), becomes one it knows there too. IndexedDB keeps each server's
  conversation for the next visit: only the latest 20 tasks, as the full
  replay holds them (`CACHED_TASKS`), not the earlier pages the user read,
  and fewer tasks when they hold over 10,000 records. It keeps one record
  per message, by its place counted from where the cache began, writing
  only what changed and deleting the records outside the kept part, with
  the sequence number of what it saved. A server's cache goes after 14 days
  without use or when it holds over 10,000 records, and the least recently
  used go beyond 100 servers or 50,000 records in all, checked on load and
  at most every minute on save; a hub opens each instance as a server of
  its own (`lib/session-cache.ts`). A cache of the earlier layout is
  dropped (database version 3).
- The chat holds the tasks from the first it loaded to the latest. The full
  replay brings the latest 20; `earlierTasks` (`lib/history.ts`) counts
  the server's tasks before them from the first one's `number`, and
  `loadEarlier` reads the page before it (`getHistoryPage`: `GET /tasks`,
  `/messages` and `/rich-messages` with the same `before`), which
  `prependPage` puts in front unless the chat's first task changed
  meanwhile. `message-list.tsx` reads a page when the reader scrolls near the
  top or clicks Show earlier tasks, and `use-keep-position.ts` keeps the
  first task shown where it was while the page renders. Search goes
  through the loaded tasks; its bar loads the rest. The session download
  reads `GET /timeline/export`.
- `TimelineBuilder` in `lib/timeline-builder.ts` groups messages into tasks
  (their status, steps and search are in `lib/task-timeline.ts`).
  It rebuilds from the first change and preserves unchanged objects, so
  memoized tasks and tool calls don't render again. A section is one of
  the server's tasks (`task_update`, held and cached like the requests):
  the messages steered into it (`steered`) stay in it, among its steps by
  time; a server that sends no tasks gets a section per user message. A
  section takes its state from the server's task; rich activity
  goes to the task its `task_id` names, and only untagged activity is placed
  by time. A task's cost is the model calls made while it ran. The queue
  follows `queue_update` events; `GET /queue` is read on each connection,
  and every 60 seconds only while no event came. A render error
  shows `chat-error-boundary.tsx`, which offers to clear the cached
  conversation and reload.
- `lib/chat-api.ts` is the typed HTTP client; `lib/api-schema.ts` contains
  types generated from the OpenAPI schema. A request names its route and
  method of the generated `paths` (`route("POST", "/queue/{id}/steer", {id})`),
  so a route the server drops fails to typecheck, and the API's types are
  aliases of the schema's. It shares `lib/http.ts` with the hub's clients
  (`hub-api.ts`, `hub-dispatch.ts`, `hub-push.ts`, and `hub-updatable.ts`,
  which the hub's two updates share: Tendyard's in `hub-update.ts` and the
  agent CLI's in `agent-cli.ts` are each an `Updatable`, which the menu item,
  the dialog and the Versions card's parts in `components/hub/updatable.tsx`
  take): the
  `Fetcher`, `ApiError` with the answer's status, what a refusal's body says
  (`refusal`: the hub's error, or huma's detail and field errors) and a JSON
  request. `lib/` never imports from `components/`.
- `components/chat.tsx` lays out the page: the message list (tasks, tool rows,
  thinking), the dock above the composer (the status strip, the login card, request cards, the usage limit card,
  the retry card, the cold prompt cache note), the composer (`message-input.tsx`, with slash
  commands, the session settings and the usage meter; the model menu groups the agent's own
  models and each provider's, and the accounts when there is more than one,
  `lib/session-settings.ts`), the Explorer (`explorer.tsx`: the uncommitted changes with the commit
  and pull request drafts, `git-changes.tsx` and `lib/git-changes.ts`; the earlier sessions and
  what they cost, `session-history.tsx`; the webhook, `webhook-settings.tsx`), the Lineage panel of the
  subagents (`lineage.tsx`), the file viewer (with the PDF preview, `pdf-preview.tsx`,
  which imports pdf.js only when a PDF opens, `lib/pdf.ts`; and the notes on the changes,
  `review-notes.tsx` and `line-notes.tsx`, kept per server in localStorage until sent or the
  conversation's epoch changes, `lib/review-notes.ts`; its tabs, `file-tabs.tsx`, whose list
  `lib/file-tabs.ts` keeps per server in localStorage, and what each tab read, kept in memory while
  it is open) and the shell terminal
  (`shell-view.tsx`, from `/terminal/ws`, else `/terminal`, `lib/terminal-connection.ts`). Mermaid code blocks and `.mmd` files draw their
  diagram in `mermaid-preview.tsx`, which imports Mermaid only when a diagram opens. A code block
  that names its language renders plain, and `lib/markdown/lazy-highlight.ts` loads highlight.js
  (`lib/markdown/code-block-highlight.ts`) once such a block comes near the screen or the browser is
  idle; then every block repaints in color, the same text in spans inside the same `code` element,
  which keeps its `data-md` mark for copying the Markdown. A block without a language stays plain,
  as before (no detection). The file viewer highlights with the same lowlight instance
  (`lib/highlight-langs.ts`), which comes with its dialog.
- `lib/` holds the logic in plain modules with bun tests: task grouping, tool
  formatting, file references, diffs, slash commands, settings, usage, costs
  (`cost.ts`: a task's share of the session's calls, totals by period), the
  counts, amounts and ages the chat and the hub show (`format.ts`), terminal
  keys, auth. `use-session-cost.ts` reads `GET /cost` when a turn
  ends and while one runs; after the first read it sends `from` and `digest`,
  and gets only the calls made since. A hook of the chat's state, or of one
  component, sits in `components/` beside what uses it; a hook that knows
  nothing of the chat (`use-loaded.ts`, `use-copy.ts`, `use-persisted.ts`)
  in `lib/`. Fixtures and fakes the tests share are in `src/test/`; a test
  file that renders with effects (react-dom/client, a hook) calls `withDOM`
  (`src/test/dom.ts`) for happy-dom's document, the others render on the
  server.

<a id="frame-protocol"></a>

### The hub page and its frames talk a versioned protocol

The hub's page and the chat in each of its frames exchange window messages
(`lib/hub-frame-messages.ts`). Both are served by the hub, so they share its origin; each side checks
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
| `back`, `home`, `cancel-update`, `manage-favorites` | chat | none | 0 |
| `open` | chat | `id`: another agent of the machine | 0 |

The chat says `ready` on every load, a reload too; the hub answers with `instance`, `favorites` and
`shown`, and sends each again when it changes. The handshake carries the protocol's version,
`FRAME_PROTOCOL`: `v`, an integer, and `app`, the Tendyard build the sender's page came with. The
program that serves a page fills its version into the page's `tendyard-version` meta tag
(`lib/httpmw/fileserver.go`, read by `lib/app-version.ts`); only pages, which a browser checks on
every load, hold it, not the build's assets, which it keeps for good. A message without `v` is from
an end before protocol 1 and counts as protocol 0, of an unknown build. Protocol 1 added `v` and
`app` to the messages of protocol 0. A change an older end would misread takes the next version, and
the end that knows both reads the other's `v` first; a field an older end can do without doesn't.

A kept frame learns nothing when the hub restarts on another release under an open page; the page
does, from its stream's `hub_version`. Each frame's build is the `app` of its latest `ready` (for a
chat of protocol 0, the hub's version when it said ready), and a frame whose build isn't the hub's
loads again as it shows (`lib/hub-frames.ts`, `reloadOnShow`): not while out of sight, so the kept
frames don't all load at once for chats nobody may open, and not while in sight, where someone may
be typing; that one loads the next time it shows. The hub's bar heads it until its new chat is
ready. The page itself offers a reload in a toast that stays until used or dismissed
(`components/hub/use-hub-updated.ts`), its build being the one it was served with, or the first the
stream said; until then it works on, as tolerant parsing lets it.

<a id="testing"></a>

## Package, UI and end-to-end tests cover different boundaries

- Go tests sit next to the code and run with `CGO_ENABLED=0`; code that
  depends on time uses `coder/quartz` clocks.
- The adapters have harnesses that fake the agent process, replay
  tests built from sanitized captures of the real CLIs (`testdata/`), and
  parity tests that compare their rich messages with what the session-log
  parsers produce. `nativetest` provides a fake adapter for the conversation
  and HTTP tests.
- Recorded protocol tests catch a CLI release that changes its protocol.
  `make record-fixtures` (`internal/protorecord/record`) drives each adapter
  against the real, signed-in CLI through a few cheap scenarios: a plain
  turn, an approval in ask mode, an interrupt, a model change and a resumed
  session. A tee around the adapter's `StartProcess` records every stdin and
  stdout line with its direction and time, and the calls made on the
  adapter. The scrubber replaces the scratch project, home directory, user,
  host, emails, credentials, account fields and UUIDs, and empties what the
  CLIs report of the machine and account (plugins, skills, commands,
  subagents, MCP servers, the plan, Claude Code's usage report) before the
  fixture is written to `lib/native/<agent>/testdata/recorded/`; its header holds the
  CLI version. `protoreplay` plays the CLI's side back without the CLI: the
  adapter's writes must match the recorded ones (IDs bound, times ignored,
  order free), and a warning it logs (drift) fails the test. Each adapter's
  `recorded_test.go` then checks what it reported to its Sink. After a CLI
  update, record again and run the tests: a changed request, a new record
  type or a lost turn end fails them. `TestFixturesAreScrubbed` fails on a
  fixture with anything that looks like a secret or a home directory.
- `e2e/` runs the server binary against `e2e/fakeclaude`, a scripted
  Claude Code, through a restart in place.
- `golangci-lint` (including the exhaustive check over enums),
  `paralleltestctx` and `make gen` (the OpenAPI schema, the hub's schema and
  the chat's types generated from them must match the code) run in CI; the chat has eslint,
  `bun test` and `tsc`. CI also runs the tests of `lib/` and `cmd/` with the
  race detector, on the repository's self-hosted Linux runner for tests;
  nothing tests macOS or Windows. The Release workflow first asks
  `release-version.sh` whether the commit releases anything; only then does
  it run these tests (`go-test.yml`, called as a reusable workflow) on it.
  It releases only once they pass, for a push to `main`, a manual run and
  a published release alike, and runs on a runner of its own
  (MAINTAINERS.md).
  Pull requests run every job on their own, except those from forks, whose
  code would run on the runners' machine. The Release workflow checks that
  each binary is built for its platform, and a push that a later push's
  release already holds, or that is no longer on `main`, releases nothing.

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
