# HTTP API

English | [繁體中文](api.zh-TW.md)

The HTTP API lets clients send work to an agent, follow its state and answer requests without
using the built-in chat.

- **Control the conversation:** send messages, manage the queue and read task results through the
  [conversation API](#conversation-api).
- **Follow changes:** use event streams for live updates and pagination for earlier history.
- **Connect services:** use summaries, webhooks and human replies through the [integrations](#integrations).
- **Look up a route:** the [endpoint reference](#http-api-reference) lists the available operations.

<a id="conversation-api"></a>

## The conversation API controls work and exposes its state

<a id="messages-and-status"></a>

### Message endpoints send work, read replies and reset the session

- `POST /message` sends a message: `{"content": "Hello, agent!", "type": "user"}`.
  A 200 means the agent started processing the message, or Tendyard queued it (`queued`)
  because the agent is busy; `dispatch_mode` chooses what happens then (see
  [Steer, interrupt and the queue](agents.md#steer-interrupt-and-the-queue)).
- `GET /messages` returns the conversation; `GET /rich-messages` and
  `GET /timeline` return its structured form (see
  [Rich messages and timelines expose structured agent activity](#structured-activity)). `GET /messages` returns every message unless asked
  for a page; the other two, and `GET /tasks`, return the latest 20 tasks; all page back with
  `before` (see [Pagination loads recent tasks before earlier history](#long-conversations)).
- A message that went out but wasn't confirmed (the call timed out, or
  Tendyard was stopping) may have reached the agent: it isn't sent again,
  but leaves the queue with an error.
- `DELETE /messages` clears the conversation (messages, rich messages,
  requests, tasks, timeline, errors and the queue) and restarts the agent
  in a new session. While the agent restarts, messages wait in the queue;
  another restart and opening a session get 409, and so does a restart while Tendyard is stopping. Before the
  restart Tendyard updates Claude Code (`claude update`), Codex (`codex update`), Pi
  (`pi update --self`) and Antigravity CLI (`agy update`) when it launches those CLIs directly, one Tendyard at a time; an update that
  fails or takes over 3 minutes leaves the installed version. To update the CLI without clearing
  the conversation, use [`POST /agent/update`](#updating-the-agent-cli).
- `GET /status` returns the backward-compatible `stable`/`running` status,
  the detailed lifecycle, the transport, `server_id` (a random identifier of
  this instance run, new at every start), `turn` (how many times the agent
  started working), the conversation's `epoch`, the session name, the
  Tendyard version, `agent_session_id` (the agent's own session, which
  [`GET /sessions`](agents.md#earlier-sessions) lists), `capabilities`,
  `pending_requests`, `settings`, `usage`, `limit_stop`, `retry_wait`, `terminal`, `login_required`
  and `agent_cli` (the agent CLI's version and [its update](#updating-the-agent-cli)).
  The lifecycle is `starting`, `ready`, `running`, `restarting`, `exited` or
  `failed`. An agent that exits is `restarting` while Tendyard starts
  it again, until the new agent accepts turns, and `failed` once it gives
  up. `restarting`, `exited` and `failed` don't change with the agent's
  status until the agent is back.
- `GET /tasks` returns the conversation's [tasks](#tasks).
- `GET /title` returns the session's human-readable title.
- `POST /upload` stores a file (up to 100 MB, else 400; a body over 101 MiB
  gets 413 when that much is read) and returns its path, which a message references as
  `@"<path>"`. The file keeps the base name it was sent with, without control
  characters and cut to 255 bytes; a name of `.` or `..` gets 400. A file
  the conversation doesn't refer to is removed after 7 days.

<a id="structured-activity"></a>

### Rich messages and timelines expose structured agent activity

- `GET /rich-messages` returns the structured conversation: thinking, tool
  calls with their results, usage and stable message identifiers, from the
  agent's protocol.
- `GET /timeline` returns normalized session events suitable for export,
  auditing, or building another UI. With `?subagents=true` (Claude Code and
  Codex), the events of the subagents the agent ran follow, read from their
  own logs. Each subagent's events come in turn, starting with a system
  event; each event has its `subagent_id` and, for Claude Code, the
  `parent_tool_use_id` of the Agent tool call that started it. The agent's
  own events only have the subagent's prompt and final answer.
- `GET /timeline/export` streams the whole timeline as JSON Lines, the subagents' events after
  the agent's own with `?subagents=true`: the chat's conversation download.

<a id="tasks"></a>

### Tasks group each prompt with the work it starts

Tendyard groups the conversation into tasks: a task is a message of yours and
the agent's turn on it. Messages you add while it runs (steering) belong to it; the next message
after it ends starts the next task. A task ends when the agent is idle again with no request open.
When answering a request leaves the agent idle, Tendyard waits 3
seconds before ending the task, since the agent usually continues working.

`GET /tasks` lists them, the earliest first, each with:

- `id`: the ID of the message that started it, as in `GET /messages`;
- `number`: its place in the conversation, from 1 (the chat's Task *n*);
- `status`: `running`, `completed`, `failed` (the agent reported an error or
  exited; `errors` says what, also when Tendyard tries a
  [transient error](agents.md#transient-api-errors) again) or `limited` (a
  [usage limit](agents.md#usage-limits) stopped it; `limit` has the stop);
- `prompt` (the start of the message), `started_at` and `ended_at`;
- `reply_id`: the agent's last message of the task;
- `steered`: the IDs of the messages added while it ran.

Each rich message carries the `task_id` of the task it began in, so a client groups the tool calls
and thinking by task without guessing from timestamps; a resumed session's rich messages have none.
Messages restored or opened from before Tendyard started are history: their tasks are completed. The
[state database](agents.md#persistent-sessions) keeps the tasks, and a task that ran when Tendyard stopped is
over after a restart. `/events?sync=1` sends `task_update` when a task starts or changes, and the
chat and the [webhook](#webhooks)'s `task.*` events use the same tasks.

<a id="message-queue"></a>

### The queue holds messages until the agent can take them

Messages sent while the agent is busy wait in a FIFO queue; none is rejected.
The API and the chat UI can show, edit or delete a queued message before it goes out.

- `GET /queue` lists the queued messages.
- `PUT /queue/{id}` edits a queued message and `DELETE /queue/{id}` removes
  it.
- `PUT /queue` with `{"ids": [...]}` reorders the queue. It must list every
  queued message once (409 otherwise).
- `POST /queue/{id}/steer` moves a queued message into the running turn (409
  if no turn is running; the message stays queued).
- If the agent refuses a queued message, Tendyard tries it up to 5 times in
  all, then drops it with an error that quotes it. A message the agent didn't
  answer in time is dropped at once: it may have reached the agent, and
  sending it again could run the task twice.
- With `?sync=1`, `/events` sends a `queue_update` with the whole queue
  whenever it changes, so a client sees what another client queued without
  asking.

<a id="events-and-incremental-sync"></a>

### Clients can resume event streams with an epoch and sequence

`GET /events` streams server-sent events: `message_update`, `status_change`,
`rich_message_update`, `agent_error`, `request_update` and a `heartbeat` every
15 seconds, so clients can detect a lost connection. With `?sync=1` the stream starts with a
`session_sync` event, adds `task_update` and `queue_update`, and every update carries a `seq`;
reconnecting with `&since=<seq>&epoch=<epoch>` replays only what changed. Clients without `sync`
don't get those three events: some (such as agentapi-sdk-go) reject event types they don't know.

With `?sync=1`, events also carry SSE IDs (the end of the replay has the replay's `seq`, later
changes their own), so a plain `EventSource` that reconnects by itself resumes from its
`Last-Event-ID`; put the `epoch` from `GET /status` in the URL. When a message is taken back (a
turn the agent refused to start), the conversation gets a new epoch and the server ends the event
streams: clients reconnect, and with their old epoch get the whole state
again. Opening a session with more than 256 rich messages ends them too, rather than streaming it.

The full replay (a new client, another epoch) holds the latest 20 tasks, not the whole
conversation; the earlier ones are read a page at a time (below). A client that resumes from
before a change the server no longer holds gets the full replay too. With `?sync=1` it comes the
newest task first: the status and errors, then each task's messages and its rich messages, and
what came before the first task last. Without `sync` it keeps the order it always had: the
messages, the status, then the rich messages.

<a id="long-conversations"></a>

### Pagination loads recent tasks before earlier history

An agent that works for months on one conversation builds up about 100 KB a task (its tool calls,
their output, the timeline). Tendyard keeps that bounded:

- `GET /rich-messages`, `GET /timeline` and `GET /tasks` return a page of tasks and what belongs to
  them: without parameters the latest 20, as the full `/events` replay holds them. `GET /messages`
  pages the same way with `before` or `limit`; without either it returns every message, as it
  always did, since the server keeps the messages (they are small) and upstream's clients expect
  them all. `has_more` says earlier tasks exist; pass `next_before` (the ID of the page's first task)
  as `before` for the page before, and `limit` (up to 100) for its size. The page that reaches the
  start also holds what came before the first task.
- With `--state-db`, the server holds the rich messages and the timeline of the latest 100 tasks
  in memory, and reads earlier pages from the file; a restart loads only those. The messages and
  tasks, a few KB a task, stay in memory. Nothing is deleted: `GET /timeline/export` streams the
  whole timeline from the file a part at a time.
- With the state database off, the server holds the whole conversation in memory, as before, and the lists
  page it the same way.
- The chat loads the latest tasks and reads earlier ones as you scroll up; see the
  [chat guide](chat-ui.md#long-conversations).

A client that wants every task reads the pages until `has_more` is false.

<a id="integrations"></a>

## Summaries, webhooks and replies connect external clients

Use [webhooks](#webhooks) to send tasks, requests, messages and heartbeats to a receiver,
the [summary](#watching-many-instances) to monitor several Tendyard instances, and
the [human-reply API](#human-reply-api) to answer the agent through a bot.

<a id="watching-many-instances"></a>

### One summary stream per instance supports fleet monitoring

To display several Tendyard instances in a sidebar or dashboard, read one summary response or stream per
instance:

- `GET /summary` returns the `instance` identity (as in [webhook](#webhooks) events: `id`, `name`,
  `server_id`, host, port, directory, agent and `url`), `status`, `lifecycle` and a `title` from the
  session name or the start of the latest prompt. It also includes the latest [task](#tasks), task
  count, `pending_requests`, the oldest pending `request` (its kind, title and when the agent
  asked), `queued_messages`, `login_required`, `limit_stop`, `retry_wait` and `usage` (context window,
  account limits and, for [Claude Code and Codex](agents.md#context-and-rate-limits) on a subscription,
  the `account` they are). For Claude Code, Codex and Pi it also has `spend`: the API-equivalent cost of the agent's
  sessions in the working directory over the last 24 hours (`day_usd`) and 7 days (`week_usd`),
  worked out from its logs once a minute, the tokens of the same calls (`day_tokens` and
  `week_tokens`: `input`, `output`, `cache_write`, `cache_read` and their `total`), when the amounts
  last changed (`updated_at`), a `scope`, and the hours behind them (`hours`: each of the
  last 25 hours with calls, its start in UTC, `usd`, `tokens` and `models`, the same split by
  model provider and model; the hub's [usage history](hub.md#trends) keeps them for two
  years, behind its [Activity](hub.md#activity) and Trends cards). Tendyard instances of one agent in one directory
  of a machine report the same sessions, with the same `scope`: a client that adds up many counts each scope
  once. Its `update` says whether a client can [update the instance](#updating-through-the-api), and
  how far an update is; `agent_cli` has the agent CLI's version and how far
  [an update of it](#updating-the-agent-cli) is. For Claude Code and Codex, `provider_health` says how each
  [model provider](providers.md) the agent called in the last hour answered, through Tendyard's
  proxy: its `provider`, `requests`, `failures` (no answer, 5xx, 429, an answer that broke off),
  `client_errors` (another 4xx), `first_byte_p50_ms` and `first_byte_p95_ms` (of the latest 100
  answers that weren't failures), `last_success_at` and `last_failure` (`at`, `kind`, `status`, `message`), worked out every
  30 seconds; `GET /settings` has the same in each provider's `health`. `drift` lists the
  [protocol drift](agents.md#protocol-drift): what the agent CLI sent, or its session logs held,
  that this Tendyard doesn't understand since it started, each with its `kind`, `agent`, `version`,
  `key`, `count`, `first_seen` and `last_seen`. It is missing without any; a new key shows at once,
  more sightings at most every 30 seconds. `GET /drift` returns the same list (`drift`, empty
  without any) for the instance's own clients.
- `attention` identifies why the agent needs you, in priority order: `login`, `request` (approval,
  question or plan), `limit` (a usage limit stopped the turn), `exited`, or `none`.
- `GET /events?only=summary` sends `summary_update` on connection and when the summary changes,
  plus heartbeats. It omits messages, so a client can follow dozens of
  instances. Reply text growing doesn't change the summary; task starts and ends, requests, status
  changes and queue changes do. One change sends one `summary_update` with all it changed: a turn's
  end sends the agent stable with its task done. Other `/events` clients don't receive
  `summary_update`.
- `unread` is true when the latest task ended after a client last showed the conversation, and
  `seen_at` says when that was. `POST /tasks/seen` marks the tasks seen for every client of the
  instance; the chat calls it while it shows the conversation. The
  [state database](agents.md#persistent-sessions) keeps it, so an unseen task stays unread after a restart.

To find the instances on a machine, read the registry: while it serves, each instance keeps an
entry in `~/.agentapi/instances` (`--registry-dir`; `--registry=false` turns it off) with its `id`,
`name`, `server_id`, `url` (`--public-url`, else its listen address), PID, directory, agent,
`auth_required` (never the token) and `restarts_in_place` (it restarts in place on SIGUSR2, see
[`agentapi restart`](cli.md#agentapi-restart)) and, on Linux and macOS, `process_start` (when its process
started, as the system counts it). It removes the entry when it stops; an entry whose process is
gone (after a crash) is removed when the registry is listed, also when another process has since
taken its PID (it started at another time). Check that `GET /summary` returns the
entry's `server_id` before using one: another Tendyard may have taken the port.
[`agentapi list`](cli.md#agentapi-list) shows the registered instances with their summaries.

Set `--instance-id` to identify the instance (default `<hostname>:<port>`), `--name` for its display
name (default the working directory's name), and `--public-url` for its address. `PUT /webhook` can
change the ID and URL at runtime.

For a browser client on another origin, add that origin to
[`--allowed-origins`](security.md#allowed-origins). To send an [API token](security.md#api-token-authentication), read the
stream with `fetch` and an `Authorization` header; `EventSource` can't set that header.

<a id="running-a-hub"></a>

#### A hub combines instance monitoring in one workspace

A hub watches many Tendyard instances on any machines it can reach. Run it somewhere that stays up, such as
an always-on workspace, and reach it and the Tendyard instances over a private network such as your own VPN.
The [hub guide](hub.md) covers setup step by step, every state, tokens, troubleshooting and the
hub's API.

```bash
agentapi hub serve --token "$HUB_TOKEN" --instance-token "$AGENTAPI_TOKEN"
```

![The hub: every agent on the left, and the Inbox with what needs you, a card per request](screenshots/hub-desktop.png)

Open `http://<hub>:3290/` on a desktop or a phone and sign in with `--token`. The list shows every
instance: the machines you pinned on top, then those that need you first by group, or the latest change
first; **By machine** puts each machine's agents together in one card, a tab each, in either order.
Each shows its state (the reason it waits, such as an approval or question, a login or a usage
limit; or working, finished a task you haven't seen, idle, unreachable or stopped) with its title,
agent, machine, Tendyard version, queue and usage limit. The tab title counts what needs you. Pick
one to open it in the chat. On a phone the list and the chat take turns.

- Tendyard instances join it with [`agentapi hub join`](#joining-a-hub): their signed `instance.*` events
  add them, and the hub follows each one's [summary stream](#watching-many-instances) from one
  connection. `+` has the join command for a machine, with the hub's address and a join code filled in,
  and a prompt for an agent there; it also adds an instance by its URL (and token). Each row's `⋯`
  menu pins its machine to the top, puts the instance in a group of your own, mutes what it waits for until
  that changes (a login you won't do), or forgets a stopped or unreachable one. The Offline tile
  and filter forget every stopped one at once.
- The gear opens the hub's settings. There you keep [favorite prompts](hub.md#favorites)
  (☆ in the composer of a chat the hub opens inserts one), keep the
  [model providers](hub.md#model-providers) every machine's sessions can switch to, with their
  models' prices from OpenRouter, and
  connect the hub's [GitHub App](hub.md#github-settings).
- ◎ (or `i`) opens [Issues](hub.md#issues), the issue dispatch: the open issues of your
  repositories by stage, the machines whose launchers report (an offline one can be forgotten
  there), and each job's agent, pull request and cost. Machines take issues with
  [`agentapi host`](cli.md#agentapi-host).
- The hub opens an instance through itself (`/i/<id>/...`), sending the instance's API token
  (`--instance-token`, or the one given when it was added) in place of your credentials. The
  browser never holds the instances' tokens or reaches them itself, so no instance needs CORS for
  it.
- It accepts only events signed with the key of the machine they name (each machine gets its own
  when it joins; a hub set up before 6.1 also takes its shared `--secret` until
  `--refuse-shared-secret`), at most 10 minutes old and with a delivery ID, and
  ignores a delivery it already received, because an event names the URL the hub sends an instance
  token to. An event never moves an instance the hub follows, or one added by hand; see the
  [hub guide](hub.md#tokens-and-security) for what one can do.
- An instance the hub can't reach that also missed three heartbeats (3 minutes by default), such
  as one whose workspace was killed, counts as stopped; its next heartbeat brings it back.
- The [Usage page](hub.md#usage-page) adds up the agents' spend, tokens and work time over the last 24 hours and 7 days,
  and its [Activity](hub.md#activity) card shades each day of the last year by work time,
  tokens or spend, as GitHub draws contributions. Its [Trends](hub.md#trends) card has the cost or
  tokens of each day of up to a year, split by agent, machine, provider, model or group, from a
  usage history the hub keeps for two years. Each card folds to its headline.
- It keeps the instances, the favorites, the usage history and the rest of its state
  in one SQLite database next to `--state`, `~/.agentapi/hub/hub.db` by default (`<name>.db` for `--state <name>.json`; readable by its owner only),
  so it knows them after a restart ([Storage, backup and downgrade](hub.md#storage-backup-and-downgrade)).
- `--port` (default 3290) and `--bind` (such as the VPN address) set where it listens. Serve it
  over HTTPS, or only on the private network: signing in sends the token. A sign-in lasts 30 days, or until
  [**Sign out everywhere…**](hub.md#sign-out-everywhere) in the hub's settings; 10 wrong tokens from one address in 10
  minutes refuse it for the rest of them.
  To reach the instances through a VPN client running in userspace, set `HTTP_PROXY` (and
  `HTTPS_PROXY` for `https://` instances) to its SOCKS5 proxy, such as `socks5://127.0.0.1:1055`;
  the hub doesn't read `ALL_PROXY`.
- The hub serves the chat of its own version: run the same Tendyard version on the hub and the
  instances. A row marks an instance older than the hub, and the Usage page counts the versions and
  says how to update the older ones.

<a id="joining-a-hub"></a>

#### Join once to connect this user’s instances on a machine

[`agentapi hub join`](cli.md#agentapi-hub) connects a machine's Tendyard instances
to it without changing how they start, so it also works for Tendyard instances a script starts with fixed
flags, such as a Coder workspace's:

```bash
sudo agentapi update   # the latest release reads the config file
read -rs AGENTAPI_HUB_JOIN_CODE && export AGENTAPI_HUB_JOIN_CODE   # a join code from the hub's page
agentapi hub join http://hub.vpn:3290/hooks --public-url 'http://{ip}:{port}'
```

`join` trades the join code for a key of this machine's own, which both sides derive without
sending it, and writes the hub's webhook (`webhook-url`, `webhook-secret` with that key,
`webhook-events`, `public-url`)
into `~/.agentapi/config.yaml`, which every `agentapi server` of the user reads when it starts, and
applies it to the registered Tendyard instances running now: each sends `instance.heartbeat` to the hub at
once. After a restart (of the workspace, for example), the Tendyard instances send `instance.started` from
the file. `--public-url` is where the hub reaches them; `{port}` and `{hostname}` are filled in for
each, and `{ip}` with the machine's IPv4 address on the route to the hub, which each instance looks
up again while it runs: when DHCP gives the machine another address, the next heartbeat names it and
the hub follows. `agentapi hub status` shows the hub and where each running Tendyard reports;
`agentapi hub leave` removes the hub. With `--allow-update`, the hub can also
[update them](#updating-through-the-api). `join` first sends the hub a signed test event and stops
if the hub doesn't take it (not reached, a sign-in page in front of it, or a refused code); `--no-check` skips that for a hub that doesn't run yet. The
hub's page has the command ready: `+` fills in the hub's address and a new join code, next to a prompt
that has an agent on the machine join it. The hub also logs the command for each of its addresses
when it starts, without a code. `agentapi hub rotate` gives the machine a new key. An agent can do it for you with the
[agentapi-hub-join skill](../skills/agentapi-hub-join/SKILL.md); see the
[hub guide](hub.md#3-join-each-machines-agentapis) to install it.

<a id="updating-through-the-api"></a>

#### Opted-in instances update and restart through the API

A client that watches many Tendyard instances, such as the hub, can update one to the latest release. Only
machines that opt in allow it: start Tendyard with `--allow-update` (or set
`AGENTAPI_ALLOW_UPDATE=true`), or add `allow-update: true` to `~/.agentapi/config.yaml` for every
Tendyard of the user, which `agentapi hub join --allow-update` does. Running Tendyard instances take the
setting when they restart (`agentapi restart --all`).

```bash
curl -X POST localhost:3284/update -H 'Content-Type: application/json' -d '{"when": "idle"}'
```

- `POST /update` installs the latest official release of k1dav-c/agentapi for the machine's OS and
  architecture, then restarts Tendyard in place into it, as [`agentapi restart`](cli.md#agentapi-restart)
  does: the same PID, a new `server_id` and version. The download must match the release's
  `checksums.txt` and run as that version. The request can't choose a version or a URL. A release
  that wouldn't start with this instance's settings or state database fails the update before it
  replaces the program, which stays as it was, and Tendyard goes on serving. Tendyard finds the
  latest release on github.com, not through GitHub's API, whose limit of 60 requests an hour per
  address machines behind one address would reach when the hub updates them together.
- `"when": "idle"`, the default, installs at once and restarts once the agent is idle: no turn
  runs and no request (approval, question or plan) is open. An agent that exited and isn't started
  again counts as idle. Queued messages stay queued and go out after the restart, and so does a
  continuation after a usage limit or a retry of a failed turn that falls due meanwhile. `"now"`
  restarts at once and interrupts the agent.
- With [`--state-db`](agents.md#persistent-sessions), the conversation and the agent's session carry over
  the restart. Without it, the agent resumes its session and the chat reads the conversation back
  from the session's log, as when you open it from the [earlier sessions](agents.md#earlier-sessions); the
  queue, open requests and chosen settings start anew.
- It answers 200 with `"up_to_date": true` when Tendyard runs the latest release already, else 202
  with the `state` and the `target` version. While an update is under way it answers its state,
  and `"now"` hurries it. `DELETE /update` cancels it until it restarts; what it installed stays.
  403 means updates are off, 409 that the instance can't replace its program (see below) or stops, and
  502 that GitHub didn't answer.
- The [summary](#watching-many-instances)'s `update` follows it: `allowed`, `blocked`, the `state`
  (`idle`, `checking`, `downloading`, `waiting`, `restarting`, or `failed` with an `error`), the
  `target`, `keeps_conversation` (it runs with `--state-db`), and `keeps_session` (the agent resumes
  its session after the restart). Every change sends `summary_update`.
- Tendyard instances that share a binary replace it one at a time, under a lock file next to it
  (`.agentapi.lock`). One that finds the binary on disk newer than the one it runs, because another
  updated it, only restarts.

Tendyard never runs `sudo`. It writes the new binary next to the real file behind any symlinks and
renames it over that file, so the user it runs as must be able to write to that directory. Move a
binary in a system directory such as `/usr/local/bin` once to a directory of yours, and leave a
symlink behind:

```bash
mkdir -p ~/.local/bin && cp /usr/local/bin/agentapi ~/.local/bin/agentapi && sudo ln -sf ~/.local/bin/agentapi /usr/local/bin/agentapi
```

Until then the summary's `blocked` says why and gives this command with the actual paths. Running
Tendyard instances notice the move within a minute, without a restart, and `agentapi update` no longer needs
`sudo`.

<a id="updating-the-agent-cli"></a>

#### Opted-in instances update their agent CLI through the API

The same opt-in (`--allow-update`) lets a client update the agent's CLI (Claude Code, Codex, Pi or
Antigravity CLI) and restart the agent on its session into the new version. Tendyard runs the CLI's own update
command; it never chooses a version.

```bash
curl -X POST localhost:3284/agent/update -H 'Content-Type: application/json' -d '{"when": "idle"}'
```

- `agent_cli` in `GET /status`, `status_change` and the [summary](#watching-many-instances) says
  the `version` of the CLI (from its `--version`, read when Tendyard starts and after an update or
  a restart that updates it; empty when unknown, as for `native-demo`) and whether it is
  `updatable`: the agent has an update command (`claude update`, `codex update`,
  `pi update --self`, `agy update`) and Tendyard runs the CLI itself, not a wrapper.
- `POST /agent/update` runs the update command at once, under the lock that the Tendyard instances
  running that CLI take in turn (up to 3 minutes). With `"when": "idle"`, the default, it then
  waits until no turn runs and no request is open, and queued messages wait for the restarted agent;
  `"now"` restarts at once and interrupts the agent. The restart keeps the conversation and resumes
  the agent's session; the update isn't run again for it. A CLI whose version didn't change isn't
  restarted, and an agent restarted meanwhile (Explorer → Restart, a resumed session) already runs
  the new version.
- It answers 202 with `agent_cli`. Its `update` follows the update: `state` (`updating`, `waiting`,
  `restarting`, `done`, or `failed` with an `error`: the end of the update command's output, or why
  the agent didn't restart), `when`, the versions `from` and `to` (`to` is empty until known; `done`
  with `from` equal to `to` means the CLI was up to date) and `at`, when the state last changed.
  Every change sends `status_change` and `summary_update`.
- 403 means updates are off; 409 that the agent isn't updatable, Tendyard stops, or an update is
  under way. A `"now"` while one waits for the agent hurries it instead (202).
- `DELETE /agent/update` cancels an update that waits for the agent: its state is `failed`, saying
  it was cancelled. The new version stays installed, and the agent starts it when it next restarts.
  An update that runs the command or restarts the agent can't be cancelled (409).

<a id="webhooks"></a>

### Signed webhooks deliver agent events to a receiver

Tendyard POSTs JSON events to `--webhook-url`, for example to a dashboard monitoring several agents.
It sends only `run.status_changed` by default. Select events with `--webhook-events` by type
(`task.completed`), group (`task.*`) or all events (`*`):

| Event | Sent when | `data` |
| --- | --- | --- |
| `run.status_changed` | The agent changes between `running` and `stable` | `status`, `previous_status`, `server_id`, `agent_type`, `transport` |
| `instance.started`, `instance.heartbeat`, `instance.stopped` | Tendyard starts, every `--webhook-heartbeat` (60s) and when `PUT /webhook` points the webhook at a new URL, and shuts down | What the agent does: `status`, `lifecycle`, `session_name`, `pending_requests`, `queued_messages`, and `agent_session_id`, `login_required`, `limit_stop`, `retry_wait`, `usage`, `settings` when set; `heartbeat_seconds`, how often the heartbeat comes (missing when it is off) |
| `task.started` | A [task](#tasks) starts: a message of yours reaches the agent | The task as `GET /tasks` has it: `id` (the message's), `status`, `prompt`, `started_at` |
| `task.completed`, `task.failed` | The [task](#tasks) ends: `completed`, or `failed` and `limited` (`task.failed`) | The task with `status`, `ended_at`, `duration_seconds`, the agent's last message (`reply`, `reply_id`), `steered`, `errors`, `limit`, `session_name`, and for Claude Code, Codex and Pi its API-equivalent `cost` (see [Session costs](agents.md#session-costs)) |
| `request.opened`, `request.closed` | An approval, question or plan (the request as `GET /requests` has it) opens or closes | The request |
| `login.required`, `login.completed` | The agent needs a login, or no longer does | `agent`, `message`, `command` to run |
| `limit.stopped`, `limit.cleared` | A usage limit stopped a turn, or the stop is over | `message`, `stopped_at`, `resets_at`, and `continue_at` when a continuation is scheduled |
| `agent.error` | The agent reported an error or a warning | `message`, `level`, `time` |
| `message.created` | A message of yours or a final message of the agent's | `id`, `role`, `content` (cut at 64 KiB, with `truncated`), `time` |
| `tool.completed` | A tool call returned | `tool_use_id`, `name`, `input`, `result` and `is_error`, each cut at 4 KiB |
| `insights.batch` | Every 5 minutes, only to a hub (a signed webhook with `instance.*` events), whatever `--webhook-events` says | The [insights](hub.md#insights) counted since the last one: `rows`, each a UTC `day`, an event `name` with its `surface`, `device`, `framed`, `agent`, `result`, `variant`, `error`, a `count`, and `sum_ms` and `buckets` for a duration. Sent outside the queue; the hub answers `{"enabled"}` |
| `tasks.batch` | A second after a task starts or ends, only to a hub, as `insights.batch` | The [task cards](hub.md#tasks) the hub hasn't taken: `tasks`, at most 100, each with its `id`, `started_at`, `ended_at`, `status`, `prompt`, the last `reply` (cut at 64 KiB, with `reply_cut`), `errors`, `cost`, `session_id` and `session_name`. Sent outside the queue, and again until the hub answers `{"enabled"}`; none while that is false |
| `git.repos` | 10 seconds after the start, then every 10 minutes, only to a hub, as `insights.batch`; `--report-git-repos=false` sends one without any | The [git repositories](hub.md#git-repositories) around the working directory: `repos`, at most 200, the last used first, each with its `name` (the origin's owner and name), `host`, `path`, `branch` and `used_at`. Sent outside the queue, and again a minute after a hub that didn't take it |

Every event names the instance it comes from, so one receiver can tell many apart:

```json
{
  "id": "unique-delivery-id",
  "type": "task.completed",
  "created_at": "2026-10-22T12:00:00Z",
  "instance": {
    "id": "my-host:3284",
    "server_id": "agentapi-run-id",
    "hostname": "my-host",
    "port": 3284,
    "pid": 4242,
    "cwd": "/home/me/project",
    "agent_type": "claude",
    "transport": "native",
    "agentapi_version": "1.0.0",
    "url": "https://agent.example.com",
    "workspace_url": "https://coder.example.com/@me/dev"
  },
  "data": {
    "id": 4,
    "prompt": "Fix the failing test",
    "started_at": "2026-10-22T11:58:30Z",
    "ended_at": "2026-10-22T12:00:00Z",
    "duration_seconds": 90,
    "status": "completed",
    "reply_id": 5,
    "reply": "Fixed: the test compared times in two time zones.",
    "cost": {"usd": 0.42, "tokens": {"input": 12, "cache_read": 81000, "cache_write": 4200, "output": 1900}, "calls": 6},
    "session_name": "Fix the failing test"
  }
}
```

The instance `id` is `--instance-id`, by default `<hostname>:<port>`, and `name` is `--name`, by
default the working directory's name. `url` is `--public-url`, where the receiver can reach this
Tendyard to open its chat or call its API, and `workspace_url` the Coder workspace it runs in, if
any. Messages and tool calls from before Tendyard started, or of a session it opened from the
agent's history, are not sent again.

```bash
agentapi server \
  --webhook-url https://dashboard.example.com/agentapi/events \
  --webhook-events 'task.*,request.*,login.*,limit.*,instance.*' \
  --webhook-secret "$WEBHOOK_SECRET" \
  --public-url https://agent.example.com \
  -- claude
```

Each request includes `X-AgentAPI-Delivery`, `X-AgentAPI-Event`, `X-AgentAPI-Timestamp` and
`X-AgentAPI-Instance` headers. With `--webhook-secret`, `X-AgentAPI-Signature-256` signs it:
`sha256=` and the hex HMAC-SHA256, keyed with the secret, of the timestamp, a `.` and the body. A
receiver checks it, and that the timestamp is recent, before trusting the event:

```python
expected = "sha256=" + hmac.new(secret, f"{timestamp}.".encode() + body, hashlib.sha256).hexdigest()
valid = hmac.compare_digest(expected, signature) and abs(time.time() - int(timestamp)) < 300
```

Events are delivered in order, one at a time. Network errors, timeouts, redirects and HTTP 5xx,
408 or 429 responses trigger retries after 1, 2, 4… seconds, capped at 30 seconds. Other 4xx
responses aren't retried. A redirect isn't followed, so a sign-in page in front of the receiver
doesn't count as a delivery; the log names where it pointed. Each delivery allows
`--webhook-max-attempts` (3) attempts, each with a `--webhook-timeout` (10s) timeout; exhausted
deliveries are logged and discarded.

The queue holds 1,024 events and drops new ones when full. A receiver that misses events should
read the current state from the API or the next heartbeat. On shutdown, Tendyard waits up to
2 seconds to deliver `instance.stopped`.

An optional Go `text/template` (`--webhook-payload-template`) reshapes the body for the receiver,
such as a chat service's incoming webhook. Available fields are `.ID`, `.Type`, `.CreatedAt`,
`.Instance` and `.Data` (the event's data with its JSON field names, such as `{{.Data.prompt}}`), and
for `run.status_changed` `.ServerID`, `.Status`, `.PreviousStatus`, `.AgentType` and `.Transport`.
A template that uses another field is refused at startup and by `PUT /webhook`, since it would fail
every delivery.

All flags have `AGENTAPI_` environment variables (`AGENTAPI_WEBHOOK_URL`, `AGENTAPI_WEBHOOK_EVENTS`
with the events separated by spaces, `AGENTAPI_WEBHOOK_SECRET`, and so on). `GET /webhook` shows the
configuration (whether a secret is set, never the secret) and `PUT /webhook` changes it without a
restart; its `events`, `secret`, `heartbeat_seconds`, `instance_id` and `public_url` are kept when
left out. Its `public_url` may hold `{port}`, `{hostname}` and `{ip}`, and `GET /webhook` returns it as set; the
events and the summary fill them in.

The Explorer's Webhook tab configures the receiver URL, event groups, signing secret, instance ID,
heartbeat and public URL. **Delivery and payload** contains the timeout, attempt count and template.
You can configure a webhook here even if Tendyard started without one.

Changes made here or through `PUT /webhook` last until Tendyard restarts. With
[`--state-db`](agents.md#persistent-sessions), they survive restarts unless different webhook flags override
them. **Send test event** (`POST /webhook/test`) sends one signed `webhook.test` event to the saved
URL, regardless of the event selection, and shows the receiver's response. A webhook changed here
doesn't move the [model providers](providers.md#define-providers-locally-or-share-them-from-the-hub)'
sync: providers come only from the hub Tendyard started with or that `agentapi hub join` wrote.

![The Explorer's Webhook tab: the receiver URL, event groups, signing secret, instance ID, heartbeat and public URL](screenshots/explorer-webhook.png)

The run-status event, which Tendyard sends when `--webhook-events` isn't given:

```json
{
  "id": "unique-delivery-id",
  "type": "run.status_changed",
  "created_at": "2026-07-26T12:00:00Z",
  "instance": {"id": "my-host:3284", "server_id": "agentapi-run-id", "agent_type": "claude", "transport": "native"},
  "data": {
    "server_id": "agentapi-run-id",
    "status": "stable",
    "previous_status": "running",
    "agent_type": "claude",
    "transport": "native"
  }
}
```

<a id="human-reply-api"></a>

### Handoffs turn pending requests into replies from another client

Another client, such as a chat bot, can answer the agent without the web UI. While the agent waits
for you, `GET /handoff` returns what it waits on, with an `id` and a `kind`: the oldest pending
request (`request`) or else its latest response (`message`). Otherwise it returns `{"request": null}`.

`POST /handoff/reply` with that `request_id`, a unique reply `id` and the `content` answers it. A
reply to a response is sent as a normal user message, the way `POST /message` sends one: if the
agent got busy meanwhile, it waits in the [queue](#message-queue). A reply to a request answers it
as described under [Requests](agents.md#requests-approvals-questions-and-plans). The `outcome` is `applied`, `queued` (the reply waits in the queue
and goes out once the agent can take it), `superseded` (no longer open, for example because it was
answered in the web UI), `invalid` (the reply doesn't fit; it stays open) or `uncertain`, and
nothing is answered twice. Combined with the webhooks above, an integration can tell you when the
agent stops and pass your answer back.

## HTTP API reference

The server describes its API with OpenAPI: [openapi.json](../openapi.json) in this repository,
`/openapi.json` on a running server, and a documentation UI at `/docs`. It listens on port 3284 by
default.

### Conversation

| Endpoint | Description |
| --- | --- |
| `GET /messages` | Every message of the conversation; with `before` or `limit`, those of a page of tasks ([Pagination loads recent tasks before earlier history](#long-conversations)) |
| `POST /message` | Send a message, or queue it while the agent is busy; `dispatch_mode` is `queue` (default), `steer` or `interrupt` |
| `DELETE /messages` | Clear the conversation and the queue, and restart the agent in a new session |
| `GET /rich-messages` | The structured conversation: thinking, tool calls with results, usage; paged as `GET /messages` |
| `GET /timeline` | Normalized session events, for export or another UI, paged as `GET /messages`; `?subagents=true` adds the subagents' |
| `GET /timeline/export` | The whole timeline as JSON Lines, streamed; `?subagents=true` adds the subagents' |
| `GET /status` | Status, lifecycle, server ID, turn, epoch, session name, version, the agent's session ID, capabilities, pending requests, settings, usage, usage limit stop, retry wait, terminal, login, the agent CLI's version and update |
| `GET /title` | The session's human-readable title |
| `GET /events` | Server-sent events; `?sync=1` for incremental replay on reconnect, and task and queue updates; `?only=summary` for the summary alone |
| `GET /summary` | What a client that watches many Tendyard instances shows of this one: instance, status, attention, title, latest task, requests, queue, usage; see [One summary stream per instance supports fleet monitoring](#watching-many-instances) |
| `GET /drift` | The [protocol drift](agents.md#protocol-drift): what the agent CLI sent, or its session logs held, that this Tendyard doesn't understand, by agent, version, kind and key |
| `GET /tasks` | The conversation's [tasks](#tasks), the latest 20 by default: each message of yours and the agent's turn on it |
| `POST /tasks/seen` | Mark the tasks seen for every client: the summary's `unread` is false until a task ends again |
| `GET /workspace` | The Coder workspace URL, when Tendyard runs in one |

### Queue

| Endpoint | Description |
| --- | --- |
| `GET /queue` | The messages waiting for the agent |
| `PUT /queue` | Reorder the queue (`{"ids": [...]}`, every queued message once) |
| `PUT /queue/{id}`, `DELETE /queue/{id}` | Edit or remove a queued message |
| `POST /queue/{id}/steer` | Move a queued message into the running turn |

### Agent control

| Endpoint | Description |
| --- | --- |
| `POST /interrupt` | Stop the running turn |
| `GET /requests`, `GET /requests/{id}` | The requests the agent waits on (approvals, questions, plans) and the recently closed ones |
| `POST /requests/{id}/respond` | Answer a request: `option_id`, or `answers` keyed by question, with optional `text`. The chat adds `X-Tendyard-Client: <phone\|desktop>,<framed\|standalone>` for the [insights](hub.md#insights)' wait times |
| `GET /settings`, `PUT /settings` | The permission mode, model, reasoning effort, [model provider](providers.md) and [account](agents.md#accounts), with the values they can take (each provider's health of the last hour; whether each account is signed in, and when its usage limit resets); PUT changes the ones in its body. An account change starts the agent again on the same session (409 during a turn); while the agent waits for a login, only the account can change, and GET lists only the accounts |
| `POST /accounts` | Create an [account](agents.md#accounts) for the agent (Claude Code, Codex), as `agentapi account add` does, without signing it in or switching to it: the account, what it shares and the command that signs it in (without a `name`, it picks one; 400 for an invalid name or an agent without accounts, 409 when it exists) |
| `POST /compact` | Compact the agent's context (Codex, Pi) |
| `POST /login/retry` | Check the agent's login again now, while `login_required` is reported (409 when no login is needed) |
| `POST /limit/continue`, `DELETE /limit/continue` | Continue a turn stopped by a usage limit, now or at the reset; cancel a scheduled continuation |
| `DELETE /limit` | Forget a usage limit stop, so the queued messages go out |
| `POST /retry`, `DELETE /retry` | Try a turn that failed on a transient API error again now; cancel the retry, so the queued messages go out |
| `GET /sessions` | The agent's sessions in its working directory (Claude Code, Codex, Pi), with what each cost and the total, by model, hour and [model provider](agents.md#session-costs) (named) |
| `GET /cost` | What the open session cost, and its model calls (Claude Code, Codex, Pi) |
| `GET /spend/history?days=&from=&before=` | What the sessions in the working directory spent each UTC day with calls, by model provider and model, as far back as the logs go and `days` asks (731 by default, at most 3660), with the summary's `scope`; with `from`, the calls from the start of its hour on only (said back as `from`), with `before`, those of the hours before it only. The hub reads it once per scope for its [usage history](hub.md#trends), and for the hours it missed (Claude Code, Codex, Pi) |
| `GET /subagents`, `GET /subagents/{id}` | The subagents the agent ran in its session, and one's task and messages (Claude Code, Codex) |
| `POST /sessions/{id}/resume` | Open one of them, or a copy of it (`{"fork": true}`), in place of the conversation |
| `POST /agent/update`, `DELETE /agent/update` | [Update the agent's CLI](#updating-the-agent-cli) and restart the agent on its session, once it is idle or now (`--allow-update`); cancel an update that waits |

### Terminal and files

| Endpoint | Description |
| --- | --- |
| `GET /terminal` | The shell's output as server-sent events (unless `--terminal=false`) |
| `POST /terminal/input`, `POST /terminal/resize` | Type into the shell; set its size |
| `GET /terminal/ws` | The shell over a WebSocket: its output, keys and size, as JSON messages (the chat's terminal; see [Terminal](agents.md#terminal)) |
| `GET /files/content` | A file in the agent's working directory or the temporary directory, cut at 1 MiB |
| `GET /files/diff` | The file's uncommitted changes against HEAD; an untracked file shows as added |
| `GET /files/preview` | An HTML file with the files it refers to inlined, for a sandboxed iframe |
| `GET /files/image` | An image file in the agent's working directory or the temporary directory (raster images judged by content, and SVG) |
| `GET /files/pdf` | A PDF file in the agent's working directory or the temporary directory, up to 50 MiB (413 above), for the file viewer's preview; ranges are answered |
| `GET /files/find` | The files below the working directory whose path ends with the one given, ignoring case |
| `GET /git/changes` | The working directory's git repository: branch, upstream, likely base branch, and the uncommitted changes (staged, unstaged, untracked, conflicted), at most 1,000; `can_draft` says whether `POST /git/draft` works |
| `POST /git/draft` | `{"kind": "commit"}` (`"staged_only": true` for the staged changes) or `{"kind": "pr"}`: the agent's CLI, run once headless, drafts a commit message (`text`) or a pull request's `title` and `body` from the changes. Claude Code and Codex only (501 otherwise); 400 outside a repository, without changes, or for a pull request without a base branch; 409 while another draft runs, 502 when the CLI fails, 504 after 90 seconds. See [Security](security.md#drafts-run-the-agents-cli) |

### Uploads

| Endpoint | Description |
| --- | --- |
| `POST /upload` | Store a file (up to 100 MB) and return its path, for `@"<path>"` in a message |
| `GET /uploads/{checksum}/{name}` | An uploaded image (PNG, JPEG, GIF, WebP or BMP, judged by content), for the chat |

### Integration endpoints

| Endpoint | Description |
| --- | --- |
| `GET /handoff`, `POST /handoff/reply` | The [human-reply API](#human-reply-api): what the agent waits on, and an answer to it |
| `GET /webhook`, `PUT /webhook` | Read or change the [webhook](#webhooks): its URL, events, secret, heartbeat and instance |
| `POST /hub/key/offer`, `POST /hub/key` | How the hub [gives the machine its own key](hub.md#machines): the first makes a key pair and returns its public key, the second trades the hub's join code for the key and writes it to the config file. 409 says why the machine can't get one |
| `POST /webhook/test` | Send a `webhook.test` event to the webhook URL once, and return the receiver's answer |
| `POST /insights` | The chat's [insights](hub.md#insights): `{"events": [{"name", "device", "framed", "variant", "result", "error", "agent"}, …]}`, at most 200, each one of the vocabulary's (`lib/insights`) with only what it allows, never text. Counted by day and sent to the hub with the next `insights.batch`; answers `{"enabled"}`, false (the events dropped) without a hub or while the hub's insights are off. 400 for an event, property or value outside the vocabulary |
| `POST /update`, `DELETE /update` | [Update Tendyard](#updating-through-the-api) to the latest release and restart it in place, once the agent is idle or now (`--allow-update`); cancel an update until it restarts |

### Authentication

| Endpoint | Description |
| --- | --- |
| `GET /auth/session` | Whether the API needs a token, and whether the caller has one (no credentials needed) |
| `POST /auth/session`, `DELETE /auth/session` | Sign a browser in with the token (session cookie), or sign it out |

The chat itself is served at `/chat/` (and `/chat/embed`).
