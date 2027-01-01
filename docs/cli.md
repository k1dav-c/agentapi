# CLI reference

English | [繁體中文](cli.zh-TW.md)

The `agentapi` CLI starts agents, connects machines to a hub and maintains running instances.
Choose the command by the role you need:

- **Run an agent:** `server` starts its API and chat; `account` manages the accounts Claude Code and
  Codex can switch between.
- **Coordinate machines:** `hub` monitors instances and dispatches issues; `host` runs the worker launcher;
  `mcp` lets an agent look earlier tasks up on the hub.
- **Maintain instances:** `list`, `restart` and `update` inspect or replace running servers.

Each command below lists its flags; [resource measurements](#resource-usage) follow the command reference.

## `agentapi server`

Start an HTTP server to control an agent. To pass startup arguments to the agent, place the full
agent command after the `--` separator.

```bash
agentapi server -- claude --allowedTools "Bash(git*) Edit Replace"
```

The agent is Claude Code, Codex, Pi or Antigravity CLI (see [Agents](../README.md#agents)):

```bash
agentapi server -- codex -a on-request
agentapi server -- pi
agentapi server -- agy
```

### Flags

Flags can also be set with environment variables: `AGENTAPI_` and the flag's name in capitals, with
`_` for `-` (`AGENTAPI_ALLOWED_HOSTS`). Lists are comma-separated in a flag and space-separated in a
variable.

You can also set flags by name in `~/.agentapi/config.yaml`; `--config` selects another file.
Command-line flags and environment variables override the file. Unknown settings and unreadable
files are logged and ignored, so the agent still starts. [`agentapi hub join`](#agentapi-hub)
writes this file. Keep it readable by its owner only (`chmod 600`) when it holds a secret.
A leading `~` in a file or directory setting expands to the home directory, regardless of where
the setting comes from. In the config file, `state-db` and `pid-file` paths must contain `{port}`
so servers don't share a file; `{hostname}` is also expanded. Without `{port}`, the server logs a
warning and ignores that setting. Flags and environment variables can still set either path.
Conversations are kept without a `state-db` setting, in a
[state database per instance](agents.md#persistent-sessions) by default; `state-db: off` (or `""`) turns it
off.

```yaml
webhook-url: http://hub.vpn:3290/hooks
webhook-secret: s3cret
webhook-events: [instance.*, task.*, request.*]
public-url: http://dev-1.vpn:{port}
```

| Flag | Default | Description |
| --- | --- | --- |
| `-t`, `--type` | from the agent command | Agent type: `claude`, `codex`, `pi`, `agy` or `native-demo`; see [Agents](../README.md#agents) |
| `-p`, `--port` | `3284` | Port to listen on |
| `--bind` | all interfaces | Address to listen on; see [Bind address](security.md#bind-address) |
| `--state-db` | `~/.agentapi/state/<port>-<agent>-<directory>.db` | SQLite file that keeps the conversation and resumes the agent's session; `{port}` and `{hostname}` are filled in; `off` turns it off; none by default on `--port 0`; see [Persistent sessions](agents.md#persistent-sessions) |
| `--terminal` | `true` | Shell in the agent's working directory for the chat; see [Terminal](agents.md#terminal) |
| `--auto-continue` | `false` | Continue a turn stopped by a usage limit once the limit resets; see [Usage limits](agents.md#usage-limits) |
| `--account-auto-switch` | `true` | When a usage limit stops Claude Code or Codex, start it again on the next signed-in [account](#agentapi-account) that isn't limited, on the same session, and continue the turn there; without one, `--auto-continue` applies; see [Accounts](agents.md#accounts) |
| `--retry-delays` | `30s,1m,2m,5m*12` | Waits before a turn that failed on a transient API error is tried again, one per retry (`5m*12`: twelve times); `off` turns retries off; see [Transient API errors](agents.md#transient-api-errors) |
| `--prices` | | JSON file of model prices per million tokens, which add to or replace the built-in ones; see [Session costs](agents.md#session-costs) |
| `-I`, `--initial-prompt` | | First message for the agent; read from stdin when piped |
| `-W`, `--term-width`, `-H`, `--term-height` | | Deprecated and without effect: the PTY transport's terminal size |
| `--api-token` | off | Require a Bearer token; without a value, a random token is generated and printed; see [API token authentication](security.md#api-token-authentication) |
| `-a`, `--allowed-hosts` | `localhost`, `127.0.0.1`, `[::1]` | Accepted `Host` names besides IP addresses, `*` for any; see [Allowed hosts](security.md#allowed-hosts) |
| `-o`, `--allowed-origins` | `http://localhost:3284`, `http://localhost:3000`, `http://localhost:3001` | Origins allowed to call the API from a browser, `*` for any; see [Allowed origins](security.md#allowed-origins) |
| `--webhook-url` | | URL the webhook events are POSTed to; see [Webhooks](api.md#webhooks) |
| `--webhook-events` | `run.status_changed` | Events to send: types, groups (`task.*`) or `*` |
| `--webhook-secret` | | Secret that signs every delivery (`X-AgentAPI-Signature-256`) |
| `--webhook-heartbeat` | `60s` | How often `instance.heartbeat` is sent; `0` turns it off |
| `--instance-id` | `<hostname>:<port>` | Identifies this instance in `GET /summary` and every webhook event; see [Watching many instances](api.md#watching-many-instances) |
| `--name` | the working directory's name | What clients that watch many Tendyard instances call this one |
| `--registry` | `true` | Keep an entry in the registry directory while serving; see [Watching many instances](api.md#watching-many-instances) |
| `--registry-dir` | `~/.agentapi/instances` | Registry directory |
| `--public-url` | | URL this instance is reached at, in `GET /summary` and every webhook event; `{port}` and `{hostname}` are filled in, and `{ip}` with the machine's IPv4 address on the route to the webhook URL (without one, its first private, then CGNAT, address), looked up again at most every 30 seconds while it runs; when none is found the last one stays |
| `--config` | `~/.agentapi/config.yaml` | Settings file: flags by name, below flags and variables |
| `--allow-update` | `false` | Let API clients, such as the hub, update Tendyard to the latest release, which then restarts in place, and update the agent's CLI, which restarts the agent on its session; see [Updating through the API](api.md#updating-through-the-api) and [the agent CLI](api.md#updating-the-agent-cli) |
| `--report-git-repos` | `true` | Tell the hub this Tendyard joined which git repositories are around the working directory and up to three levels below it: owner and name, path, branch and when it was last used, no file contents; see [git repositories](hub.md#git-repositories) |
| `--webhook-timeout` | `10s` | Timeout of each delivery attempt |
| `--webhook-max-attempts` | `3` | Delivery attempts |
| `--webhook-payload-template` | | Go `text/template` for the POST body |
| `-c`, `--chat-base-path` | `/chat` | Base path of the chat UI |
| `--pid-file` | | File to write the server's process ID to, for shutdown scripts; `{port}` and `{hostname}` are filled in |
| `--log-level` | `info` | Least important level to log: `debug`, `info`, `warn` or `error` |
| `-P`, `--print-openapi` | | Print the OpenAPI schema and exit |

Tendyard logs to standard output, one `time=… level=… msg=…` line per entry. `--log-level debug`
(or `AGENTAPI_LOG_LEVEL`, or `log-level` in the config file) adds what it logs for troubleshooting,
such as the agent's command line, its login checks and the reads that worked (`GET`, `HEAD` and
`OPTIONS` requests below 400, which `info` leaves out because clients poll `GET /status`); `warn` and
`error` leave out the routine lines. An unknown level stops the server before it starts.

## `agentapi update`

Update the Tendyard binary to the latest release from GitHub.

```bash
agentapi update            # download and install the latest version
agentapi update --check    # only check if an update is available
agentapi update --force    # update even if already at the latest version
agentapi update --restart  # then restart the running instances into it
agentapi update --restart --allow-update  # and let a hub update them from now on
```

Release binaries are verified against the release's `checksums.txt` SHA-256 manifest before the
running executable is replaced. An update is rejected if the manifest is missing, malformed, or does
not match the download, or if the download doesn't run as the release's version. The binary is
replaced under the lock file that [updates through the API](api.md#updating-through-the-api) take too.
The release lookup gets 1 minute; waiting for the lock, the download and the replacement get 10.

Running Tendyard instances keep the old version until they restart. `--restart` restarts the ones that run
the binary it replaced, as [`agentapi restart --all`](#agentapi-restart) does, and restarts them
when the binary is already up to date too: another update may have replaced it. Under `sudo` (an
install in `/usr/local/bin`), it restarts the Tendyard instances of the user who ran `sudo`, from that user's
registry. The hub isn't one of them: restart it with its service manager, such as
`systemctl restart agentapi-hub`.

`--allow-update` also writes `allow-update: true` into the config file (`--config`, by default
`~/.agentapi/config.yaml` of the user who ran `sudo`, which stays theirs), before `--restart`, so
the restarted Tendyard instances take updates from a [hub](hub.md#updating-from-the-hub) from then on.
It keeps the rest of the file, as `agentapi hub join --allow-update` does. With `--check` it writes
nothing.

## `agentapi restart`

Restart running Tendyard instances in place, for example after an update replaced the binary:

```bash
agentapi restart 3285 3286  # the instances on these ports
agentapi restart --all      # every instance of yours on this machine
```

`agentapi restart` finds them in the [registry](api.md#watching-many-instances) and sends each SIGUSR2.
Each instance checks the program at its original path before restarting. It first runs it with
`--version`, then validates the arguments and environment it will use: flags, `AGENTAPI_*`
variables, config file, agent arguments and a writable state database. If either check fails
(for example, the new release rejects a setting), the instance logs the reason and keeps serving.
`agentapi restart` reports that it is still running as before. Otherwise it stops as for a shutdown (the agent is interrupted and closed, the
state database written, the registry entry removed, and the webhook sends `instance.stopped`), then
runs the same path again with the same arguments and environment, in the same process. Its PID
stays, so a PID file and a parent shell that waits for it, such as a Coder workspace's start
script, stay valid, and its output goes to the same place. The command waits until each instance
answers on its port again with a new `server_id`, and prints its new version.

- With a state database (the default), the conversation stays and the agent resumes its
  session. With it off, the agent resumes its session too: the restart
  carries the session's ID to the new program, which reads the conversation
  back from the session's log, as when you open it from the
  [earlier sessions](agents.md#earlier-sessions). Claude Code, Codex and Pi only. The
  queue, open requests, chosen settings and a usage-limit stop or retry wait
  start anew, and the `--initial-prompt` isn't sent again. A session whose
  log is gone starts anew, with a warning in the chat.
- Only your own Tendyard instances restart, and only when the registry entry names a
  running `agentapi server`. Under `sudo`, they are those of the user who ran
  `sudo`.
- The instance this command runs under, if any (an agent that runs
  `agentapi update --restart`), restarts last. Restarting it closes the
  agent, which can end the command.
- `--registry-dir` reads another registry, and `--timeout` (default `1m`)
  bounds the wait for each one.
- Not available on Windows.

## `agentapi list`

List the Tendyard instances running on this machine from the [registry](api.md#watching-many-instances), with
what each `GET /summary` says: idle, working, what it needs from you (`needs request`), and an
unread task.

```bash
agentapi list
NAME      AGENT   STATE                  URL                    TITLE
api       claude  needs request, unread  http://localhost:3284  Fix the failing test
frontend  codex   working                http://localhost:3285  Add the settings page
```

`--json` prints the entries and summaries as JSON, `--registry-dir` reads another directory, and
`--api-token` (or `AGENTAPI_API_TOKEN`) is sent to the instances that need a token.

## `agentapi account`

Manage the subscription accounts Claude Code and Codex can run on; see
[Accounts](agents.md#accounts). Each account is a directory in `accounts/` beside the config file
(`~/.agentapi/accounts/<agent>/<name>`); `--config` selects another config file, and so another
directory. `default` is the agent's own directory and is always there.

```bash
agentapi account add codex work
The codex account work is /home/me/.agentapi/accounts/codex/work.
Shared with /home/me/.codex: sessions, archived_sessions, history.jsonl, session_index.jsonl, config.toml, AGENTS.md, skills.

Sign it in yourself:

  CODEX_HOME=/home/me/.agentapi/accounts/codex/work codex login --device-auth

--device-auth signs in with a code on any device; `codex login` opens a browser on this machine.

agentapi account list
AGENT   ACCOUNT  SIGNED IN  LOGIN                       DIRECTORY
claude  default  yes        me@example.com (Example)    /home/me/.claude
codex   default  yes        me@example.com (plus)       /home/me/.codex
codex   work     yes        me@work.example.com (team)  /home/me/.agentapi/accounts/codex/work
```

- `add <claude|codex> [name]` creates the account's directory with links to what the accounts share,
  and prints the command that signs it in. Names use letters, digits, `.`, `_` and `-`, start with a
  letter or digit, and are at most 64 characters long; without one the account is `account-<n>`. The history
  the links point to is created in the default directory if it isn't there yet. Running `add` again
  links what the default directory has gained since and keeps what the account has of its own: an
  agent that saves a shared file anew (Claude Code may rewrite `settings.json`) replaces the link with
  the account's own copy, which `add` names. Remove it and run `add` again to share the default's.
  The server also links what is missing before it starts the agent on an account.
  The chat's **Add account…** (`POST /accounts`) creates a new account the same way.
- `list [claude|codex]` shows each account and whether its credentials are there: the credentials
  file (`.credentials.json`, `auth.json`), or for Claude Code on macOS, whose credentials are in the
  keychain, the account named in `.claude.json`. It doesn't check that they still work. **LOGIN** is who the
  account is signed in as, from `.claude.json` or the ID token in `auth.json`, and `-` for an API
  key. `--json` prints the accounts by agent as JSON.
- `remove <claude|codex> <name>` removes the account's directory, its credentials included. The
  links in it go, not the shared logs and settings they point to. A server whose agent runs on the
  account starts it on `default` next time. `default` can't be removed.

## `agentapi hub`

Run a hub that watches many Tendyard instances, or connect this machine's Tendyard instances to one; see
[Running a hub](api.md#running-a-hub) and [Joining a hub](api.md#joining-a-hub).

```bash
agentapi hub serve --token "$HUB_TOKEN" --instance-token "$AGENTAPI_TOKEN"
agentapi hub join http://hub.vpn:3290/hooks --code "$JOIN_CODE" --public-url 'http://{ip}:{port}'
agentapi hub status
agentapi hub rotate
agentapi hub leave
agentapi hub restore ~/.agentapi/hub/backups/hub-20261218T030000Z.db
```

`serve` runs the hub: `--token` (or `AGENTAPI_HUB_TOKEN`) is what you sign in with (`--no-token`
instead skips signing in, for a hub behind a sign-in of its own such as a Coder workspace app),
`--instance-token` (or
`AGENTAPI_HUB_INSTANCE_TOKEN`, else `AGENTAPI_API_TOKEN`) is sent to them. `--state` keeps the
instances, `--port` and `--bind` set where it listens, `--allowed-hosts` the names browsers may
open it by (any without it), and `--log-level` (or
`AGENTAPI_HUB_LOG_LEVEL`) how much it logs. For the [issue dispatch](hub.md#issues),
`--dispatch-token` (or `AGENTAPI_HUB_DISPATCH_TOKEN`) is the token a client (a GitHub workflow's
runner) calls `POST /api/dispatch` with, and nothing else; the hub keeps its GitHub App in its
database next to `--state` (`hub.db` for the default `instances.json` and `<name>.db` for
`<name>.json`), and the deprecated `--github-app-file` only names the file of a hub before 5.17 that
a hub without a database refuses to start next to. `--allow-loopback-launchers` lets
the hub call a launcher at a loopback address, one on its own machine that joined it by `localhost`;
by default it calls launchers at other machines' addresses only. `--allow-loopback-instances` (or
`AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES=1`) does the same for Tendyard instances, such as one at
`http://127.0.0.1:3284` on the hub's machine; without it such an instance shows unreachable, and the
hub never reaches an instance at a link-local address ([Instance addresses](hub.md#instance-addresses)). `--push-service-hosts` adds hosts
the hub sends [push](hub.md#push) to besides the browsers' push services (a name, or `.domain`).
The hub snapshots its database when it starts and every `--backup-interval` (default `24h`; `0`
turns it off) into `--backup-dir` (default `backups` next to the database), keeping the newest of
each of the last `--backup-keep-days` days (7) and `--backup-keep-weeks` weeks (4)
([Storage, backup and downgrade](hub.md#storage-backup-and-downgrade)).

`restore <snapshot>` puts a snapshot in place of the hub's database while the hub is stopped: it
refuses while a hub has the database open, or a snapshot of a newer hub, and keeps the database it
replaces as `hub.db.before-restore-<UTC time>`. `--state` names the hub's state as `serve`'s does.

The deprecated `--secret` (or `AGENTAPI_HUB_SECRET`) is the shared secret of a hub set up before
6.1, which it accepts from machines without a key of their own until `--refuse-shared-secret` (or
`AGENTAPI_HUB_REFUSE_SHARED_SECRET=1`) ([Moving machines to their own keys](hub.md#moving-machines-to-their-own-keys)).

`join` writes the hub's webhook into `~/.agentapi/config.yaml` and applies it to the registered
Tendyard instances running now. `--code` (or `AGENTAPI_HUB_JOIN_CODE`) is a join code from the
hub's page, which `join` trades for this machine's own key, the one its events are signed with
(the deprecated `--secret`, or `AGENTAPI_HUB_SECRET`, signs with the hub's shared secret instead).
`--events` picks them
(default `instance.*`, all the hub needs: it follows the rest from each summary), `--public-url`
is where the hub reaches them (`{ip}` follows the machine's address; the config file and the
Tendyard instances keep it), `--api-token` (or `AGENTAPI_API_TOKEN`) is sent to the ones that need
a token, and `--config` and `--registry-dir` name other files; `status` and `leave` take these three
too. `join` first sends the hub a signed test event and stops if the hub doesn't take it;
`--no-check` skips that for a hub that doesn't run yet. A Tendyard instance that `join` can't
change now applies the file when it restarts. `--allow-update` also writes `allow-update: true`, so
the hub can [update the Tendyard instances through their API](api.md#updating-through-the-api) once they restart;
`leave` keeps it. `rotate` gives the machine a new key, signed with the old one, which stops working
at once, and applies it as `join` does; `status` says whether the machine signs with a key of its
own or the shared secret.

## `agentapi stats`

```bash
agentapi stats serve --organization "Acme" --token "$STATS_TOKEN"
```

`serve` runs an organization's collector: it takes the daily numbers of the hubs whose people turned
reporting on, and shows how each person uses Tendyard. [An organization's
statistics](stats.md) has its flags, what is collected and how to add people.

## `agentapi mcp`

An MCP server on stdin and stdout that an agent starts to look up, on the hub its machine joined, what
the agents of every machine worked on and which agent has a git repository: `search_tasks`, `get_task` and `list_agents`
([Agents can look earlier tasks up](hub.md#agents-look-tasks-up)). It only reads, takes no flags and
answers once the user turns on **Let agents look tasks up** in the hub's settings.

```bash
claude mcp add --scope user tendyard -- agentapi mcp
codex mcp add tendyard -- agentapi mcp
```

It reads the hub's address and the machine's key from `~/.agentapi/config.yaml`, which
`agentapi hub join` wrote, and stops with the reason when the machine hasn't joined a hub or still
signs with the shared secret. The agent never sees the hub's token.

## `agentapi host`

Run the launcher of the [issue dispatch](hub.md#issues) on a machine that joined a hub: it
starts a Tendyard instance for each GitHub issue the hub dispatches here, in a git worktree on the issue's
branch, and stops it again. [examples/issue-dispatch](../examples/issue-dispatch/README.md) sets up
the whole dispatch.

A machine needs the launcher only to take issues. `agentapi hub join` alone has its Tendyard instances report
to the hub, which lists them and opens them. The launcher reports the machine itself (its agents,
repositories, room and jobs), which Issues shows among the machines, and lets the hub start
Tendyard instances there; those report like any other. The launcher needs no hub settings of its own: it
reads the ones `hub join` wrote, again whenever `join` or `rotate` changes the machine's key. The two are separate because the launcher lets the hub start
programs on the machine, which joining doesn't.

```bash
agentapi hub join http://hub.vpn:3290/hooks --code "$JOIN_CODE" --public-url 'http://{ip}:{port}'
agentapi host install --now
agentapi host status
```

| Command | Flags | Does |
| --- | --- | --- |
| `serve` | `--config`, `--log-level` (`info`), `--no-usage-report` | Runs the launcher in the foreground; `--no-usage-report` (or `AGENTAPI_HOST_NO_USAGE_REPORT=1`) keeps it from reporting the machine's usage |
| `status` | `--config` | Shows the launcher, its hub, agents and repositories, and its jobs |
| `install` | `--config`, `--now` | Writes `~/.config/systemd/user/agentapi-host.service` (`agentapi host serve`) and enables it; `--now` also starts it, or restarts it if it runs. Running it again rewrites the unit, as after the program moved |
| `uninstall` | | Disables, stops and removes the service; the jobs' Tendyard instances keep running, and their files stay |

The service has `KillMode=process`: restarting or stopping the launcher leaves the jobs' Tendyard instances
running, and the next launcher takes them over. `install` needs a systemd user instance; when your
services stop at logout, it says so, and `sudo loginctl enable-linger <user>` keeps them running.

Without systemd, as in a container such as a Coder workspace, `install` stops with
`no systemd user instance`. Start `agentapi host serve` the way the machine starts its other
programs instead, as yourself rather than with `sudo` (the launcher reads your
`~/.agentapi/config.yaml` and keeps its token in your `~/.agentapi`):

```bash
nohup agentapi host serve >~/.agentapi/host.log 2>&1 &
```

That lasts until the workspace stops. For a Coder workspace, start it from the template, so it runs
on every start:

```hcl
resource "coder_script" "agentapi_host" {
  agent_id     = coder_agent.main.id
  display_name = "AgentAPI launcher"
  run_on_start = true
  script       = "nohup agentapi host serve >\"$HOME/.agentapi/host.log\" 2>&1 &"
}
```

The launcher reads the hub's `webhook-url` and `webhook-secret`, which `agentapi hub join` writes,
and the `host` section of `~/.agentapi/config.yaml` (`--config` names another file; the launcher
keeps its files next to it):

```yaml
host:
  port: 3291                    # the launcher's API, which the hub calls
  bind: ""                      # all interfaces; better the VPN address
  public-url: http://{ip}:3291  # where the hub reaches it
  workdir: ~/work               # clones and worktrees
  scan: [~/work, ~/src]         # where it looks for repositories it has (two levels deep)
  ports: 4100-4199              # the jobs' instances
  max-jobs: 4
  agents: [claude, codex]       # default: those installed (claude, codex, pi, agy)
  agent: claude                 # an issue's agent when the dispatch names none
  clone: true                   # clone a repository it doesn't have
  usage-report: true            # report the machine's usage to the hub
```

Every five minutes, the launcher reads the session logs of Claude Code, Codex and Pi on the machine,
in each agent's own directory and each [account](#agentapi-account)'s, and reports to the hub what
each working directory's sessions spent, those run outside Tendyard too, so the hub's
[Trends](hub.md#trends) and **By machine** rows count the whole machine. It sends figures and the
directory's name only. `usage-report: false`, `--no-usage-report` or
`AGENTAPI_HOST_NO_USAGE_REPORT=1` turns it off.

| File | Holds |
| --- | --- |
| `~/.agentapi/host.token` | The token the hub calls the launcher with, made on first start. The hub pins the machine's name to it: a launcher with a new one (the file deleted, the machine set up again) joins only after the hub forgets the machine: **×** on it in the hub's Issues, or `DELETE /api/hosts/{name}` ([Troubleshooting](hub.md#troubleshooting)) |
| `~/.agentapi/instance.token` | The API token of every job's instance, made on first start. The launcher's events give it to the hub, which sends it to this machine's jobs alone, so each machine has its own and the hub's `--instance-token` needn't be it |
| `~/.agentapi/host.sock` | Where the jobs' `git` and `gh` get their GitHub token from the launcher |
| `~/.agentapi/jobs.json`, `~/.agentapi/jobs/` | The jobs, and each one's state database, log and `gh` shim |

<a id="resource-usage"></a>

## Resource measurements separate server overhead from agent usage

In these measurements, Tendyard's Go process used 31–34 MiB and less than 0.1% of a CPU core
while the agent was idle. Most memory use came from the agent CLI, at 120–285 MiB.

These numbers were measured on 2026-11-13 with AgentAPI v5.0.0 (a 33 MiB binary), Claude Code
2.1.302, codex-cli 0.167.0 and Pi 1.3.0, on Linux with a 4-core Intel Xeon Silver 4210 (2.2 GHz)
and one chat (an SSE client) connected. Each agent had three short turns: a reply of about 200
words, without tools. Memory is resident memory (RSS); CPU is a share of one core over an idle
minute, and CPU seconds for a whole turn, the agent's processes together.

| Agent | Tendyard memory | Tendyard CPU, idle | Tendyard CPU per turn | Agent memory | Agent CPU per turn |
| --- | --- | --- | --- | --- | --- |
| Claude Code | 31 MiB | 0.08% | 0.06–0.08 s | 230–285 MiB | 0.5–1.2 s |
| Codex | 34 MiB | 0.07% | 0.09–0.13 s | 190–265 MiB | 0.3–0.8 s |
| Pi | 31–32 MiB | 0.05% | 0.11–0.13 s | 120–130 MiB | 0.2–0.3 s |
| `native-demo` (no agent process) | 31 MiB | 0.05% | 0.01–0.02 s | | |

- An agent's own memory moves during a session: Claude Code went from 230 MiB idle to 265–285 MiB
  over its turns, and Codex grew to 265 MiB on its first turn, then gave back about 70 MiB.
- Tendyard's code (about 17 MiB of its memory) is shared by instances started from the same binary:
  with four running, each costs about 17–21 MiB (PSS).
- Against the same measurement with v0.24.0 (2026-10-18, a 29.5 MiB binary), Tendyard takes about
  4 MiB more (27–30 MiB then) and the same CPU; the agents' own figures changed little.
- Not counted: MCP servers the agent starts, the commands it runs, the shell terminal (one shell
  while it is open) and the browser tab.

A long conversation grows by about 100 KB a task in its state database. On 2026-11-10, with a
conversation of 100 KB tasks restored from `--state-db` (`native-demo`, the same machine), AgentAPI
4.2.0 held all of it, and 4.3.0 holds the latest 100 tasks
([Long conversations](api.md#long-conversations)):

| Tasks | State database | Memory, 4.2.0 | Memory, 4.3.0 | First `/events?sync=1` replay, 4.2.0 | 4.3.0 |
| --- | --- | --- | --- | --- | --- |
| 0 | | 38 MiB | 34 MiB | 0.6 KB | 0.6 KB |
| 250 | 26 MB | 71–86 MiB | 49–52 MiB | 11 MB | 0.9 MB |
| 1,000 | 105 MB | 193–245 MiB | 55 MiB | 44 MB | 0.9 MB |

The memory that remains grows with the messages and tasks, a few KB a task. Messages stay in memory
whole, so very long prompts count in full: on 2026-11-13, in a conversation of 1,000 tasks made up
almost entirely of 90 KB prompts (97 MB in its state database), AgentAPI 5.0.0 held 148 MiB (67 MiB
at 250 tasks), while its first replay, the latest 20 tasks, stayed at 1.8 MB.

To size a machine, plan per session about 35 MiB for Tendyard plus the agent (about 350 MiB for
Claude Code or Codex, 150 MiB for Pi) and whatever its MCP servers and commands need.

To measure again, run `bun scripts/measure-resources.mjs` (Linux only) on an isolated Tendyard: it
measures `native-demo` by default, the agents you name with `--agents claude,codex,pi` (their turns
go to your accounts), and with `--long 0,250,1000` a long conversation, and prints the results as
these tables.
