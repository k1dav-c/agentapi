# Repository guidance for AI agents

Use these commands and conventions when changing Tendyard.

## Build commands

- `make build` - Build the binary to `out/agentapi` (includes chat UI build)
- `make embed` - Build the chat UI and embed it into Go
- `go build -o out/agentapi main.go` - Build the Go binary with existing embedded assets, without rebuilding the chat UI
- `make gen` (`go generate ./...`) - Generate the OpenAPI schema, the hub's schema (`lib/hub/hub-schema.json`) and version info
- `make fmt` - Format Go code with gofumpt
- `make lint` - Run all linters (Go, TypeScript, shellcheck, actionlint)

## Generated files

- Regenerate `openapi.json` only with `make gen`, and commit its output after
  changing an API model or huma documentation string.
- After `make gen`, run `bun run gen:api` in `chat/` and commit
  `chat/src/lib/api-schema.ts`, which contains the chat's API types. A chat test
  checks that they match `openapi.json`.
- The hub's wire types (its API is plain chi, not huma) are generated too: `make gen` writes
  `lib/hub/hub-schema.json` from the Go types (`hub.Schema`; `TestHubSchema` checks it), and
  `bun run gen:api` writes `chat/src/lib/hub-schema.ts` from it, with `hubLimits`, the limits the
  hub page checks. Commit both; a chat test checks the second.
- Don't write the schema with `go run main.go server --print-openapi dummy > openapi.json`:
  that escapes `<` and `>` in descriptions as `\u003c` / `\u003e`, while
  `make gen` doesn't. The Release workflow runs `make gen` and fails with
  "Unstaged changes" on any difference, which prevents the release.

## Testing

- `CGO_ENABLED=0 go test ./...` - Run all Go tests (CI runs them with `CGO_ENABLED=0`)
- `CGO_ENABLED=1 go test -race ./lib/... ./cmd/...` - Run them with the race detector, as CI does
- `go test ./e2e` - Run the end-to-end tests: the server binary with `e2e/fakeclaude`, a scripted Claude Code
- `go test ./internal/docscheck` - Check the docs: relative links, images and anchors resolve, and each zh-TW twin has its English page's structure
- `cd chat && bun test` - Run the chat UI tests
- `make record-fixtures` - Record the native adapters' protocol fixtures again with the real, signed-in
  CLIs (a few cheap turns; `AGENTS=` and `SCENARIOS=` narrow it). Each adapter's `recorded_test.go`
  replays them without the CLI (`internal/protorecord/protoreplay`), so after a CLI update the tests
  show what changed in its protocol
- Tests are located alongside source files (e.g., `lib/httpapi/server_test.go`)
- CI releases on every push to `main` from Conventional Commit messages, but only after these tests
  pass on that commit: the Release workflow runs `.github/workflows/go-test.yml` first. Every job
  runs on the repository's self-hosted Linux runner; nothing tests macOS or Windows
- A release's notes are `CHANGELOG.md`'s `## Unreleased` entries; the Release workflow moves them
  under `## vX.Y.Z` on `main` afterwards (`internal/changelog`), so add entries there and don't
  rename the section by hand

## Development commands

- `agentapi server -- claude` - Start server with Claude Code agent
- `agentapi server --type=codex -- codex` - Start server with Codex (explicit type shown)
- `agentapi server -- pi` - Start server with Pi
- `agentapi server -- agy` - Start server with Antigravity CLI
- `agentapi server -- native-demo` - Start server with the simulated agent, for working on the chat
- Server runs on port 3284 by default
- Chat UI available at http://localhost:3284/chat
- API documentation at http://localhost:3284/docs

## Architecture

Tendyard runs coding agents on your own machines, with a chat UI, a hub for monitoring and issue
dispatch, and a launcher on each worker machine. It ships as the `agentapi` Go binary and drives
Claude Code, Codex, Pi and Antigravity CLI (`agy`) through their structured protocols (the native transport).

### Core components

