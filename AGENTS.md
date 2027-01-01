# Repository guidance for AI agents

Use these commands and conventions when changing Tendyard. `CLAUDE.md` has the same rules in
short; keep the two in agreement.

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
- CI runs on the repository's self-hosted Linux runners; nothing tests macOS or Windows, so check
  code for them by hand (`GOOS=windows CGO_ENABLED=0 go vet ./...`)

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
Claude Code, Codex, Pi and Antigravity CLI (`agy`) through their structured protocols (the native
transport).

[docs/architecture.md](docs/architecture.md) covers the data flow, events, persistence, the
security model, the lifecycle and CI. Each package's own comment (`doc.go`, read with
`go doc ./lib/<pkg>`) says what it owns, its main types, its locking rules and who uses it. When
you change a package's role or rules, update its `doc.go`, not this file.

### Message flow

The server passes messages to the agent's adapter (`lib/native`) and receives structured events
(messages, requests, settings, usage) through its Sink. The conversation reports them to the event
emitter (`lib/convstate`), which streams them to clients (`GET /events`).

### Key packages

Each package links to its `doc.go`.

| Package | Role |
| --- | --- |
| [`cmd`](cmd/doc.go) | The cobra commands: `server`, `account`, `list`, `hub`, `host`, `mcp`, `restart`, `stats`, `update` |
| [`lib/httpapi`](lib/httpapi/doc.go) | The server's HTTP API: routes, the conversation core, the queue, feature modules |
| [`lib/httpmw`](lib/httpmw/doc.go) | What the server and the hub share: Host and origin checks, gzip, the embedded chat and its CSP |
| [`lib/convstate`](lib/convstate/doc.go) | The conversation state clients read: the event emitter, tasks, window, summary |
| [`lib/conversation`](lib/conversation/doc.go) | Messages, status and the `Emitter` interface (imported as `conv`) |
| [`lib/transcript`](lib/transcript/doc.go) | Rich messages and timeline events |
| [`lib/agentstate`](lib/agentstate/doc.go) | The values a native agent's state is made of; a leaf package |
| [`lib/native`](lib/native/doc.go) | The native transport: `Conversation`, the lifecycle state machine, the supervisor |
| [`lib/native/*`](lib/native/agentio/doc.go) | One adapter per agent (`claude`, `codex`, `pi`, `agy`, `demo`) and their shared `agentio`, `jsonrpc`, `procutil`, `nativetest` |
| [`lib/agentlog`](lib/agentlog/doc.go) | Session-log formats, one subpackage per agent |
| [`lib/sessions`](lib/sessions/doc.go) | Earlier sessions, subagents and costs, read from the logs |
| [`lib/drift`](lib/drift/doc.go) | Protocol drift: what the agent and its logs sent that Tendyard doesn't understand |
| [`lib/pricing`](lib/pricing/doc.go) | Model prices and the cost of a call |
| [`lib/provider`](lib/provider/doc.go) | Model providers: the config file's and the hub's, with prices |
| [`lib/hublogin`](lib/hublogin/doc.go) | The hub's login tokens, for agents without a login of their own |
| [`lib/hubjoin`](lib/hubjoin/doc.go) | How a machine gets its own key from the hub |
| [`lib/hubsync`](lib/hubsync/doc.go) | How a Tendyard gets the hub's providers and login tokens, sealed |
| [`lib/providerproxy`](lib/providerproxy/doc.go) | The local proxy that keeps provider keys away from agents |
| [`lib/providerlog`](lib/providerlog/doc.go) | The provider ledger: which provider each session ran on |
| [`lib/accounts`](lib/accounts/doc.go) | Subscription accounts, one config directory each |
| [`lib/agenthome`](lib/agenthome/doc.go) | Where each agent keeps its state |
| [`lib/procenv`](lib/procenv/doc.go) | The environment of the processes Tendyard starts |
| [`lib/statedb`](lib/statedb/doc.go) | SQLite persistence of a conversation (`--state-db`) |
| [`lib/webhook`](lib/webhook/doc.go) | Webhook delivery and the observer that feeds it |
| [`lib/workspacefs`](lib/workspacefs/doc.go) | The file viewer's reads of the working directory |
| [`lib/gitdraft`](lib/gitdraft/doc.go) | The Changes tab: uncommitted changes and drafted messages |
| [`lib/gitrepos`](lib/gitrepos/doc.go) | The git repositories around a directory, for the hub |
| [`lib/shellterm`](lib/shellterm/doc.go) | The shared shell terminal |
| [`lib/htmlpreview`](lib/htmlpreview/doc.go) | An HTML file as a self-contained page, for the preview |
| [`lib/handoff`](lib/handoff/doc.go) | The human reply protocol's types |
| [`lib/instanceapi`](lib/instanceapi/doc.go) | The instance ↔ hub contract: summary, webhook envelope and signature, agent types |
| [`lib/hub`](lib/hub/doc.go) | `agentapi hub serve`, with the subpackages `activity`, `usage`, `limits`, `fleetdrift`, `insights`, `tasks`, `repos`, `providers`, `logins`, `orgreport` and `machinekeys` |
| [`lib/insights`](lib/insights/doc.go) | The insights' vocabulary (feature use and friction, no user, no text) and their counting |
| [`lib/orgstats`](lib/orgstats/doc.go) | What a hub reports to its person's organization, and `collector`, `agentapi stats serve` |
| [`lib/signinlimit`](lib/signinlimit/doc.go) | The limit on wrong tokens, for the hub and the collector |
| [`lib/hubmcp`](lib/hubmcp/doc.go) | `agentapi mcp`: the MCP server an agent looks earlier tasks up through |
| [`lib/hubdb`](lib/hubdb/doc.go) | The hub's SQLite database |
| [`lib/dispatch`](lib/dispatch/doc.go) | The hub's GitHub issue dispatch |
| [`lib/github`](lib/github/doc.go) | The hub's GitHub App |
| [`lib/webpush`](lib/webpush/doc.go) | Web Push encryption, VAPID and sending |
| [`lib/jsonapi`](lib/jsonapi/doc.go) | JSON bodies and errors for the hub, the dispatch and the launcher |
| [`lib/sse`](lib/sse/doc.go) | Server-sent events for the hub's streams |
| [`lib/netguard`](lib/netguard/doc.go) | The address checks on URLs others give the hub |
| [`lib/netaddr`](lib/netaddr/doc.go) | The machine's IPv4 addresses |
| [`lib/host`](lib/host/doc.go) | `agentapi host serve`, the launcher |
| [`lib/hostapi`](lib/hostapi/doc.go) | The launcher ↔ hub contract |
| [`lib/userconfig`](lib/userconfig/doc.go) | `~/.agentapi/config.yaml` |
| [`lib/registry`](lib/registry/doc.go) | The instances running on a machine |
| [`lib/selfupdate`](lib/selfupdate/doc.go) | Installing the latest release in place |
| [`lib/atomicfile`](lib/atomicfile/doc.go) | Replacing a file at once |
| [`lib/writeretry`](lib/writeretry/doc.go) | The state of a write that keeps failing |
| [`lib/filelock`](lib/filelock/doc.go) | An exclusive lock on a file |
| [`lib/logctx`](lib/logctx/doc.go) | The logger in a context, and `--log-level` |
| [`lib/util`](lib/util/doc.go) | `OpenAPISchema` for string enums |
| [`internal/protorecord`](internal/protorecord/doc.go) | Recorded protocol fixtures and their replay |
| [`internal/docscheck`](internal/docscheck/doc.go) | The docs' link, anchor and twin checks |
| [`internal/changelog`](internal/changelog/doc.go) | The Release workflow's CHANGELOG tool |
| [`internal/version`](internal/version/doc.go) | The binary's version |

