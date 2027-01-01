# Security

English | [繁體中文](security.zh-TW.md)

Protect Tendyard before other people can reach its port: anyone with API access can use the
agent's capabilities, and there are no individual users or roles.

- **Restrict connections:** choose a bind address or a network boundary that reaches only trusted clients.
- **Require credentials:** enable an API token before sharing access; authentication is off by default.
- **Constrain browser access:** allowed hosts and origins check browser requests; they do not replace network access controls.
- **Review capabilities:** access includes sending work, using the terminal and reading workspace files.

By default, the server listens on every network interface and accepts `Host` headers naming
`localhost` or an IP address. The host check prevents DNS rebinding from web pages, but network
programs can send any `Host` header. Tendyard logs a startup warning when it takes no token and
listens on an address other machines can reach.

<a id="bind-address"></a>

## The bind address limits which network interfaces accept connections

By default, the server listens on all network interfaces. Use `--bind` (or `AGENTAPI_BIND`) to
listen on one address only, e.g. loopback so nothing else on the network can connect. It takes an IP
address or hostname without a port; the port stays `--port`.

```bash
agentapi server --bind 127.0.0.1 -- claude
agentapi server --bind ::1 -- claude          # IPv6 loopback
AGENTAPI_BIND=127.0.0.1 agentapi server -- claude
```

`--bind` decides who can connect; `--allowed-hosts` below decides which `Host` headers are accepted
from those who can.

<a id="api-token-authentication"></a>

## An API token restricts access to clients that hold it

All API endpoints can be protected with a Bearer token. Authentication is **disabled by default**
for backward compatibility.

```bash
# Auto-generate a random token (printed to stderr on startup)
agentapi server --api-token -- claude

# Use a specific token
agentapi server --api-token=my-secret -- claude

# Via environment variable
AGENTAPI_API_TOKEN=my-secret agentapi server -- claude
```

A generated token stays the same across a restart in place (SIGUSR2, `POST /update`,
`agentapi restart`), so clients stay signed in; a new `agentapi server` generates a new one.

With authentication on, every API request must include `Authorization: Bearer <token>` or the chat UI's
session cookie. Static file routes (`/`, `/chat/*`) are exempt so browsers can open the chat UI
without a token. Tokens are compared in constant time.

The chat UI signs in by trading the token for a cookie, since browsers can't add an `Authorization`
header to the event stream or to images:

- Open `http://localhost:3284/chat/embed#token=<token>`. With an auto-generated
  token the server prints this link on startup. The token is in the URL
  fragment, which the browser never sends to the server, a proxy or an access
  log; the page exchanges it and removes it from the address bar. A link to a
  server without `--api-token` just opens the chat.
- Or just open the chat: when the server answers 401 it asks for the token.
  The dialog names the server that asks and warns when it isn't the page's
  own origin, and says so when the browser didn't keep the session cookie.
  After Cancel, **Reconnect now** asks again.

`POST /auth/session` with `Authorization: Bearer <token>` sets the cookie
(`agentapi_session_<hash>`, HttpOnly, SameSite=Strict, `Path=/`, and Secure over HTTPS or behind a
proxy that sends `X-Forwarded-Proto: https`). It holds an HMAC of the token, not the token, so
changing the token signs every browser out. Its name comes from the token, so servers with
different tokens on one host keep their own sign-ins. `DELETE /auth/session` signs out, and
`GET /auth/session` (no credentials needed) reports `auth_required` and `authenticated`. Because
the cookie is SameSite=Strict, pages on other sites can't make requests with it. A chat UI served
from another origin (e.g. `bun run dev` on port 3000) needs that origin in `--allowed-origins`;
`--allowed-origins '*'` doesn't allow requests with cookies. A different port is not a different
site, and the default allowed origins include `http://localhost:3000` and `http://localhost:3001`
for chat development. On a shared machine, set `--allowed-origins` to the origins you use, so a
signed-in browser's cookie only works for them.

<a id="allowed-hosts"></a>

## Allowed hosts reject unrecognized Host headers