- `main.go` - Entry point using the Cobra CLI framework
- `cmd/` - CLI command definitions, including server, account (the accounts of `lib/accounts`: add, list, remove), list, hub, host (the launcher, and the systemd user service `agentapi host install` writes), restart (registered Tendyard instances restart in place, e.g. into an updated binary), and update
- `lib/httpapi/` - HTTP server: routes, OpenAPI schema, auth, event streams, instance summaries for monitoring multiple Tendyard instances (`GET /summary`, `/events?only=summary`), the webhook's configuration, and updates through the API (`POST /update`, and the agent's CLI with `POST /agent/update`, with `--allow-update`, which wait for the agent the same way, `idle_restart.go`), and the uncommitted changes and their drafts (`GET /git/changes`, `POST /git/draft`, `git_api.go`), and new accounts (`POST /accounts`, `accounts_api.go`); the complete lock order is written on `Server.mu`; it wires the three packages below and uses their types under their own names (huma names a schema after the Go type)
- `lib/httpmw/` - The HTTP pieces the server and the hub share: the Host and cross-origin checks, gzip, the host/origin/bind flag parsing, and the file server of the chat UI embedded from `lib/httpmw/chat/`, with each page's Content-Security-Policy (`csp.go`)
- `lib/convstate/` - The conversation state clients read, without HTTP: the `EventEmitter`, the tasks and summary it derives, the window it holds (with a state database, the latest 100 tasks' rich messages and timeline) and the pages of the lists, the queue it reports, the `Persister` interface
- `lib/webhook/` - Webhooks that push events (tasks, requests, messages, heartbeats) to a receiver: delivery, and the observer that reads the emitter
- `lib/workspacefs/` - The file viewer's reads of the working directory (and, by absolute path, the temporary directory): content, diff through git, HTML preview, images and PDFs, find
- `lib/gitdraft/` - The Explorer's Changes tab: the uncommitted changes of the working directory's repository, read without running anything the repository configures (git only reads objects, refs and the index; Tendyard compares the working tree and diffs copies outside the repository), and a commit message or pull request description the agent's CLI drafts from them, run headless (`claude -p`, `codex exec`; a canned draft for `native-demo`), one at a time, with the patch cut to 200,000 bytes shared fairly across the files
- `lib/conversation/` - Shared messages, status, and the `Emitter` interface (imported as `conv`)
- `lib/native/` - Native transport: one adapter per agent (`claude/`, `codex/`, `pi/`, `agy/` over the Agent Client Protocol, and the simulated `demo/`) driving its structured protocol, a conversation that starts an agent that exits on its own again and holds the queue for a usage limit stop or a failed turn it tries again (`hold.go`), its `Supervisor` (`supervisor.go`), the one owner of the agent's replacements (the server's and the conversation's own, counted once each with a growing generation and reported to the `Observer`) and of the turn gate (`Gate`), `agentio/` for the process, its loop and the JSON-lines plumbing they share (with `Session`, the skeleton of the `pi` and `agy` adapters: loop, start and exit, close, the snapshot and interrupt wake), `jsonrpc/` for the JSON-RPC 2.0 client of the `codex` and `agy` adapters, `procutil/` for the child process, `nativetest/` for tests; `ClassifyFailure` orders a failed turn's signals (limit, login, transient) and `Policy` holds the continue, account-switch, retry and restart settings; an adapter that implements `ProviderRunner` switches model providers (`SwitchProvider`), or asks for a new agent with a `RelaunchError`, which `PUT /settings` starts through `ApplySettingsAndRelaunch`, applying and preparing in the conversation's settings lock and starting the new agent once it is released; `RelaunchError.Recovery` restores the last known provider/model after an uncertain switch, by the conversation itself once a turn ends if the server couldn't relaunch then (`provider.go`); `Config.ProviderUsed` reports which provider the session runs on from when (`ProviderUse`), which the server appends to the provider ledger
- `lib/agentstate/` - The values native agents report (capabilities, login, settings, usage, requests, limit stop, retry wait) and `ConversationState`, the conversation's state the native `Observer` gets whole (`StateChanged`), with the `StoredState` that survives a restart; a leaf package so `lib/convstate`, `lib/instanceapi`, `lib/webhook` and `lib/statedb` don't depend on `lib/native`
- `lib/provider/` - The model providers Claude Code and Codex can switch to (an Anthropic- or OpenAI-compatible endpoint such as a LiteLLM gateway): `Provider`, `Source` (the `providers` section of `~/.agentapi/config.yaml`, read again when it changes, then the hub's; the file wins on an ID; the models `<base_url>/models` lists when none are defined, kept 10 minutes), its models' prices (`prices.go`: `Provider.Prices` from the file's `prices` or the hub's sync, `Source.Prices`), and `HubSync`, which gets the hub's every minute from `POST /api/providers/sync`, signed with the hub's secret, sealed with it (AES-256-GCM, `Seal`/`Open`) and bound to the request nonce so an old answer can't be replayed; model-list redirects drop credentials on a cross-origin hop (`KeepKeyOnOrigin`, which the proxy uses too)
- `lib/providerproxy/` - The provider proxy the agents call the model providers through, so they never get a key: on `127.0.0.1` from the first `Endpoint`, a random token per process, `/<id>/anthropic/...` and `/<id>/openai/...` sent on with its key to the provider `Source.Lookup` has now, streaming both ways; the agent can't run on a provider without it. It keeps each provider's health of the last hour (`agentstate.ProviderHealth`), which `GET /settings` and the summary's `provider_health` report
- `lib/procenv/` - The environment of the agent and the terminal's shell, without the variables of an agent session Tendyard runs in and Tendyard's secrets; behind an HTTP proxy, loopback joins the agent's `NO_PROXY`/`no_proxy` so it reaches the provider proxy
- `lib/transcript/` - The types of the structured transcript: rich messages and timeline events
- `lib/agenthome/` - The directories the agents keep their state in (`$CLAUDE_CONFIG_DIR`, `$CODEX_HOME`, `$PI_CODING_AGENT_DIR` or their defaults)
- `lib/accounts/` - The subscription accounts Claude Code and Codex can run on (`agentapi account`): one `CLAUDE_CONFIG_DIR`/`CODEX_HOME` each under `~/.agentapi/accounts/<agent>/<name>`, the agent's own directory being `default`, with the session logs, history and the user's settings linked to the default's and the credentials kept per account; creating only a new one (`Store.Create`, for `POST /accounts` and the chat's **Add account…**), the variables that start the agent on one (`Env`) and the next free account after a usage limit (`Next`). `lib/native/account.go` switches accounts on the same session (`settings.account`, `PUT /settings`, `beginAccountSwitch`; also while the agent waits for a login, `accountChangeAwaitingLogin`) and, with `--account-auto-switch`, on a usage limit stop (`autoSwitchAccount`)
- `lib/agentlog/` - The agents' session-log formats, one package per agent (`claudelog`, `codexlog`, `pilog`), shared by the native adapters and `lib/sessions`
- `lib/sessions/` - Earlier sessions, subagents and their costs, read incrementally from the logs; each call counts toward its model provider (`ModelCall.Provider`, `SessionCost.Providers`): Codex's from its log, Claude Code's from the provider ledger (`Config.Providers`: the session's latest entry at or before the call, the agent's own without one); a call to a provider with a price of its model is priced at it before `lib/pricing` (`Config.ProviderPrices`, `atProviderPrices`; a change of the prices reprices every session), and `SessionCost.WithProviderNames` names the providers for `GET /sessions` and `GET /cost`
- `lib/providerlog/` - The provider ledger, `provider-ledger.jsonl` beside the config file: which provider each Claude Code or Codex session ran on, from when (JSON lines appended under a lock file, entries older than 90 days dropped at most daily, read incrementally); `lib/httpapi` appends what `native.Config.ProviderUsed` reports
- `lib/pricing/` - Model prices per million tokens (built-in `prices.json`, `--prices` file) and per-call cost calculation; `scripts/prices.mjs` compares `prices.json` with Pi's model registry
- `lib/statedb/` - SQLite persistence of conversations (`--state-db`), which loads the latest tasks' rich messages and timeline and reads earlier pages on demand; the stored state is one versioned (currently 2) meta value, `conversation_state` (`state.go`), with newer or unreadable envelopes preserved through later writes; the per-part keys of 3.7.2 and earlier aren't read; a write batch that fails is kept and tried again with a backoff (up to 30 s), reported once, and dropped loudly (the file left unclean) only past 64 MiB kept, its rows encoded once; Open takes a clock (`WithClock`) and, for tests, `WithBegin`
- `lib/instanceapi/` - The contract with clients that watch many Tendyard instances: who an instance is (with its `AgentType`; `Agents` names the agents for `cmd/server`, `lib/host` and `lib/dispatch`), its summary (its `spend` split by provider in `providers`, and `provider_health`), the webhook envelope and signature, and the state a hub shows; it imports only `lib/agentstate` and `lib/util`
- `lib/hub/` - `agentapi hub serve`: a server that watches many Tendyard instances (the activity and the providers are the subpackages `lib/hub/activity` and `lib/hub/providers`, taking the database, a clock and the store's changes rather than the `Hub`; what they share with it is in `lib/hubdb` and `lib/jsonapi`), built on `lib/instanceapi` and `lib/httpmw` rather than `lib/httpapi` (signed webhooks, sign-in with a per-address limit on wrong tokens (`signin_limit.go`) and Sign out everywhere (`POST /api/session/revoke-all`, `session_epoch.go`: an epoch in the database every session cookie is signed with), summary streams, a proxy that opens any of them in the chat, each instance reached only at an address `lib/netguard` allows (`instance_url.go`: no link-local, no loopback without `--allow-loopback-instances`, no redirects), the addresses machines join it by, the activity of the last year hour by hour (`lib/hub/activity`, `GET /api/activity`, the overview's heatmap) with a breakdown by agent type, project and the dispatch's counts and the year in review (`GET /api/wrapped`), the favorite prompts among the settings its page keeps, the model providers (`lib/hub/providers`: `providers.go`, `GET`/`PUT /api/providers`, `POST /api/providers/check` (the editor's Check connection) with write-only keys inherited only at unchanged endpoints and conditional whole-list revisions (a stale PUT is 409), `POST /api/providers/sync` for the Tendyard instances, with their models' prices from OpenRouter (`providers/prices.go`, `providers/openrouter.go`: the public list fetched daily and on `POST /api/providers/prices`, matched by normalized name unless the providers pick a model or `none`; `GET /api/providers/openrouter` searches it); the page's Providers tab, `chat/src/components/hub/providers-settings.tsx` (its data in `hub/use-providers.ts`, the editor in `hub/provider-editor.tsx`) with its logic in `chat/src/lib/hub-providers.ts`, the list it shares with the overview in `chat/src/lib/hub-providers-store.ts` and the prices in `hub/provider-prices.tsx`), and `hub-schema.json`, the generated schema of its wire types, and Web Push to the devices that subscribed (`push.go` sends through a pusher, `push_store.go` keeps the key and the devices, `push_api.go` serves `/api/push` and `/api/push/devices`; each device's settings in `push_prefs.go`, the notifiers in `push_notify.go`; the page's Push settings in `chat/src/components/hub/push-settings.tsx`, its service worker, manifest and icons in `chat/public/hub/`). The store is a state machine that emits typed changes after it unlocks (`changes.go`); the activity, the dispatch's sightings (`sightings.go`), push and the browsers subscribe, and one ticker in `Run` does the upkeep. Everything is kept in one SQLite database next to `--state`, named after it (`hub.db` for the default `instances.json`, `<name>.db` for `<name>.json`; a 5.17 `hub.db` of another `--state` renamed once, `adoptLegacyDatabase`) (`storage.go`, `store_db.go`, `activity/activity_db.go`; `lib/hubdb`), which imports the JSON files of a hub before it once and renames them `*.pre-sqlite`)
- `lib/sse/` - Server-sent events as the HTML standard defines them (`Reader`, `Write`), for the hub's streams
- `lib/netaddr/` - The machine's IPv4 addresses: those other machines may reach (the hub's join URLs), and the one on the route to a host (`{ip}` in `--public-url`)
- `lib/netguard/` - The addresses the hub connects to at a URL others name (a launcher's, an instance's): `Policy` refuses loopback (unless `--allow-loopback-launchers` / `--allow-loopback-instances`), link-local, unspecified and multicast addresses, in the URL and at every connection, and its `Client` follows no redirect; standard library only
- `lib/userconfig/` - The user's settings file (`~/.agentapi/config.yaml`), which `agentapi server` reads and `agentapi hub join` writes
- `lib/registry/` - The registry of the Tendyard instances running on a machine (`~/.agentapi/instances`), which `agentapi list` reads
- `lib/dispatch/` - The hub's issue dispatch (`docs/specs/issue-dispatch.zh-TW.md`): the machines whose launchers report with signed `host.*` events (each name pinned to the launcher token it first came with; `DELETE /api/hosts/{name}` forgets one; the hub calls a launcher only at an address that isn't loopback (unless `--allow-loopback-launchers`), link-local or unspecified, checked at every connection in `launcher.go`), `POST /api/dispatch` (start, send, link_pr, stop; a signed-in browser or `--dispatch-token`; a start answers once its job is `starting` and the launcher starts it in the background, the hub adopting a start it lost the answer of from the machine's next report), the jobs, the cost of each run (its tasks from `task.*` events, its spend and work time from the summaries the hub reads, `seen.go`) when the instance and `server_id` both match and the hub reads that instance at an address of the run's machine (failed background state writes stay pending for retry), and the last 50 messages their agents were sent, the prompts, the GitHub App the hub registers from a manifest (`/github/connect`) and hands out per-repository tokens of to the launchers (`/api/github/token`, signed), and `Subscribe`/`Board`/`BoardJSON`, the machines and jobs the hub's stream sends after each change (`dispatch` event, marshalled once). It keeps its state through a `Store`, the hub's database (`dispatch.json`/`github-app.json` without one), and caches whether a run's Tendyard is on its machine (`machines.go`). The hub's page for it is `chat/src/components/hub/issues/` (Issues), with its model in `chat/src/lib/hub-issues.ts`
- `examples/issue-dispatch/` - The GitHub side of the issue dispatch: the reusable workflow a self-hosted runner in the hub's network runs (`agent-dispatch.yml`), the caller each repository adds, and how to set it all up (README, in Traditional Chinese)
- `lib/github/` - The GitHub App's JWT, installation tokens for one repository, and the REST calls the dispatch makes as the app; standard library only
- `lib/webpush/` - Web Push: a subscription's check, the payload encrypted for the browser (RFC 8291 `aes128gcm`), the VAPID key and its ES256 token (RFC 8292), sending to a push service (`ErrGone` for an ended subscription); standard library only
- `lib/jsonapi/` - The JSON plumbing the hub, the dispatch and the launcher share: reading a body (1 MiB at most, or the endpoint's own limit), writing an answer, and `Error`, a refusal with its HTTP status and a code, answered as `{"code", "message", "error"}` (every error the hub answers); standard library only
- `lib/host/` - `agentapi host serve`: the launcher that starts a Tendyard instance for each GitHub issue a hub dispatches to the machine, in a git worktree on the issue's branch (`docs/specs/issue-dispatch.zh-TW.md`): its API for the hub behind the host token, the jobs it keeps in `~/.agentapi/jobs.json` and takes over after a restart (a Tendyard instance that exited starts again after a growing wait, 5 s to 5 min, and the job fails after 5 restarts in 30 minutes; a failure to save a new child's initial record stops it before Start can succeed, and its process `server_id` tags the run), and the unix socket the jobs' git credential helper and gh shim get a GitHub token from
- `lib/hostapi/` - The contract between the launcher and the hub: a job's key, the launcher API's bodies, the jobs it reports, its `host.*` events and token requests; it imports only `lib/util`, so the hub doesn't build the launcher
- `lib/hubdb/` - The hub's SQLite database (`hub.db`, or `<name>.db` for `--state <name>.json`, 0600, WAL, an exclusive lock, `user_version` migrations): parts mark what changed and one background flusher writes every marked part in one transaction; `Update` writes at once; versioned documents for state kept whole (`LoadDocument`, `SaveDocument`, `ImportDocument`) and the rows' helpers (`Each`, `CloseRows`, which `lib/statedb` uses too)
- `lib/atomicfile/` - Replaces a file at once, synced so a crash leaves the old data or the new (settings, registry entries, through `lib/jsonstate` the launcher's files and the dispatch's without the hub's database, the launcher's instance token, the hub's providers an instance keeps, the provider ledger)
- `lib/jsonstate/` - The JSON files the launcher keeps, and the hub's from before its database, which it imports: `Load` under each file's policy for a damaged file or another version (fail, move aside, or drop), a background `Writer` that retries a failed write after a second, and `WriteFile`
- `lib/writeretry/` - The state of a write that keeps failing (attempts in a row, next attempt from a `Backoff`, reported once, recovery), shared by `lib/statedb`, `lib/hubdb` and `lib/jsonstate`; `lib/webhook` uses its `Backoff` for delivery retries
- `lib/selfupdate/` - Installs the latest release in place of the program (`agentapi update`, `POST /update`): the GitHub lookup, the binary for the platform, checksum verification and the rename under a lock file; whether the user can replace the program (`Program.Blocked`)
- `lib/shellterm/` - The shared shell terminal (`GET /terminal`, or `GET /terminal/ws` over a WebSocket)
- `lib/htmlpreview/` - An HTML file as a page that shows by itself, for the file viewer's preview
- `lib/handoff/` - The types of the human reply protocol (`GET /handoff`, `POST /handoff/reply`)
- `lib/filelock/` - An exclusive file lock, taken in turn by Tendyard instances on one machine that update the program or an agent CLI
- `lib/logctx/` - The logger in a `context.Context`, and `--log-level` parsing
- `lib/util/` - `OpenAPISchema`, which registers a string type's values as an enum in the OpenAPI schema
- `chat/` - Next.js web UI (embedded into Go binary)
- `skills/` - Agent skills for users of Tendyard, such as `agentapi-hub-join` (an agent joins its machine to a hub); installed into `~/.claude/skills/`, not used to work on this repository

### Message flow

The server passes messages to the agent's adapter (`lib/native`) and receives structured events
(messages, requests, settings, usage) through its Sink; the conversation reports them to the event
emitter, which streams them to clients. See [the architecture guide](docs/architecture.md).

## Main API endpoints

- GET `/messages` - Get the messages of the latest 20 tasks; `before` and `limit` page back (so do `/rich-messages`, `/timeline` and `/tasks`)
- POST `/message` - Send message to agent (content, type fields)
- GET `/status` - Get status, lifecycle details, and session metadata
- GET `/events` - SSE stream of agent events
- GET `/openapi.json` - OpenAPI schema
- GET `/docs` - API documentation UI
- GET `/chat` - Web chat interface

## Supported agents

`--type` takes `claude`, `codex`, `pi`, `agy` or `native-demo`; without it, the agent command's name
picks the type. Use `--type` for wrapper scripts. Any other agent is refused at startup.
`native-demo` is a simulated agent for development; with `--type claude`, `codex`, `pi` or `agy` it
poses as that agent.

### Adding an agent

1. Write its native adapter under `lib/native/<agent>`: a `native.Factory` and an `Adapter` that
   follows the `Sink` contract in `lib/native/types.go`
2. Add its `AgentType` constant and its `Agent` in `agents` (`lib/instanceapi/instance.go`): the
   name `--type`, the launcher and the dispatch know it by, and its display name
3. Add its `agentSpec` in `agentSpecs` (`cmd/server/agents.go`): the adapter's factory, `providers`
   if the adapter is a `native.ProviderRunner`, `accounts` if it runs on the accounts of `lib/accounts`, and the command that updates its CLI (`update`, run
   before a restart and by `POST /agent/update`; the version comes from `<program> --version`). Help, `--type` and the launcher's agents follow from these two tables;
   arguments the launcher starts it with go in `defaultAgentArgs` (`lib/host/config.go`). If its CLI runs
   headless, `gitDraftAgent` (`cmd/server/agent.go`) can return a `lib/gitdraft` agent for it
4. If it keeps session logs, add their format in `lib/agentlog/<agent>log` and read them in
   `lib/sessions`
5. Add its entry to `AGENTS` in `chat/src/lib/agents.ts` (name, mark, login command, whether a restart updates it); the chat and the hub page derive the rest from it

The `exhaustive` linter checks every switch and map over `AgentType`.

## Project structure

- User docs: `README.md` is the overview (features, quickstart, agents, an index of the guides); the guides are in `docs/`: `setup.md` (from empty machines to a dispatched issue, a check per step), `chat-ui.md`, `agents.md` (the native transport and each agent), `providers.md`, `api.md` (the conversation API, integrations and the endpoint reference), `security.md`, `cli.md`, `hub.md` and `architecture.md`. The Resource usage tables in `docs/cli.md` come from `bun scripts/measure-resources.mjs` (Linux; `native-demo` unless `--agents` names real agents). Each has a `.zh-TW.md` twin that mirrors it section by section: change both together, and keep headings, which other pages link to by anchor. Docs links and twins are checked by `go test ./internal/docscheck`: every relative link, image and `#anchor` in the tracked Markdown resolves (GitHub's heading slugs), and each twin has the same heading levels in order, fenced code blocks per section, images in order and linked files
- Chat UI in `chat/` directory (Next.js + TypeScript)
- OpenAPI schema auto-generated to `openapi.json`
- Release versions determined by `next-version.sh`; builds stamp the binary version, and `version.sh` synchronizes generated metadata