`chat/` is the Next.js UI ([chat/README.md](chat/README.md)). `skills/` has agent skills for
users of Tendyard, not for working on this repository.

### Cross-cutting invariants

- **Lock orders.** Each is written once, next to the lock:
  - the server's: on `Server.mu` in `lib/httpapi/server.go` (the settings lock, `Server.mu`,
    `native.Conversation.mu`, a feature module's lock, the emitter's lock, then the webhook's and
    the state database's);
  - `lib/statedb`: `writeMu`, then `mu`; `lib/hubdb`: a flush holds `writeMu` while each part's
    `Persist` takes the part's lock;
  - `lib/hub`: the store's lock is never held while subscribers run;
  - `lib/dispatch`: a job's lock, then `Service.mu`;
  - `lib/host`: `job:<key>`, then `repo:<owner/name>`, then `Launcher.mu`.
- **The agent's lifecycle** is a state machine, specified in
  [docs/specs/native-lifecycle.md](docs/specs/native-lifecycle.md). Only `lib/native/machine.go`
  changes the phase, the attempt and the adapter. `TestLifecycleModel` checks the invariants.
- **Security boundaries** ([docs/architecture.md](docs/architecture.md#security-model),
  [docs/security.md](docs/security.md)):
  - every request passes the Host check (`--allowed-hosts`); a request that changes something,
    a WebSocket upgrade included, passes cross-origin protection (`--allowed-origins`). Both are
    in `lib/httpmw`, for the server and the hub;
  - `--api-token` is compared in constant time; browsers trade it for a cookie;
  - the hub trusts only events and requests signed with the key of the machine they claim
    (`lib/hub/machinekeys`; the shared `--secret` only for a machine without one, until
    `--refuse-shared-secret`). It sends an instance's token only to a URL from a signed event or
    one a signed-in user added, and connects to URLs others name only through `lib/netguard`;
  - agents never get a provider key (`lib/providerproxy`) or Tendyard's secrets (`lib/procenv`).

### The native transport

Tendyard speaks Claude Code's stream-json, `codex app-server` JSON-RPC, `pi --mode rpc` or the
Agent Client Protocol of `agy acp` directly. Adapters must follow the `Sink` contract in
`lib/native/types.go`: Sink calls for one adapter never overlap, and message IDs are unique across
the adapters of one factory. There is no `--transport` flag.

## Main API endpoints

- GET `/messages` - Get the messages of the latest 20 tasks; `before` and `limit` page back (so do `/rich-messages`, `/timeline` and `/tasks`)
- POST `/message` - Send message to agent (content, type fields)
- GET `/status` - Get status, lifecycle details, and session metadata
- GET `/events` - SSE stream of agent events
- GET `/openapi.json` - OpenAPI schema
- GET `/docs` - API documentation UI
- GET `/chat` - Web chat interface

[docs/api.md](docs/api.md) has the full reference.

## Supported agents

`--type` takes `claude`, `codex`, `pi`, `agy` or `native-demo`; without it, the agent command's name
picks the type. Use `--type` for wrapper scripts. Any other agent is refused at startup.
`native-demo` is a simulated agent for development; with `--type claude`, `codex`, `pi` or `agy` it
poses as that agent.

### Adding an agent

1. Write its native adapter under `lib/native/<agent>`: a `native.Factory` and an `Adapter` that follows the `Sink` contract
2. Add the `AgentType` constant and its `Agent` in `agents` (`lib/instanceapi/instance.go`): the name `--type`, the launcher and the dispatch know it by, and its display name
3. Add its `agentSpec` in `agentSpecs` (`cmd/server/agents.go`): the adapter's factory, `providers` if the adapter is a `native.ProviderRunner`, `accounts` if it runs on the accounts of `lib/accounts`, and the command that updates its CLI (`update`, run before a restart and by `POST /agent/update`; the version comes from `<program> --version`). Help, `--type` and the launcher's agents follow from these two tables; arguments the launcher starts it with go in `defaultAgentArgs` (`lib/host/config.go`). If its CLI runs headless, `gitDraftAgent` (`cmd/server/agent.go`) can return a `lib/gitdraft` agent for it
4. If it keeps session logs, add their format in `lib/agentlog/<agent>log` and read them in `lib/sessions`
5. Add its entry to `AGENTS` in `chat/src/lib/agents.ts` (name, mark, login command, whether a restart updates it); the chat and the hub page derive the rest from it

The `exhaustive` linter checks every switch and map over `AgentType` and the other enums. When
you add a value, update every switch and map literal over its type.

## Conventions

- Versioning: `internal/version.Version` stays `0.0.0-dev` in source; builds stamp the real version
  via `-ldflags -X`. CI cuts a release on every push to `main` from the Conventional Commit messages
  (`next-version.sh`), so use `feat:`/`fix:`/`feat!:` prefixes. The Release workflow runs
  `.github/workflows/go-test.yml` on the commit first and releases only if the Linux jobs pass.
  `version.sh` synchronizes the generated metadata
- A release's notes are `CHANGELOG.md`'s `## Unreleased` entries. The Release workflow moves them
  under `## vX.Y.Z` on `main` afterwards (`internal/changelog`), so add entries there and don't
  rename the section by hand
- Tendyard-specific environment variables use the `AGENTAPI_` prefix (e.g., `AGENTAPI_ALLOWED_HOSTS`)
- The chat UI (`chat/`, Next.js + TypeScript) builds into `lib/httpmw/chat/` with a base-path
  placeholder that gets replaced at runtime
- User docs: `README.md` is the overview and indexes the guides in `docs/` (`setup.md`,
  `chat-ui.md`, `agents.md`, `providers.md`, `api.md`, `security.md`, `cli.md`, `hub.md`,
  `stats.md`, `architecture.md`). The Resource usage tables in `docs/cli.md` come from
  `bun scripts/measure-resources.mjs` (Linux; `native-demo` unless `--agents` names real agents).
  Each page has a `.zh-TW.md` twin that mirrors it section by section in Taiwan terms: change both
  together, and keep headings, which other pages link to by anchor. `go test ./internal/docscheck`
  checks that every relative link, image and `#anchor` in the tracked Markdown resolves (GitHub's
  heading slugs), and that each twin has the same heading levels in order, fenced code blocks per
  section, images in order and linked files
- Package docs live in each package's `doc.go`, in Go doc style