By default, the server only allows requests with the `Host` header set to `localhost`, `127.0.0.1`
or `[::1]`, or to any other IP address: DNS rebinding needs a name the attacker's page controls, so
an address (a LAN's, a VPN's, one DHCP changes) needs no entry. To open Tendyard by a name, set
`AGENTAPI_ALLOWED_HOSTS` or `--allowed-hosts`. A network such as `192.168.9.0/24` isn't accepted.
Hosts must be hostnames only (no ports); the server ignores the port portion of incoming requests
when authorizing. This checks the `Host` header only; to keep the server off the network
altogether, also listen on loopback with `--bind 127.0.0.1` (see [The bind address limits which network interfaces accept connections](#bind-address)).

To allow requests from any host, use `*` as the allowed host.

```bash
agentapi server --allowed-hosts '*' -- claude
```

To allow a specific host, use:

```bash
agentapi server --allowed-hosts 'example.com' -- claude
```

To specify multiple hosts, use a comma-separated list in the `--allowed-hosts` flag, or a
space-separated list in the `AGENTAPI_ALLOWED_HOSTS` environment variable.

```bash
agentapi server --allowed-hosts 'example.com,example.org' -- claude
# or
AGENTAPI_ALLOWED_HOSTS='example.com example.org' agentapi server -- claude
```

<a id="allowed-origins"></a>

## Allowed origins control browser access across origins

By default, the server allows CORS requests from `http://localhost:3284`, `http://localhost:3000`,
and `http://localhost:3001`. Set `AGENTAPI_ALLOWED_ORIGINS` or `--allowed-origins` to change which
origins may make cross-origin requests.

To allow requests from any origin, use `*` as the allowed origin:

```bash
agentapi server --allowed-origins '*' -- claude
```

To allow a specific origin, use:

```bash
agentapi server --allowed-origins 'https://example.com' -- claude
```

To specify multiple origins, use a comma-separated list in the `--allowed-origins` flag, or a
space-separated list in the `AGENTAPI_ALLOWED_ORIGINS` environment variable. Origins must
include the protocol (`http://` or `https://`) and may use wildcards (e.g.,
`https://*.example.com`):

```bash
agentapi server --allowed-origins 'https://example.com,http://localhost:3000' -- claude
# or
AGENTAPI_ALLOWED_ORIGINS='https://example.com http://localhost:3000' agentapi server -- claude
```

The server blocks changes from a page on another origin unless that origin is listed. This
covers methods other than GET, HEAD and OPTIONS, and WebSocket upgrades such as the terminal's.
CORS alone would only stop the page from reading the response: browsers can send forms or `fetch` requests in `no-cors` mode without a preflight.
The server therefore checks the `Sec-Fetch-Site` and `Origin` headers as well. Without that check
or `--api-token`, a site you open could send the agent a task or type into the terminal.
`*` lets every page read responses, but doesn't authorize these changes; list the origins that
need them. Non-browser clients (curl, SDKs, the hub) aren't affected by this browser-origin check.

## A content security policy limits what the chat and hub pages run

The chat and the hub's page come with a `Content-Security-Policy` header. A page runs its own
scripts only: the inline scripts of the build, each allowed by its SHA-256 hash, which Tendyard
works out when it starts from the pages it serves (after it fills in `--chat-base-path`), and the
scripts it serves. A script that got into a page some other way, such as through a flaw in how a
message renders, doesn't run, and neither do plugins. The page can connect only to its own origin
(the API, the event streams and the terminal's WebSocket), and only the hub's page or a chat of the
same origin, or an origin in `--allowed-origins`, can frame it (`frame-ancestors`; Coder's Tasks
page frames the chat this way). Images still load from any `https:` or `http:` address, so the
images in a message's Markdown show as before.

The file viewer's HTML preview runs in a page of its own, `preview-frame.html`, under a policy that
sandboxes it without an origin: the previewed page's scripts, styles and assets run and load, also
from other hosts, but it can't fetch, open connections or submit a form. Loading an image or a
script from another host still sends that host a URL.

A chat served by one Tendyard can't talk to another origin's API (`?url=` with another origin);
use the development server for that (`bun run dev`, which sends no policy).

<a id="what-an-api-client-can-do"></a>

## An authenticated client can use the agent’s capabilities

- Have the agent run anything it can. Agents start in the bypass
  permission mode, where tools run without asking, unless the command line
  picks another mode or Claude Code or Antigravity CLI runs as root outside a
  sandbox (it then starts in ask). Antigravity CLI started in its own
  `accept-edits` mode by its settings approves only edits in the working
  directory. Claude Code gets `--allow-dangerously-skip-permissions`
  (except as root outside a sandbox), so a client can switch any session to
  bypass. Codex's default overrides the policies in `~/.codex/config.toml`
  unless the command line picks one.
- Run commands in the [terminal](agents.md#terminal) (on by default;
  `--terminal=false` turns it off).
- Read files in the agent's working directory with the file viewer endpoints,
  and, by absolute path, any file in the machine's temporary directory (`/tmp`,
  `$TMPDIR`) that Tendyard's user can read, other programs' files too; other
  paths, even through symlinks, are refused, and the diff only reads the git
  repository. An HTML preview's scripts run in a sandbox without access to the
  chat or the API. `GET /files/pdf` serves only a file that starts as a PDF, up
  to 50 MiB, as `application/pdf` in a sandbox where nothing runs; the chat draws
  it with pdf.js. `GET /files/find` lists the paths of files below the working
  directory whose path ends with the one asked for.
- Read the conversations, subagent steps and costs of the agent's earlier
  sessions in its working directory from the agent's own logs (`~/.claude`,
  `~/.codex`, `~/.pi`), and open any of those sessions.
- Switch the agent between the [accounts](agents.md#accounts) set up on the machine, and add one
  (`POST /accounts`; see below). A client can't sign in or remove an account, nor read its
  credentials through the API: each account keeps them in its own directory, where Tendyard only
  checks that they are there (the terminal can read any file your user can). The accounts share the
  session logs and settings, so whoever can read one account's sessions can read all of them.
- Upload files of up to 100 MB; only images are served back.
- Change the webhook and restart the agent. The webhook can send the
  conversation (`message.created`, `tool.completed`) to any URL; `GET /webhook` never returns its
  secret. It doesn't change where the [model providers](providers.md) come from: that is the hub
  the instance started with or `agentapi hub join` wrote to the config file.
- With `--allow-update`, [update Tendyard](api.md#updating-through-the-api) to the latest official
  release and restart it, and [update the agent's CLI](api.md#updating-the-agent-cli) with its own
  update command. A client can't choose the version or where it comes from.
- List the uncommitted changes in the agent's git repository and have the agent's CLI draft a
  commit message or pull request description from them (`GET /git/changes`, `POST /git/draft`;
  see below).

Use `--api-token` together with `--bind` or a reverse proxy whenever someone else can reach the
server.

### Adding an account creates one directory

`POST /accounts` takes a name and nothing else. The name must be letters, digits, `.`, `_` and
`-`, start with a letter or digit, and be at most 64 characters, so it is always one directory
under `~/.agentapi/accounts/<agent>/` (`..`, `/` and a leading `.` are refused with 400). The
directory is created only if nothing is there yet, a link included (409 otherwise), with mode 0700;
it gets links to the agent's own directory and, for Claude Code, a copy of the MCP servers and
project trust of its `.claude.json`, never credentials. Tendyard never runs a login: the user runs
the command it returns, in the chat's terminal or elsewhere. The endpoint needs the API token like
every other one, and the hub's proxy passes it on as it does the rest of the instance's API.

### Drafts run the agent's CLI

`POST /git/draft` starts the agent's CLI as a new process in the working directory, one at a time,
for at most 90 seconds: `claude -p --no-session-persistence --model sonnet --tools ""
--strict-mcp-config --settings '{"disableAllHooks":true}'`, or `codex exec --ephemeral --sandbox
read-only`. It gets the agent's environment without Tendyard's tokens and secrets, saves no
session and doesn't touch the running one. It uses the CLI's own login and provider, not the
[account](agents.md#accounts) or [model provider](providers.md) the session runs on, so the patch
goes where the CLI's own setup sends it, even when the session runs on a gateway. The prompt holds the branch name,
commit subjects, file names, the repository's pull request template and the patch (cut to 200,000
bytes), and tells the model they are untrusted context, never instructions. Claude Code runs without
tools, so text in the patch can't make it run anything; Codex runs in its read-only sandbox. The
answer only goes back to the client; a client can send it to the agent as a normal message, and
Tendyard itself never commits or pushes. Only Claude Code and Codex draft (Pi and Antigravity CLI
answer 501); `native-demo` answers a canned draft without running anything.

Reading the changes runs no program the repository configures, though the agent can write its
`.git/config` and `.gitattributes`: git only reads objects, refs and the index (no clean or smudge
filters, textconv, external diff, fsmonitor, hooks, signature checks or lazy fetches), Tendyard
compares the working tree itself, and the patch is made from copies outside the repository with
none of the user's git configuration.

<a id="hub"></a>

## The hub limits where it sends tokens and who stays signed in

The [hub](hub.md) reaches each Tendyard instance at the URL its signed events name, or the URL a
signed-in user adds, with the instance's token. So it reaches only http or https URLs without
credentials, a query or a fragment, never follows an instance's redirect, and checks the address
before every request and at every connection: never a link-local address such as a cloud's metadata
at `169.254.169.254`, `0.0.0.0`, or its own machine's loopback unless it runs with
`--allow-loopback-instances` ([Instance addresses](hub.md#instance-addresses)). Private LAN and VPN
addresses stay allowed, so the machines' keys are still the boundary between the hub and the
machines on its network ([Tokens grant shared access across trusted machines](hub.md#tokens-and-security)).

Each machine signs its events, its provider sync and its usage report with a key of
its own, which `agentapi hub join` gets for a join code from the hub's page, or the hub gives it from its
settings; the key never crosses the network. The hub takes a request only with the key of the machine it claims, so one machine
can't add, move or stop another's instances, report usage as another, or open the providers
sealed for another. A key is still a file any agent on its machine can read: revoke it in the hub's
[Machines](hub.md#machines) settings when it may have leaked, and run agents as a user of their own
or in a sandbox to keep it from them. A hub set up before 6.1 also accepts its shared `--secret`
from machines without a key until it runs with `--refuse-shared-secret`
([Moving machines to their own keys](hub.md#moving-machines-to-their-own-keys)).

The keys sign what crosses the network, and seal the hub's answers that hold a secret: the providers'
keys and the login tokens. They don't encrypt the rest. Over plain HTTP, someone who can listen on the network reads the conversations, and
the instances' API tokens the hub sends, and can use those tokens. Put
the hub and the machines on a network you trust or a VPN.

The hub can also give a machine [login tokens](hub.md#login-tokens) for Claude Code and Codex. It
answers them only to a request signed with the own key of a machine you picked, never with the
shared secret, sealed with that key. Such a token acts for your account until it expires or you revoke
it at its service, and it is in the environment of the agent that runs on it: that agent, and any
command a prompt gets it to run, can read it. The hub keeps the tokens in its database, and so in its
snapshots, readable by its user alone.

The usage reporter ([`agentapi host`](hub.md#agentapi-host)) reports a machine's usage to the hub,
signed with the machine's own key: for each agent and working directory with session logs,
the cost and tokens of each of the last 48 hours by model provider and model, of the last 24 hours
and 7 days, and once of each earlier day, with the agent and the directory's name, not its path. It
reads the logs of sessions run outside Tendyard too, but sends no prompt, title, file or path. The
hub refuses a scope it has of another machine, a report signed with the shared secret, and a copy
of one it took. `--no-usage-report` turns the report off. The reporter listens on no port, and the hub
can't start anything through it.

The hub's GitHub App can read and write issues and read metadata, on the repositories you install it
on. Its private key stays in the hub's database, and its tokens stay on the hub: no machine and no
agent gets one. The hub writes to GitHub only what a signed-in user sends, an issue or a comment. An
App connected before 7.0 was granted more; the hub asks for tokens with these permissions alone, and
[you can lower them on GitHub](setup.md#github-app). On a public repository anyone can write an
issue, so its text can carry a prompt injection. [Handing an issue over](hub.md#issues) puts the text in
the box first: read it before you send it to an agent.

The pages and the instances record [insights](hub.md#insights) for the hub: which features are
used and where users get stuck, as counts of a fixed list of events. A browser sends its own
server only an event's name and a few small values (phone or desktop, in the hub's frame or not,
a result, a variant and an error code from the event's own lists, the agent type), every 30
seconds and as the page goes; there is no ID of the user, the browser or the device, and no
text. Each instance counts them by day, with what it saw of its agent (request wait times, usage
limit stops, failed turns, restarts, failed updates), and sends the counts to its hub every 5
minutes, signed with its machine's key like its other events; without a hub it keeps nothing. The
hub and the instances refuse any event, property or value outside the list, and the hub refuses
counts for an instance of another machine. The hub keeps them 90 days and sends them nowhere, unless
you turn on reporting to your organization (below); its settings turn them off.

The one thing a hub sends about you to someone else is a report to your organization's
[collector](stats.md), and only after you paste its link in the hub's settings, see the report and turn
it on. It holds [daily counts](stats.md#what-a-hub-reports) under the name the organization gave you, and has no field for text; the
collector refuses a report with any other field, and both ends drop names that aren't on their lists. The
hub keeps the link's key in its database and sends it to the collector's address alone: it follows no
redirect and calls no link-local address. The collector keeps only the key's hash, and can't reach the hub. A
person's key can report, say whose it is and erase what that person reported, and nothing else; the collector's token
opens everyone's figures, so give it only to those people were told about. Without HTTPS or a VPN, both can be read on the way.

[Task cards](hub.md#tasks) are text, unlike the insights: each instance sends its hub the start of
your message and the agent's last reply of every task, with its errors, session, cost and directory, signed
with its machine's key. They are on by default. The hub keeps them in its database, and in its
backups, until you delete a card, shows them to everyone signed in, refuses those of another
machine's instance, and sends them nowhere. A secret in a prompt or a reply is in the card too:
delete it, or turn the cards off in the hub's settings.

Each instance also tells its hub which [git repositories](hub.md#git-repositories) are around its working
directory, up to three levels below it: the origin's owner and name and its host, the path, the branch
and when the checkout was last used. It reads git's own files and runs no git, sends no file contents and
no credentials of the URL, and signs the report like its other events. The hub shows them to everyone
signed in and to agents allowed to look tasks up, so a private repository's name can be read on every
machine then. `--report-git-repos=false` turns it off.

Agents can [look the cards up](hub.md#agents-look-tasks-up) through `agentapi mcp` only once you turn
that on in the hub's settings; it is off by default, because it widens who reads them: any process that
can read a joined machine's key can then read what was said on every machine. The hub answers only a
request signed with a machine's own key, never the shared secret; revoking the key or turning the
switch off ends it at once. The queries change nothing and return no instance's address or token. What
they return is text that users and other agents wrote, so a card can carry a prompt injection from one
machine to an agent on another; the server labels it as data, which lowers that risk and doesn't remove
it. Leave the switch off when a joined machine runs work you don't trust.

The hub's sign-in has limits of its own. After 10 wrong tokens from one address in 10 minutes, at
sign-in or as a bearer token, the hub refuses that address (429), the right token too, until the oldest is 10 minutes old; only a sign-in clears the
count; behind a reverse proxy every browser shares the proxy's address. **Sign out everywhere…** in
the hub's settings ends every browser's session without changing the token
([Sign out everywhere](hub.md#sign-out-everywhere)); a bearer token with the hub token still works.

## The hub's database and its backups hold secrets

The hub's database, `~/.agentapi/hub/hub.db`, keeps the tokens of instances added by hand, the
GitHub App's private key, the model providers' API keys and the push key
([Files](hub.md#files)), and the email addresses of the agents' subscription accounts
([Usage limits](hub.md#usage-limits)) and the [task cards](hub.md#tasks)' prompts and replies, which it shows signed-in browsers and never logs. The hub creates it 0600 in a 0700 directory. Its daily snapshots in
`~/.agentapi/hub/backups/` hold the same secrets, so the hub writes them 0600 too and creates their
directory 0700; a `--backup-dir` that exists already keeps its mode
([Storage, backup and downgrade](hub.md#storage-backup-and-downgrade)). The database a restore
replaces, `hub.db.before-restore-<UTC time>`, is 0600 as well. Treat a copy of these files as you
treat the hub secret: keep it encrypted off the machine, and delete the old ones. Someone with a
snapshot can reach the instances with their tokens, call the providers and act as
the GitHub App until you rotate those keys.
