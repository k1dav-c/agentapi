# The hub

[English](hub.md) | [繁體中文](hub.zh-TW.md)

The hub gives you one workspace to monitor agents across machines, answer requests and dispatch
GitHub issues. Run it from the same binary with `agentapi hub serve`.

- **Connect machines:** join each worker once so its instances report to the hub.
- **Monitor work:** the list shows each agent's state with what needs you first, and the Usage page the limits, spend and work time.
- **Settle:** the Inbox has what waits for you on every machine, answered in place, and a box hands a new task to an idle agent, found by its project or git repository.
- **Intervene:** open an instance in the chat to send messages or answer requests on a desktop or phone.
- **Dispatch issues:** launchers start issue jobs on workers, and the Issues page tracks their progress.

![The hub: its instances, what needs you first, and one open in the chat](screenshots/hub-desktop.png)

The [HTTP API guide](api.md#running-a-hub) has the short version.

## Contents

- [The hub discovers instances through events and reads their summaries](#how-it-works)
- [Set credentials, start the hub, then join the worker machines](#setting-it-up)
- [The workspace combines monitoring, intervention and issue dispatch](#using-the-hub)
- [Tokens grant shared access across trusted machines](#tokens-and-security)
- [Match the visible failure to its cause before changing setup](#troubleshooting)
- [Reference](#reference)
- [The hub depends on reachable instances and shared permissions](#limits)

<a id="how-it-works"></a>

## The hub discovers instances through events and reads their summaries

```text
 phone / desktop browser ──HTTPS──▶ hub (agentapi hub serve, an always-on machine)
                                      ▲ signed webhook events   │ summary streams and the chat,
                                      │ (instance.*)            ▼ with each instance's token
            ┌─────────────────────────┴────────┬────────────────────────────────┐
     Tendyard on workspace A          Tendyard on workspace B          Tendyard on your laptop
```

The hub and the Tendyard instances reach each other over a network you control, such as your own VPN. The
hub never has to be on the public internet.

1. A Tendyard instance joins with its webhook. `agentapi hub join` writes the hub's address and the
   machine's own key into `~/.agentapi/config.yaml`, which every `agentapi server` of that user reads when it starts. Each
   Tendyard then sends signed `instance.started`, `instance.heartbeat` (every minute) and
   `instance.stopped` events, and the hub adds, updates or stops the instance (`instance.stopped`
   doesn't stop one added by hand: the hub keeps trying it). An instance the hub can't reach that also
   missed three heartbeats, such as one whose workspace was killed, counts as stopped, and the hub
   stops trying until its next heartbeat. These events only add instances and say where they are;
   what each one does comes from its summary. An event that names another URL moves the instance
   there only once the old URL is dead to the hub: it failed there past the 10 s grace
   (unreachable, or stopped after missed heartbeats), or another Tendyard answers there. It never moves one while
   the hub is connected or still connecting (after the hub restarts, or within 10 s of a dropped
   stream), and never one added by hand. One stopped by `instance.stopped` is tried at its old URL
   first. A Tendyard instance whose machine got another address (`{ip}` in its `--public-url`) moves with
   its first heartbeat after the old address became unreachable: within about two minutes (see
   [Troubleshooting](#troubleshooting)). The file keeps the URL where the hub last read each
   instance's summary, and a restarted hub follows it there first.
2. The hub follows each instance's summary (`GET /events?only=summary`), the source of truth for
   what the instance does: its state, what it waits for, its title, latest task, queue and usage
   limits. One connection per instance, reopened after 1 s, then up to every 30 s when it fails. A
   stream silent for 45 s counts as lost. An instance stays connecting for the first 10 s of
   failures (one that is starting isn't listening yet when its first event comes); after that it
   is unreachable. The summary names the instance that answers: when it is another one (the address
   went to another machine), the instance is unreachable at once, and the hub sends it none of the
   instance's requests.
3. A browser signs in with the hub token and gets every instance and each change from one stream.
4. Opening an instance loads the chat through the hub (`/i/<id>/…`). The hub forwards each request
   with the instance's API token in place of the browser's credentials.

<a id="setting-it-up"></a>

## Set credentials, start the hub, then join the worker machines

This section sets up monitoring. [Setting up Tendyard](setup.md) goes on to the launchers, the GitHub
App, the runner and the workflow for issue dispatch, with a check after each step.

The example uses three made-up names: the hub runs on `hub.vpn`, the Tendyard instances on `dev-1.vpn` and
`dev-2.vpn`. Use your machines' VPN names or addresses instead.

<a id="1-make-up-the-secrets"></a>

### 1. Separate credentials protect sign-in, events and instance access

You need up to two values. Keep them out of shell history and repositories, for example in your
password manager:

```bash
openssl rand -hex 32   # HUB_TOKEN: what you sign in with
```

The second is the Tendyard instances' own API token (`--api-token`), if they run with one. The hub
sends it to them. All instances can share one, or an instance added by hand can have its own.

Each machine gets a key of its own when it joins, with a join code from the hub's page (step 3), so
the hub needs no secret of its own. A hub set up before 6.1 has a shared secret (`HUB_SECRET`,
`--secret`) on every machine; [Moving machines to their own keys](#moving-machines-to-their-own-keys)
says how to retire it.

<a id="2-run-the-hub"></a>

### 2. Keep the hub on a machine all clients can reach

Pick a machine that stays up and that both the Tendyard instances and your phone can reach over the VPN:

```bash
agentapi hub serve --bind hub.vpn --token "$HUB_TOKEN" --instance-token "$AGENTAPI_TOKEN"
```

It listens on port 3290 and keeps the instances, and the rest of its state, in one SQLite database,
`~/.agentapi/hub/hub.db`, so it still knows them after a restart. It writes a change within a second,
and when it stops, and snapshots the database daily into `~/.agentapi/hub/backups`
([Storage, backup and downgrade](#storage-backup-and-downgrade)).
`--bind` limits it to the VPN interface; leave it out to listen everywhere. The values can come
from `AGENTAPI_HUB_TOKEN` and `AGENTAPI_HUB_INSTANCE_TOKEN` instead of flags.

Once it listens, the hub logs the `agentapi hub join` command for each address machines may reach
it at: the `--bind` address, or else each address of the machine, private networks first, then
CGNAT ones such as Tailscale's. Containers' and bridges' interfaces don't count. The command needs
a join code from the hub's page, which `join` takes from `AGENTAPI_HUB_JOIN_CODE`.

```text
level=INFO msg="To join a machine, run this on it with AGENTAPI_HUB_JOIN_CODE set to a join code from the hub's page" interface=eth0 command="agentapi hub join http://192.168.1.20:3290/hooks --public-url 'http://{ip}:{port}'"
```

To keep it running, start it the way the machine starts its other services. A systemd user unit,
for example:

```ini
# ~/.config/systemd/user/agentapi-hub.service
[Service]
EnvironmentFile=%h/.config/agentapi-hub.env
ExecStart=/usr/local/bin/agentapi hub serve --bind hub.vpn
Restart=on-failure

[Install]
WantedBy=default.target
```

`agentapi-hub.env` holds the `AGENTAPI_HUB_*` variables; make it readable by its owner only.

After an update, restart the hub this way too (`systemctl --user restart agentapi-hub`). The
Tendyard instances restart in place with `agentapi update --restart` or
[`agentapi restart`](cli.md#agentapi-restart); the hub isn't one of them. The Usage page's
[Versions](#versions) card shows the Tendyard instances still on an older version, and updates those whose
machine allows it.

<a id="3-join-each-machines-agentapis"></a>

<a id="3-join-each-machines-tendyard-instances"></a>

### 3. Join each machine once to register its instances

On every machine whose Tendyard instances the hub should watch, once, with a join code from the
hub's page:

```bash
sudo agentapi update
read -rs AGENTAPI_HUB_JOIN_CODE && export AGENTAPI_HUB_JOIN_CODE
agentapi hub join http://hub.vpn:3290/hooks --public-url 'http://{ip}:{port}'
```

The hub's page has this command ready, with the hub's address and a new join code filled in, and a
prompt for an agent on the machine: [The Add dialog prepares commands for joining a machine](#joining-a-machine-from-the-page).

- `join` trades the code for a key of this machine's own, which its instances and launcher sign
  with. A code works once, within an hour; the key never crosses the network: both sides derive it.
- `join` then sends the hub a signed test event and stops if the hub doesn't take it (unreachable, a
  sign-in page in the way, or a code the hub refused); see the
  [reference](#agentapi-hub-join-leave-status).
- `join` writes the hub into `~/.agentapi/config.yaml`. Every `agentapi server` of this user reads
  that file when it starts, so Tendyard instances started by a script with fixed flags, such as a Coder
  workspace's start script, join without a change to the script. Flags and `AGENTAPI_*` variables
  still win over the file.
- `--public-url` is where the hub reaches each instance. `{port}` becomes each one's port, so one
  line serves the Claude Code Tendyard on 3286 and the Codex one on 3285 alike. `{ip}` becomes the
  machine's IPv4 address on the route to the hub. Each Tendyard looks it up again while it runs (at
  most every 30 seconds), so when DHCP gives the machine another address, as after a Coder
  workspace restarts, its next heartbeat names the new one and the hub follows it
  ([How it works](#how-it-works)). A name
  that always resolves, such as `http://dev-1.vpn:{port}`, works too.
- Each instance keeps its conversation when it restarts (an update, a reboot) without a setting:
  its state database is kept by default; see [Persistent sessions](agents.md#persistent-sessions).
  A file that already has `state-db: ~/.agentapi/state/{port}.db` keeps using it.
- Add `--allow-update` to let the hub update this machine's Tendyard instances
  ([Updating from the hub](#updating-from-the-hub)).
- Tendyard instances that are running now get the change at once and appear in the hub within a second.
- The hub forwards requests with the host of the instance's URL as the `Host` header. By default a
  Tendyard accepts `localhost` and any IP address, so `{ip}` and a fixed address need nothing. For
  a VPN name, start it with `--allowed-hosts '*'` (the Coder module does), or add the name
  to the config file:

  ```yaml
  allowed-hosts: [localhost, 127.0.0.1, "[::1]", dev-1.vpn]
  ```

Check it with:

```bash
agentapi hub status   # the hub in the config file, and where each running instance reports
agentapi list         # the instances running here and what each one's summary says
```

An agent on the machine can do this step for you. The
[agentapi-hub-join skill](../skills/agentapi-hub-join/SKILL.md) has Claude Code check that the hub
answers, and ask you for the hub's URL, a join code, this machine's address and whether the hub may
update this machine's Tendyard instances. It then joins and checks where each instance reports. It
never restarts a Tendyard instance or prints the code or the key, and asks before it runs anything
with `sudo`. Install it on that machine:

```bash
mkdir -p ~/.claude/skills/agentapi-hub-join
curl -fsSL https://raw.githubusercontent.com/k1dav-c/agentapi/main/skills/agentapi-hub-join/SKILL.md \
  -o ~/.claude/skills/agentapi-hub-join/SKILL.md
```

Then give the agent the prompt from the hub page's Add dialog, which has these values, or ask it,
for example: "Join this machine to the hub at http://hub.vpn:3290".

<a id="4-open-it"></a>

### 4. Sign in from a browser to open the shared workspace

Open `http://hub.vpn:3290/` on a desktop or a phone that is on the VPN, and sign in with
`HUB_TOKEN`. The session lasts 30 days.

<a id="using-the-hub"></a>

## The workspace combines monitoring, intervention and issue dispatch

<a id="signing-in"></a>

### Sign in with the hub token

![The hub's sign-in](screenshots/hub-sign-in.png)

The token goes to the hub once and comes back as an HttpOnly cookie signed with it; the page never
stores the token. The hub accepts the cookie for 30 days from the sign-in. A wrong token is
refused on the spot, and the eye button shows what you pasted. After 10 wrong tokens from one
address in 10 minutes (sign-ins, requests with the token as a bearer token, and wrong
[dispatch tokens](#issues) on `POST /api/dispatch` alike), the hub refuses that address, the right
token too, until the oldest of them is 10 minutes old (429, with `Retry-After`); signing in clears
the count, a right bearer or dispatch token doesn't. The address is the connection's (an IPv6 one with its
/64): behind a reverse proxy, every browser shares the proxy's.

<a id="sign-out-everywhere"></a>

**Sign out everywhere…**, at the bottom of the [settings](#favorites), signs every browser out at
once, this one too, such as a phone you lost or a cookie copied elsewhere, after asking. Pages open
elsewhere lose the hub at once (their event streams, and the chats and terminals open through
it), and the [push](#push) devices those sessions renewed stop until they sign in again. The hub
token stays as it is: sign in again with it, and scripts that send it as a bearer token keep
working. Changing `--token` also signs every browser out, but ends every push device too.

A hub behind a sign-in of its own, such as a Coder workspace app or a private VPN, can run
without a token: `--no-token` (instead of `--token`) skips this page, and everyone who reaches
the hub is in. The hub refuses to start with neither.

When the hub doesn't answer (it stopped, or a proxy in front of it answers with an error page), the
page says it can't reach the hub and tries again; only a hub that says the session ended asks for
the token.

<a id="the-overview"></a>

### Four pages: the Inbox, Tasks, Issues and Usage

![The hub's Inbox: how many need you, the box to hand out a task, a line on an account near its limit, then what needs you](screenshots/hub-desktop.png)

The list of agents is on the left, and beside it one of the hub's pages, named in the row above it:

- **[Inbox](#inbox)**, the hub's home: the box that [hands out a task](#handing-out-a-task), then what
  waits for you.
- **[Tasks](#tasks)**: what the agents worked on.
- **[Issues](#issues)**: the GitHub issues and the agents on them.
- **[Usage](#usage-page)**: limits, spend, tokens and work time.

A count beside a name says how many things need you there. An agent you open takes the page's place;
**×** goes back to the Inbox. On a phone the pages are in a bar at the bottom
([below](#on-a-phone)).

![The Inbox in the dark theme](screenshots/hub-desktop-dark.png)

<a id="inbox"></a>

### The Inbox settles what waits for you in place

The Inbox has two parts, across every machine:

- **Needs you:** the agents that can't go on without you, the longest waiting first. An approval, a
  question or a plan shows whole, and you answer it there, as you would in the chat; the next request
  of the same agent follows. A login, a usage limit or an agent that exited says what happened, with
  **Open** to go to its chat.
- **Finished since you looked:** the tasks that ended unseen, the latest first, each with what you
  asked, the start of the reply (or the error) and the cost. **Accept** keeps that verdict on its
  [task card](#tasks). **Needs redo** asks what should change and sends it to the agent as your next
  message, with the same text as the card's note. **Mark seen** only takes it out. All three mark
  the task read everywhere, as opening it does.

Nothing shows while nothing waits. A [muted](#muting) agent stays out. The start of the reply, the cost
and **Accept** come from the task card, so they need Tendyard 6.6 on the instance and the cards on.

Above it, one line says when an account has used 80% of a usage limit, or reached it, and opens
[Usage](#usage-page); an amber line says when the hub's [backups](#storage-backup-and-downgrade) fail,
and why. On a phone, the hub opens at the Inbox:

![The Inbox on a phone: the box to hand out a task, then an approval with its buttons](screenshots/hub-phone-inbox.png)

<a id="handing-out-a-task"></a>

### Hand out a task without looking for an agent

![A task typed in the box that names a git repository: the agent that has it, what that agent did last, its permission mode and where the repository is](screenshots/hub-assign.png)

Type what should be done in the box at the top of the Inbox. A project is a [group](#groups), the machine
for agents in none, or a [git repository](#git-repositories) on one of the machines. The box picks, in
this order:

1. the repository your text names with its owner (`acme/api`);
2. the group or machine it names;
3. the repository it names without the owner (`api`);
4. the project of the agent that did the most similar task before, by the words of the
   [task cards](#tasks), once you stop typing for a moment: one you accepted counts more, and one that
   needs redo or was abandoned doesn't count;
5. the project you used last.

You can pick another. It then suggests one of the project's agents: an idle one first, then one that
finished unseen, then a working one; one past 90% of a usage limit comes after the others. Among equals,
one that has the repository you named comes first, then one that did a similar task, then the one that
worked last. Agents that wait for you, stopped or can't be reached aren't offered. The hub does this by
counting words and states; no model reads your text before the agent does.

Before you send, the box says which agent gets it, on which machine, how long it has been idle, the
similar task it worked on or else its last one, and its [permission mode](chat-ui.md#permission-mode), and you can pick another
agent. **Send** waits until the mode is known. A working agent gets the task in its queue (**Queue**).
Tick **In a new conversation** to start it afresh; the conversation it had stays in its
[earlier sessions](agents.md#earlier-sessions). `Ctrl+Enter` (`⌘+Enter`) sends. Nothing goes out
without you pressing it.

The task is then on [Tasks](#tasks) under **Handed out**, from its place in the agent's queue until you
accept or abandon it.

<a id="git-repositories"></a>

#### The hub knows which machine has a git repository

Each instance tells its hub which git repositories it can reach: the one its working directory is in,
and those up to three levels below it. When the agent you hand a task to doesn't work in the repository
you named, the box adds a line to your message with where it is on that machine (`The repository acme/api
is at /home/dev/api.`); untick **Tell it where … is** to leave it out. An agent that
[looks tasks up](#agents-look-tasks-up) can ask which agent has a repository too.

The report has a repository's owner and name from its `origin`, the host, the path, the branch and when
git last changed the checkout. It never has file contents, nor the URL's user and password; a
repository without an `origin` is left out, and several worktrees of one count as one. It goes a few
seconds after the instance starts and is looked at again every 10 minutes, signed like the other events,
to a hub only. `--report-git-repos=false`, or `report-git-repos: false` in
[`~/.agentapi/config.yaml`](cli.md#agentapi-server), turns it off for the machine's instances, and the
hub forgets what they said. It needs Tendyard 6.8 on both the hub and the instance.

<a id="usage-page"></a>

### Usage counts what the agents used

![The Usage page: the Limits card, then what the agents spent](screenshots/hub-usage.png)

**Usage** in the row above the page, or `u`, opens it; on a phone, the button at the top of the Inbox does. Its cards
are [Limits](#usage-limits), [Spend](#spend), [Tokens](#token-usage), [Providers](#provider-usage),
[Work time](#work-time), [Activity](#activity), [Trends](#trends), [Protocol drift](#protocol-drift)
and [Insights](#insights), and at the bottom [Versions](#versions). The chevron before a card's title
folds the card to its title and its 7 days' figure (Activity's: the year's; Trends': its range's); the
browser remembers which cards you folded.

The cards follow the hub's stream rather than a timer: when the limits, the usage or the activity
change, the hub tells the page (at most every 10 s, 30 s and a minute, and each hour, for a new day),
and the cards that show them read them again. A page in a background tab reads them once you come
back to it. With a hub before 6.2, which doesn't tell, the cards read on a timer as before.

### Usage limits

![The Limits card: three subscription accounts, the closest to a limit first; team@example.com opened to its 5-hour and weekly limits over the last 14 days, and an account last seen two days ago, dimmed](screenshots/hub-limits.png)

The **Limits** card, the first on Usage, puts every subscription account the agents run on side
by side: one row per account, named by its email address (else its organization), with its agent,
its plan, which agents use it (`3 agents on 2 machines`, and the [Tendyard accounts](agents.md#accounts)
it runs as), and each of its usage limits as a bar with how much is used and when it resets
(`resets in 2h 10m`). The bars take the colors of the chat's usage meter: amber from 80% or once
the agent says the limit is close, red from 95% or once it is reached. A limit whose reset time
passed shows `reset`. As in the chat, a tick marks now in the limit's window (`Now: day 5 of 7`): a
fill past it uses the limit up faster than an even pace. It needs an instance on Tendyard 6.4 or
later, which says how long the window is. The account closest to a limit comes first, and within it the fullest limit.
Pick an account for each limit's line over the last 14 days; hover a line for the share at that
time. An account no agent reported for a day is dimmed, last, with when it was last seen. Folded,
the card shows the fullest limit of the accounts that aren't stale.

The accounts come from the instances' summaries: Claude Code and Codex name the account they run on
(`usage.account`, see [Usage reports](agents.md#context-and-rate-limits)), with an ID that is the
same on every machine, so agents on several machines that share an account show as one row, and
two accounts of one machine (`agentapi account`) as two. Antigravity CLI doesn't name its account:
its agents on one machine count as one account, `Antigravity CLI on <machine>`. Claude Code and
Codex instances before Tendyard 6.1 don't count, since they may run on any of their machine's
accounts. Pi reports no limits.

Several agents report the same limit, some of them what they last heard hours ago, so the hub takes
a value only when an agent's report changed, and only when it is the best it has: a window that
resets later, or more of the same window used (use only grows within a window), or the agent's own
update of what it said before. It keeps each limit's value now and a sample of it on each change,
at most one per limit every 10 minutes, for 30 days. The card reads the limits again within 10 s of a
change.

### Spend

![What the agents spent: the last 24 hours and 7 days, how many agents report spend and how many spent this week, the agents that spent the most, and each machine, one with all its sessions](screenshots/hub-spend.png)

Once a minute, each instance works out from its agent's session logs what the agent's sessions in
its working directory cost over the last 24 hours and the last 7 days, and puts it in its summary
(`spend`). It is the API-equivalent cost: the tokens at the model providers' list prices, which a
subscription doesn't charge. Claude Code, Codex and Pi have it; Antigravity CLI and `native-demo`
show none.

A row shows its agent's last 24 hours (`$110/24h`), a group header its group's, and the top of the
list all of them; hover for the 7 days too. Usage has a **Spend** card: the 24
hours and 7 days of every agent that reports it, the five that spent the most this week, and
**By machine**, each machine's figures once the agents run on more than one. Under its title it
says how many of the agents report spend, $0 included, and how many of those spent this week, each
directory once, as the table lists them (`5 of 9 agents report spend; 3 spent this week`): agents
the hub doesn't follow now, Antigravity CLI and `native-demo` don't report it.

Two Tendyard instances of one agent in one directory of a machine read the same sessions and report the same
amounts, with the same `scope` (a hash of the machine, the agent, the directory and where the agent
keeps its logs). The totals count each scope once, with its latest figure (`updated_at`). An agent
the hub doesn't follow right now (stopped, unreachable, connecting) shows its last figure dimmed,
as last known, and the totals leave it out. A scope belongs to one machine, so the machines add up
to the totals.

A machine whose [launcher](#agentapi-host) reports its usage counts more in **By machine**: the
launcher reads every session log of Claude Code, Codex and Pi on the machine, those run in a
terminal or in a directory without a Tendyard instance too, and the hub adds the scopes no counted
agent reports to that machine's row, marked **all sessions**. A scope an agent reports still counts
once, with the agent's figure. The card's totals and its other tables stay the agents', so with
such a machine the rows can add up to more than the totals; the card says so under the table. The hub
keeps each launcher's latest figures in its database while they count (15 minutes), so a hub that
restarts shows the **all sessions** rows at once instead of after the next report.

The cards' tables name each agent's machine after its name, since agents on different machines
often share a name (their home directory's). **By machine** puts the most this week first and leaves
out the machines with none. With more than eight, the seven with the most show and the rest add up
in one row (**Other 9 machines**). Agents that don't report their machine add up under
**Not reported**.

### Token usage

![The tokens the agents used: the last 24 hours and 7 days, how many agents report tokens and how many used some this week, by kind, the agents that used the most, each group and each machine, one with all its sessions](screenshots/hub-tokens.png)

The pass that works out the spend also counts the tokens of the same calls: `spend` has them for the last 24 hours
(`day_tokens`) and 7 days (`week_tokens`), as `input`, `output`, `cache_write` (Anthropic's
five-minute and one-hour caches together), `cache_read` and their `total`. A call counts once, where
its cost does: a fork's copy of an earlier session's call counts in that session. Calls to a model
without a known price count their tokens and no cost. What Claude Code counted but didn't log call
by call (compacting the context) counts with the tokens its own count gives it.

`spend.providers` splits the same calls by [model provider](providers.md): for each
provider with calls in the last 7 days, its `provider` (`default` for the agent's own), `day_usd`,
`week_usd`, `day_tokens` and `week_tokens`, the most expensive this week first. A Codex call counts
toward the provider its log names; a Claude Code call toward the provider Tendyard last recorded
its session on (`~/.agentapi/provider-ledger.jsonl`).

Below Spend, the **Tokens** card has the 24 hours and 7 days of every agent that reports
them, by kind, the five that used the most this week, each group's when there are groups, and each
machine's when there are several. They add up as the spend does: each scope once, connected agents only. The
card says how many agents report them and how many used some this week. Counts are short (`950`,
`12k`, `3.4M`, `1.2B`); hover a total for the exact number. Rows have no room for another figure:
hover a row's spend for its last 24 hours of tokens.

### Provider usage

Below Tokens, once some agent has used a [model provider](#model-providers) besides its own in the
last 7 days, the **Providers** card has each provider's 24 hours and 7 days, from
`spend.providers`: the agents' own as **Own provider**, the others by the name the hub keeps for
them, else by ID (one defined only in a machine's config file). Each figure is the cost over the
tokens; a gateway's models often have no known price, so a provider whose calls cost nothing but
used tokens says **no price** rather than `$0`. The most spent this week comes first, then the most
tokens. The card's totals are the tokens that went to providers other than the agents' own; it
counts each scope once, connected agents only, and says how many agents report it: those without
calls in the last 7 days don't.

### Work time

![How long the agents worked: the last 24 hours and 7 days, the agents that worked the most, each group and each machine](screenshots/hub-work.png)

The hub times each agent while its row says it works (`working`): from the summary that starts a
turn to the one that ends it or asks you something. Waiting for you, idle, connecting, unreachable
and stopped don't count. The hub counts only what it saw, so time before the hub had this feature,
while the hub was down, and while it couldn't reach the agent isn't there. A summary stream that
drops ends the count at the last event it sent; a hub that stops ends it then. The agent counts
again from its next summary.

A row shows its agent's last 24 hours after the spend, with a timer (`2.3h`), unless it shows a
usage limit; hover for the 7 days too. Below Tokens and Providers, the **Work time** card has the 24
hours and 7 days of all the agents, the five that worked the most this week, each group's when there
are groups, and each machine's when there are several. Figures are rounded down: minutes under an hour (`45m`), tenths of an hour under
ten (`2.3h`), then hours (`31h`). Unlike spend, every agent counts, stopped ones too: the time is
the hub's own record, per instance.

The hub keeps the spans of the last 7 days in its file and sends what they add up to (`work`); the
page adds the span going on.

### Activity

![Each day of the last year shaded by work time, a day's tooltip with its work time, tokens and spend](screenshots/hub-activity.png)

Below Work time, the **Activity** card is a heatmap of the last year, as GitHub draws
contributions: a column per week, Sunday on top, today in the last column, a month's name above the
week it starts in. Each day's square is shaded by **Work time**, **Tokens** or **Spend**, whichever
you pick above the card (the browser remembers it): five shades, none for a day without any, then
four that each take a quarter of the days with any, so one busy day doesn't wash out the rest. Hover a square, or
focus the grid and move with the arrow keys, for that day's three figures. The days are those of
your browser's time zone; the page reads them again when the hub says the activity changed, at most
once a minute.

The card reads the hub's [usage history](#trends), the one record of what the agents spent and
worked, which Trends reads too: a day of the Activity card is the same day of Trends. Days before
the hub first kept it are blank, and the card says since when it keeps them. Work time adds up each
agent's spans, as the Work time card counts them; at the first start, the hub adds the 7 days of
spans it has of the instances. Spend and tokens count each scope once, as Trends counts them: the
agents' summaries' hours, the days the hub read from their logs before it recorded them or while it
missed them, and the sessions a machine's [launcher](#agentapi-host) reports outside Tendyard. The
history keeps hours apart for a year and a day, so each hour counts in its day in your time zone.

Before 6.2, the activity was a ledger of its own: each hour's totals, with no scope. On its first
start, 6.2 moves that ledger into the usage history, where an hour of it counts only for what the
history's own rows don't have of that hour, or of that UTC day's days read from the logs: a hub
that already recorded a day in its history keeps its own figures, and one that only had the ledger
keeps the ledger's, so nothing counts twice and no day is lost. In Trends, those hours count
under **Not reported** (**No group** by group), since the ledger had no agent, machine or model.

For the year in review (`GET /api/wrapped`), the agents and projects come from the same history:
the work time and spend of each agent type (`claude`, `codex`, `pi`, `agy`, `custom`, or `other`)
and of each project (the instances of one name; the ID of one without), from the first day the
history has (`breakdown_since`), each hour in its day as the totals have it. A scope's spend goes
to the agent and project of the instance that last reported it, under its current name. The ledger's
breakdown by UTC day, from before 6.2, counts where the history has less. The hub also counts three
things of the [issue dispatch](#issues) by UTC day, for a year and a day: the jobs that started,
the pull requests they opened, and the jobs that ended done with a pull request. Each round of a
job counts once in each.

#### Year in review

![The year in review: 883 hours of work with a bar per month, a 12-day streak, November and Thursdays, $1,985 and 2.5B tokens, each agent's share, the top projects, 117 issues to 88 pull requests, and the year's heatmap](screenshots/hub-wrapped.png)

**Your <year>** beside the Activity card's measures opens the year as one card to share: a dark
portrait card of colored blocks for every agent and machine the hub watches. It has the year's
work hours with a bar per month, the longest streak of days with work, the best month and
weekday, the spend with its tokens, each agent's share of the work, the top three projects, the
GitHub issues the dispatch took on and the pull requests it opened, a power level that grows with
the work hours (from Seedling to Forest Maker), and the year's days as a heatmap. **Download PNG**
saves it as `tendyard-wrapped-<year>.png`, at twice its size; **Copy image** puts it on the
clipboard where the browser allows. The card opens on this year, and in January on the year that
just ended; a switch shows the year before when it has any work.

The card counts what the hub kept: a hub that kept its activity from later than January 1 says
**Since** that day, and the agents and projects, which the hub records apart, say since when when
that started later. A hub without work in the year says so instead of a card of zeros.

### Trends

![The Trends card: what the agents spent each day of the last 30 days, stacked by agent with two series of sessions outside Tendyard, a day's tooltip, the legend and the last year as a heatmap](screenshots/hub-trends.png)

Below Activity, the **Trends** card shows what the agents spent, or the tokens they used,
each day of a range: the last **7 d**, **30 d** or **90 d**, this **Month** or this **Year**, with
**Cost** or **Tokens** picked beside it. Each day is a bar, stacked by **Agent**, **Machine**,
**Provider**, **Model** or **Group** (the browser remembers the three picks). The seven series with
the most spent in the range get a color each, in the same order whatever the measure; the rest add up
in a gray **Other**. Hover a bar, or focus the bars and move with the arrow keys, for the day's
figure and each series'. Above the bars are the range's spend, its tokens, its **Cache hit rate**
(the share of the input tokens read from the prompt cache: `cache_read` over `input`, `cache_read`
and `cache_write`) and its work time; below them, the legend with each series' figure, and the last
year as a heatmap, shaded as the [Activity](#activity) card shades. **Export CSV** downloads the
range: a row for each series of each day, with the cost, each kind of tokens and the work time.

Unlike the other cards, Trends reaches back two years. The hub keeps a usage history in its
database: for each scope, what it spent each hour, by [model provider](#model-providers) and model,
from the summaries' `spend.hours`, set to the latest figure, so a scope counts once however many
Tendyard instances report it and an hour still under way keeps growing; and each agent's work, from
the spans the [Work time](#work-time) card counts. A Tendyard instance before 6.1 doesn't split its
hours by model: they count under **Not reported**. Hours stay apart for a year and a day, then add
up into UTC days, which the hub keeps for two years (731 days).

The first time the hub records a scope, it also asks one of its Tendyard instances for what the
scope spent each day before (`GET /spend/history`), as far back as the agent's logs go, and keeps
those days. They end where the hub's own hours begin, so nothing counts twice. Claude Code removes
its session logs after 30 days by default: the days the hub read stay after the logs are gone. An
instance before 6.1 can't answer; the hub asks it again once it restarts or updates, logs that at
debug level, and says once how many such instances it has.

A summary lists 25 hours and a launcher's report 48, so a hub that was down longer, or an instance
it couldn't reach for that long, would miss hours. The hub keeps the hour it last heard of each
scope; when a report comes after a longer gap, it asks for the days of the missing hours, from that
hour to the first hour the new report lists (`GET /spend/history?from=&before=`, or the launcher's
next report), and keeps them as days. The hour it last heard of, which it recorded only up to then,
takes the logs' figure. An instance before 6.2 doesn't take `from`: its days count every call of
the day, so the hub keeps only the days wholly in the gap.

A machine's [launcher](#agentapi-host) adds the sessions no Tendyard instance reads. Every five
minutes it reports each scope of the machine, the same scope a Tendyard instance in the directory
reports, with its last 48 hours by provider and model. For a scope a connected Tendyard instance
reports, the instance's hours stand; otherwise the launcher's replace the same rows, so a scope's
hour is one row whoever reported it. A scope no instance ever reported shows by agent as
**<directory> (<agent>, outside Tendyard)**, and by machine under its machine. The first time the
hub hears of a scope from a launcher and has no days of it, it asks the launcher for them, as it
asks an instance: they end where the hub's own hours begin.

The days are your browser's time zone's: an hour counts in the day it starts in there, and a UTC
day of the folded days in the day its noon falls in. Spend counts each scope once, as everywhere;
work time adds up each agent's. Work time has no provider or model: split by them, it counts in the
days and the totals only. A series by agent is the scope's agent's name on its machine; by group,
the group its agent is in now.

### Protocol drift

![The Protocol drift card: by agent and CLI version, the keys the CLIs sent that this Tendyard doesn't understand, the agents that see each and how often](screenshots/hub-drift.png)

When an agent's CLI sends something its Tendyard doesn't understand, or its session logs hold it
([protocol drift](agents.md#protocol-drift)), Usage shows a **Protocol drift** card below
Trends. It groups what the instances' summaries report by agent and CLI version, newest first.
Each key has its kind (**Unknown type**, **Changed field**, **Log record**, ...), the agents that
see it (the first three open them) and how often they saw it in all, over the last 30 days. A row whose agent has drift
has a small plug mark after its CLI version, which says how many keys it has. The card folds like
the others and is gone while no agent has drift.

Drift that shows on many agents right after a CLI update is the first sign that the CLI changed its
protocol: check for a newer Tendyard, or report it. An instance forgets its drift when it restarts,
but the hub keeps what each instance reported in its database: each run's counts, added up, and when
it first and last saw each key, for 30 days after it was last seen. So the card survives a restart of
the hub or of the agents, and an agent the hub forgets takes its drift with it. A hub before 6.2
shows only what the instances report now.

### Insights

![The Insights card over 30 days: the events, the share of phone and desktop and of the chat in the hub, the most used features split by phone and desktop, the features nobody used, how the dialogs ended, how long approvals, questions and plans waited, the top errors and what got in the agents' way](screenshots/hub-insights.png)

The **Insights** card, below Protocol drift, shows which features of the chat and the hub's page
people use and where they get stuck, for the last 7, 30 or 90 days. It knows no user: the pages
and the instances count events, and the hub keeps the counts. It shows:

- the features by use, with how much of it was on a phone, and the features nobody used in the
  range (from the list of events below);
- each dialog's funnel: how often it opened, and how often it ended done, cancelled or failed;
- how long approvals, questions and plans waited for an answer (p50 and p90), in all and by the
  device of the chat that answered, with how they were answered;
- the errors the pages showed and the calls that failed, by a short code;
- what the instances saw of their agents: usage-limit stops, failed turns, errors, restarts,
  logins and failed updates;
- the share of phone and desktop, and of the chat in the hub's frame or on its own.

**CSV** downloads every row of the range: a day, an event and its properties, the count, and for
the waits the sum and p50 and p90 of the durations.

What is recorded is a fixed list of events, each a name and a few small values: the page's device
(`phone` or `desktop`, by its width and pointer), whether the chat runs in the hub's frame, the
agent type, a result (`done`, `cancel`, `error`, `approve`, `deny`, `answer`), a variant from the
event's own short list (such as `queued` for a message sent into the queue, or `pdf` for a
preview), an error code from a fixed list (`network`, `refused`, `server`, `conflict`, `busy`,
`download`, ...) and, for a request's wait, its duration. The list, with what each event means, is
`Vocabulary` in [`lib/insights/vocab.go`](../lib/insights/vocab.go); the hub and the instances
refuse any other event, property or value. Never recorded: who did it (no user, account, browser or
device ID), prompts, messages, answers, file names or paths, repositories, session titles, URLs,
addresses, tokens or error texts.

The chat sends its events to its instance (`POST /insights`, through the hub's proxy when framed)
every 30 seconds and when the page is hidden; the instance adds what it sees of its agent, counts
them by day and sends the counts to its hub every 5 minutes, signed like its other events
(`insights.batch`). An instance without a hub keeps nothing and tells its chat, which stops
sending. The hub's page sends its own events to the hub. The hub keeps the counts by UTC day for
90 days in its database. Nothing goes anywhere else unless you turn on
[reporting to your organization](#organization), which sends each day's counts.

![Hub settings at its Insights tab: what the insights keep, what they never keep, where, and the Keep insights switch, on](screenshots/hub-settings-insights.png)

**Insights** in the hub's settings turns them off (they are on by default). Off, the hub drops what
the pages and instances send and tells them: the pages stop sending, and each instance drops what it
records until the hub takes insights again (it asks with each batch). The counts kept stay until
they are 90 days old. A hub before 6.5 has no insights; its instances keep nothing.

<a id="organization"></a>

### Reporting to an organization

An organization can ask how its people use Tendyard. It runs a [collector](stats.md) and gives each
person a link. The **Organization** tab of the hub's settings takes that link, shows who would get what,
under which name and in exactly which form, and sends nothing until you turn it on. Then the hub reports a day's numbers
once the day is over (UTC): cost, tokens, work time, task counts and feature counts, never a question, an
answer, a project, a file, a machine's name, an account or a key. **Stop** ends it, and **Stop and erase
what was sent** has the collector erase your days too. [Turn reporting
on](stats.md#turn-reporting-on) has the details.

### Versions

![The Tendyard versions the agents run, on which machines, and how to update the older ones](screenshots/hub-versions.png)

Point at a row, or move the focus to it, for the Tendyard version its instance runs, next to its name
(`v2.0.0`); on a desktop the bar above an open agent always shows it. A version older than the hub's
shows in its row without that, and says **older**: the hub serves
its own chat to every instance ([Limits](#limits)), so those are the ones to update. Hover for both
versions. One older than 5.20.0, the oldest release the hub supports, says **unsupported** instead,
whatever the hub runs: the hub, its launchers and `join` dropped what such an instance needs, so
update it first. A development build (`0.0.0-dev`, or what `make build` stamps after a release, such as
`2.0.0-21-g61be34f`) compares with nothing: it gets no mark, and a hub that runs one marks none. An
agent the hub doesn't follow right now (stopped, unreachable, connecting) shows the version it ran
last, dimmed and unmarked. After an update and a restart, the row has the new version as soon as
the instance is back.

At the bottom of Usage, the **Versions** card counts the agents the hub follows by version,
with their machines, and says how many run an older version than the hub. Below, it counts the
agents' CLIs by agent type and version ([Updating the agents' CLIs](#updating-the-agents-clis)).

#### Updating from the hub

A Tendyard instance updates itself when the hub asks, if its machine allows it. **Update Tendyard…** in the
row's **⋯** menu asks you first. By default the update waits until the agent is idle: its task
finished, and no approval, question or plan waits for an answer. **Update now** doesn't wait: it
interrupts the task. The Tendyard installs the latest official release for its OS and architecture,
checked against the release's `checksums.txt`, waits as asked, and restarts in place, as
[`agentapi restart`](cli.md#agentapi-restart) does. The Tendyard instances of one machine share the
binary: the first one replaces it, the others only restart.

Before it restarts, the instance runs the new program with its own settings under
`agentapi server --validate`. If the new program wouldn't start with them (a flag or an agent it
doesn't take), the instance keeps serving and the update fails, saying why.

The row shows how far the update got: checking, downloading, waiting for the task, restarting.
While it waits for the task, **Cancel the update** in the **⋯** menu, or **Cancel** in the bar above
the open agent, calls it off. A failed update says so; hover for the error, or open
**Update Tendyard…** to read it and try again. Once the instance is back, the row shows its new
version.

On the **Versions** card, **Update the older ones** does this for every connected agent that runs an
older version than the hub and can update this way, all at once; the Tendyard instances of one machine take
turns on their own. It asks first, and says how many will start a new session. Then the card
says how many it asked, which agents it can't update, and why.

Each machine needs:

- **To allow it.** Updates from the hub are off by default. Turn them on once per machine: add
  `allow-update: true` to `~/.agentapi/config.yaml`, or join with
  `agentapi hub join … --allow-update`. Tendyard instances read it when they start, so restart them once
  (`agentapi restart --all`). Until then, the menu item says updates are off there, and its dialog
  shows the line to add.
- **Write access to its binary's directory.** The Tendyard replaces its own binary (symlinks
  resolved) and never runs `sudo`. A binary in a directory owned by root, such as `/usr/local/bin`,
  blocks it. The menu item then says it needs a one-time setup, and its dialog shows the command:
  it moves the binary to your `~/.local/bin` and leaves a symlink in its place. For
  `/usr/local/bin`:

  ```bash
  mkdir -p ~/.local/bin && cp /usr/local/bin/agentapi ~/.local/bin/agentapi \
    && sudo ln -sf ~/.local/bin/agentapi /usr/local/bin/agentapi
  ```

- **A state DB, to keep the whole conversation.** A Tendyard instance with a state DB keeps its conversation
  and the agent's session across the restart, and sends its queued messages after it. Each instance
  has one by default ([step 3](#3-join-each-machines-agentapis)). With the state DB off
  (`--state-db off`) the agent resumes its session (Claude Code, Codex and Pi), and its conversation
  is read back from the session's log, but queued messages and the settings chosen in the chat start fresh; the
  dialog says so.

#### Updating by hand

On the machine:

- `sudo agentapi update --restart` updates the binary and restarts the machine's Tendyard
  instances into it in place (without `sudo` when the binary is yours).
- To let the hub update them from then on, add `--allow-update`, which writes
  `allow-update: true` into the config file first.

#### Updating the agents' CLIs

The bar above an open agent shows the version of the agent's CLI next to the agent
(`Claude Code 2.1.302`), as its Tendyard reports it; a row and an agent card do while you point at them. Tendyard updates the CLIs that have
an update command (Claude Code, Codex, Pi and Antigravity CLI, when it starts their CLI directly), on a machine that
allows updates (the same `allow-update: true` as above).

**Update <agent>…** in the row's **⋯** menu asks first, as **Update Tendyard…** does. The Tendyard
runs the CLI's own update now, then restarts the agent into it on the same session: once the agent
is idle, or at once with **Update now**, which interrupts the task. If the CLI was the latest
already, the agent doesn't restart. The row shows how far it got (updating, waiting for the task,
restarting); while it waits, **Cancel the <agent> update** in the menu calls the restart off (the
installed release stays, and the agent runs it from its next start). A failed update says so, with
the installer's error.

On the **Versions** card, **Update the older agents** updates every connected agent whose CLI is
older than the newest version the hub sees of that agent type and that can update this way. It asks
first, then updates them one at a time: the next only after the one before installed, with a 2 s
gap, since the installers download from npm and GitHub, which limit the rate. **Stop after this one**
ends the queue. Then the card says how many it updated, which failed and why, and which it can't
update (updates off on their machine, or a CLI Tendyard can't update).

<a id="the-list"></a>

### The list exposes each agent’s state and actions

![Every state the list shows, below the pinned machines](screenshots/hub-list.png)

Each row shows the agent's name (`--name`, by default its working directory's name), what it waits for or does, how long ago, the agent and the machine;
a queue that isn't empty, what the agent spent and how long it worked in the last 24 hours
([Spend](#spend), [Work time](#work-time)) and a usage limit above 60% join them. A Tendyard instance
update under way, or one that failed, gets a line of its own
([Updating from the hub](#updating-from-the-hub)). [Pinned](#pinning) machines come first, in your
order. Within a [group](#groups), the rows sort by state in this order, then by name;
[Recent changes](#recent-changes) puts the agents with tasks first and sorts by the latest change
instead; [By machine](#by-machine) puts each machine's agents together in either. Each state is a
sprout with a face or a badge of its own, so it reads without its color. It sits still, and hops once when
the state changes, unless your device asks for less motion:

| Creature | Second line starts with | Meaning |
| --- | --- | --- |
| Orange, surprised, with an ! | Approval, Question, Plan | A request waits for your answer; the line shows it |
| Orange, surprised, with an ! | Login | The agent can't work until you log in on its machine |
| Orange, surprised, with an ! | Usage limit | A usage limit stopped its turn; queued messages wait for the reset |
| Blue, smiling, with a sparkle | Working | The agent works on the task shown |
| Blue, smiling, with a sparkle | Retrying | Its turn failed on an API error (a 502, say), and Tendyard tries it again by itself; the line shows the status and which try |
| Green, beaming, with a check | Finished | A task ended since anyone last looked at this agent |
| Pale green, beaming | (its title) | Idle, finished in the last 30 minutes (seen) |
| Beige, asleep, with a z | (its title) | Idle |
| Beige, asleep, with a struck-through badge | Muted | It needs you, and you muted that until it changes ([Muting hides attention until what the agent waits for changes](#muting)) |
| Dashed outline, with three dots for a mouth | Connecting | The hub is opening its summary stream, or opening it again |
| Grey, wilted, with crossed eyes and a red × | Unreachable | The hub hasn't reached it for 10 s; the line says why |
| Grey, wilted, with crossed eyes and a square | Stopped, Exited | The Tendyard stopped (or missed three heartbeats while unreachable), or its agent exited and Tendyard gave up starting it again |

Search (**/**) matches any word of a name, group, title, machine, agent or version. The chips under
it show all agents or only those that need you, work, finished unseen, or are offline. Once the hub
watches more than one kind of agent, a second row picks agents, with a chip for each kind it
watches: Claude Code, Codex, Pi, Antigravity CLI, and **Other** for the rest (`native-demo`, or one that hasn't reported its agent yet). Pick several to see any of them; pick one
again to take it out, or **Any agent** to clear them all. An agent shows when it matches the search,
the state and one of the agents picked. Each chip counts what the other row lets through, so its number is what picking it
shows; the search doesn't change the counts. **Show all** on an empty list clears all three. Each
browser remembers the agents picked. When a row is wider than the list, swipe it, turn the mouse's wheel
over it, or click the arrow at its end.

![The list filtered to Claude Code and Codex agents that need you](screenshots/hub-agent-filter.png)

The header says whether the hub's stream is live and how many agents there are; the tab's title and
icon count the ones that need you, so a pinned tab shows it. The stream reconnects as the chat's
does, and a stream silent for 45 s (the hub sends a heartbeat every 15 s) counts as lost.

"Finished" follows the agent's unread mark, which every client of that instance shares: opening it
in the hub, or in its own chat, marks it read everywhere.

The hub works out each row's state. A page older than the hub, kept open across an update, shows
a state it doesn't know as Unknown, a grey sprout with a question mark; reload the page.

<a id="idle-and-stopped"></a>

### Agents at rest fold away

An agent with nothing new for a while goes to **Idle and stopped**, the last section of the list, which
starts folded: one that stopped a day ago, and one that has been idle or [muted](#muting) for three
days. Tap the header to open it; the browser remembers that. As soon as something changes, the agent
goes back to its place. [By machine](#by-machine), a machine goes there only when all its agents rest.
[Pinned](#pinning) machines never do, and a filter or a search shows the agents that match wherever
they are.

### Groups

![A row's menu on a phone: Pin to top, its group, a new one, and Forget](screenshots/hub-phone-menu.png)

Sort the instances into groups of your own, by client, project or machine. The **⋯** at the end of
each row moves the instance to a group, to a **New group…**, or to **No group**. The same menu pins
it ([Pin machines to keep them above the rest](#pinning)), mutes it ([Muting hides attention until what the agent waits for changes](#muting)), updates its Tendyard
([Updating from the hub](#updating-from-the-hub)) and forgets a stopped one
([Add instances by URL and forget those no longer needed](#adding-and-forgetting-instances)). Groups are kept on the hub,
so the phone and the desktop show the same ones, and an instance's own events never move it. A
change the hub refuses or doesn't get (a group, a pin, a mute, a forget) changes nothing and says
why in a notice.

Once there is a group, the list gets a header per group, by name, with the instances in no group
last under **Ungrouped**, in [By machine](#by-machine) too; [Recent changes](#recent-changes) shows no
group headers. A header shows
how many instances the group has and, in amber, how many need you, so a folded group still tells
you. Tap a header to fold or unfold it; each browser remembers which groups it folded. The pencil
renames the group, moving all its instances. A group name has at most 40 characters, and a group
with no instance left disappears.

### Recent changes

![The list by the agents' latest changes: the pinned machines, then one list without group headers, the most recent first](screenshots/hub-recent.png)

The switch beside the search sets the list's order. **Groups**, the default, is the order above:
what needs you first within each group. The [By machine](#by-machine) toggle beside it puts each
machine's agents together, in either order. **Recent changes** is one list below the
[pinned](#pinning) agents, whatever the group: first the agents that have had a task (one runs,
finished, or ran before), then those with no task yet and the muted ones, each part with the most
recent change first, so an unused agent that just reconnected doesn't push the others down. Each row
then shows how long ago it last changed and, where there is room, its group. The filters and the
search apply in every order, and `j` and `k` follow the rows as they show. Rows move as the agents
change; the open one stays selected. Each browser remembers its order.

These count as changes: a new state (it needs you, works, finishes, waits, stops, or the hub loses
or finds it), a new task, something new to wait for (a request, a login, a usage limit), a new
title, a change in the queue, an update of Tendyard or of the agent CLI under way and a new version. These don't: heartbeats, what
people do (a group, a pin, a mute, reading a finished task), the spend, work time and usage
figures, the agent's messages while it works, and a summary stream that drops and comes back
within 10 s.

The hub records when each instance last changed (`changed_at`) and keeps it in its file, so
restarting the hub doesn't reorder the list. For a new instance, that is when the hub first saw it.

### By machine

![By machine in the groups: the pinned machines, then each group with a card per machine, a tab per agent and the picked one below](screenshots/hub-machines.png)

A machine often runs two or three agents (Claude Code, Codex, Pi) in the same directory, so their
rows look alike. **By machine**, the toggle beside the order's switch, puts each machine's agents
together in one card, in either order; each browser remembers it. The card's first line is the
machine's host name alone, wrapped rather than cut; the start most machines' names share (such as
`coder-<user>-`) is dimmed, so the rest tells them apart.

Below the name, each agent has a tab with its mark and a dot in its state's color: amber when it
needs you, blue while it works, green when it finished unseen, grey when muted, stopped or idle, red
when unreachable. An idle agent's dot is a green ring for 30 minutes after it finished, seen or not,
so the agents that just ran stand out, and a grey ring until it has run (a task, or work the hub saw
this week), so a tab says its state without its label. The picked tab also says the agent's short name (Claude, Codex, Pi);
hover over the others for theirs. Tabs keep their order, by agent, whatever their states. Beside
them is what the agents share: their Tendyard version and what they spent in the last 24 hours. A
card with one agent shown (the only one, or the only one a filter lets through) has a label instead
of a tab, and its spend only once, below. Under the tabs, the card shows one agent: what it waits
for or does, how long ago, and its spend, work time, queue or usage limit, with its directory's name
when the host name doesn't contain it and its version when the card's agents don't share one. Click it to open the agent; its **⋯** menu is a list row's: pin, mute, group, update,
forget. A click on a tab opens that agent, as a row would.

In **Groups**, the groups stay, and within one the machine whose agent needs you the most comes
first, then by name. A machine whose agents are in different groups has a card in each, with that
group's agents. The card shows the agent open beside the list when it is one of its own; otherwise
the tab picked last on it (the browser keeps it across reloads), else the agent that needs you the
most.

![By machine in the recent order: a card per machine, the machine of the latest change first](screenshots/hub-machines-recent.png)

In **Recent changes**, there are no group headers: one card per machine, the machine whose agent
changed last first, in the order of the [recent](#recent-changes) rows. The card's header says how
long ago that change was. The card shows the agent open beside the list when it is one of its own;
otherwise the tab picked on it, as long as you picked it after the card's latest change; else the
agent that changed last. So a pick stays until something on the machine changes, and then the card
shows what changed. The panel names the agent's group and how long ago it last changed, as a
recent row does. Picks in Recent changes are separate from those in Groups.

`j` and `k` step from card to card, to the agent the card shows, and ← and → show the card's other
agents there without opening them; `Enter` opens the one shown. On the tabs themselves, ← and →
(and `Home`, `End`) move between them, and `Enter` opens one.

In both orders, [pinned](#pinning) machines keep their cards on top, and an agent that doesn't report
its machine keeps a row of its own. The filters and the search apply to each agent: a card has tabs
for the ones that match and disappears when none does, and the search matches the machine's name
too. A machine with one agent has one tab. The section headers count agents, not machines. With
**By machine** off, both orders show a row per agent, below the pinned machines.

<a id="pinning"></a>

### Pin machines to keep them above the rest

**Pin machine to top** in an agent's **⋯** menu keeps its machine, with all its agents, at the top of
the list, under **Pinned**, in every order. The pin button on a [machine's card](#by-machine) does
the same. An agent that starts on a pinned machine later is pinned with it. A new pin goes last.
**Move up** and **Move down** in the same menu move the machine past the next pinned one the list
shows, and **Unpin machine** takes it out. `p` pins or unpins the machine of the row with the focus.
An agent that doesn't report its machine is pinned alone.

A pinned machine shows only there, not again in its agents' groups or below in the recent list. One
with several agents is a card with a tab each, with [By machine](#by-machine) off too; one with a
single agent is then a row, with a pin after the name. Both name the agent's group. The section's
header counts its agents and those that need you, and folds like a group's. Below it, the rest of the
list gets headers too: the groups and **Ungrouped**, or **Recent changes**. The filters and the
search apply to pinned machines as well: an agent they leave out is hidden, and the section
disappears once none is left.

Pins are kept on the hub, like groups, so every browser shows the same ones in the same order.
Pinning, unpinning and moving a machine aren't changes for [Recent changes](#recent-changes).
Forgetting a machine's last agent drops its pin. A hub before 6.7 pinned agents one by one: after the
update, the machine of each agent pinned there is pinned.

<a id="muting"></a>

### Muting hides attention until what the agent waits for changes

![A muted row: what it waits for, out of the way](screenshots/hub-muted.png)

An agent may wait for something you won't do soon, such as a login on a machine you don't use it
on. **Mute until it changes** in its **⋯** menu takes it out of what needs you: it stops counting
in **Need you**, the group's badge, the tab and the Inbox, and sends no notification. The row
stays, grey, with a struck-through bell and what it waits for. The mute lasts as long as that
does: once the agent logs in, or asks something else (another request, a usage limit), it counts
again. **Unmute** in the same menu ends it sooner. Mutes are kept on the hub, like groups.

<a id="opening-an-instance"></a>

### Open an instance through the hub’s chat proxy

![An agent open beside the list, its approval ready to answer, its machine's agents in the bar](screenshots/hub-instance.png)

Pick a row or a card to open the agent's chat beside the list: everything the chat does works here,
answering requests included. The bar above it shows the agent's state, agent, machine and Tendyard
version, with the chat's own search, terminal and Explorer buttons. When the machine runs other
agents the hub watches, the bar has a button for each of them too, in any list order: their marks
with the same state dots as the [By machine](#by-machine) tabs, the open one marked. A click opens
another in its place, so you switch between Claude Code and Codex on one machine without the list.
The hub keeps the last few agents you opened loaded (four, two on a phone), so going back to one
shows it at once instead of loading its chat again. A chat kept out of sight holds no connection:
a few seconds after you switch away it closes its event stream and terminal, and when you come back
it picks up what changed meanwhile ([Connection and caching](chat-ui.md#connection-and-caching)).
The list's states, badges and alerts come from the hub's own stream, so they keep following every
agent. When the hub restarts on another release while the page is open, a note offers to reload the
page (**Reload**). A page that then needs a part it hasn't loaded yet, which the new release no longer
has, reloads by itself, or asks first when that would lose something you typed. Until it reloads, each chat kept from before loads the new release the next time you
open it, and the one you are looking at stays as it is, draft and all, until you switch away and
back.

**New tab** opens the chat on its own, and **×** goes back to the Inbox, past Issues too when you
opened the agent from there; **Esc** steps back one level (from an agent opened from Issues, to
Issues). The hub's mark at the top of the list also goes back to the Inbox from anywhere. Each
agent you open is a page in the browser's history, so Back returns to the agent before it, and from
the first to the page you came from; **×** returns to the Inbox at once, past them all. The URL keeps the agent (`#<id>`), so a reload or a bookmark
comes back to it. A Tendyard instance update under way shows in the bar too, with **Cancel** while it waits
for the task ([Updating from the hub](#updating-from-the-hub)).

### Favorites

![Hub settings: the favorites, each with its buttons](screenshots/hub-settings-favorites.png)

Favorites are prompts you send often, kept on the hub. The gear in the header opens **Hub
settings** at its **Favorites** tab (the others are [Providers](#model-providers),
[Accounts](#login-tokens), [GitHub](#github-settings), [Machines](#machines), [Push](#push), [Insights](#insights), [Tasks](#tasks) and [Organization](#organization)), which lists them, and adds, edits, deletes and moves them up and
down. Each has a prompt of up to 20,000 characters and an optional title of up to 100; without a
title, its first line names it. The hub keeps up to 100. A change is saved at once, and every page
signed in to the hub shows it, so your phone and desktop have the same favorites. **Undo** brings
back the last one deleted. In the editor, ⌘/Ctrl+Enter saves and **Esc** cancels.

![The ☆ menu in the composer of an agent opened from the hub](screenshots/composer-favorites.png)

In the chat of an agent you open here, **☆** in the composer lists the favorites, each with its
text on one line. Picking one inserts it in the message without sending it: an empty message
becomes the favorite, and otherwise the favorite is a paragraph of its own at the end, with the
cursor after it. Ctrl/⌘+Z takes it back out. Past seven favorites, a search box filters the list,
and typing in the list types in it. **Manage favorites…** opens the hub's settings at the
favorites. The menu shows even before the first favorite, with that link. A chat opened on its own,
in a new tab or at its Tendyard's URL, has no ☆.

### Model providers

![Hub settings: the Providers tab, with two providers, their endpoints, models, keys, usage and health, and one's model prices](screenshots/hub-settings-providers.png)

The hub keeps [model providers](providers.md) for every machine that reports to it:
endpoints such as a LiteLLM gateway that Claude Code and Codex sessions can switch to. The
**Providers** tab of **Hub settings** lists them, and adds, edits and deletes them. Each has an ID
(lowercase letters, digits, `-` and `_`), an optional name, a base URL, an optional Anthropic base
URL, an API key and the models it offers; without models, each instance asks the
provider's `<base_url>/models`. The hub keeps up to 50. The key is write-only: the page shows
whether a provider has one, and a key left empty in the editor keeps it only while the provider ID and
endpoints stay the same. Enter the key again after changing either endpoint; **Remove the key**
removes it. An ID can't change once added. Saving includes the list's revision, so saving after another tab
saved since you opened yours gets a conflict instead of overwriting that tab's changes.

![The editor after Check connection: the provider answered with six models, two of them picked](screenshots/hub-settings-provider-check.png)

**Check connection** in the editor asks the provider for its models from the hub, with the key typed
or, at an unchanged endpoint, the one the hub keeps. It says how long it took and how many it listed,
or why it failed (a refused key, an endpoint changed without its key, a URL without the API, a provider
the hub can't reach). A result applies only to the fields it checked, not to edits made while it ran.
Tap the models to offer only those; none picked offers all of them.

Each Tendyard that reports to the hub asks it for the providers when it starts and every minute
after, in a request signed with its machine's key. The answer has their keys, encrypted with a key
derived from that machine's key (AES-256-GCM), so they don't cross the network in the clear over
plain HTTP, and another machine's key can't open them. A separate proof binds that answer to the request's nonce, so an observer can't replay an old
provider list. A change reaches the chats within a minute. On a machine, a provider of its own
config file wins over the hub's with the same ID.

Once some agent reports its providers, each provider in the tab has a line of what the agents used
it for: its tokens and their cost (or **no price**) in the last 24 hours and 7 days, counted as the
[Providers card](#provider-usage) counts them, or **No calls in the last 7 days**. A provider the
agents called in the last hour has a second line of how it answered them, through each instance's
[provider proxy](providers.md): the calls, the share that failed, the median time to the first byte
and the last error with when, added up over the instances the hub follows (`provider_health` in
their summaries). It turns amber while the provider fails (the latest call failed, or half of the
hour's); hover for the full figures.

The hub prices its providers' models at OpenRouter's list prices
([Prices](providers.md#prices)), and each instance uses those prices for provider calls. The hub
fetches OpenRouter's public list (no key) once a day while it has providers, and when you select
**Refresh prices** at the top of the tab. It keeps the last list in its database for offline
pricing. A refresh also has each provider that defines no models list them, with its key. Under each
provider, **Prices** folds out its models: each one's price per million tokens (input / output; hover
for the cache's) and the OpenRouter model it comes from, **auto** when matched by name, **picked**
when chosen. **Change** opens a picker that searches the hub's copy of the list, starting from the
model's name, with **No price** and **Automatic** (back to the match by name). A pick saves the list
as the editor does, with its revision. A line under the list says how old the prices are, and why the
last refresh failed, if it did; the hub then keeps the prices it had.

Every machine that joined the hub gets the keys: anyone with a machine's key can. Give the hub only
keys you would give each of those machines, and each agent that runs on the provider.

### Login tokens

![Hub settings at its Accounts tab: a Claude Code token two machines took, and a Codex token that expires in 41 days](screenshots/hub-settings-accounts.png)

Machines without a browser are tedious to log in, one terminal at a time. The **Accounts** tab of
**Hub settings** does it once: make a login token on your own computer, enter it, and pick the
machines that get it. None is picked until you pick it. Within a minute, an agent there that waits
for a login starts by itself.

- **Claude Code:** `claude setup-token` prints a token that works for a year. It needs a Pro, Max, Team
  or Enterprise plan. On it, Claude Code has no claude.ai connectors or Remote Control, and may not
  report the account's [usage limits](#usage-limits).
- **Codex:** create an access token on ChatGPT's [Access tokens](https://chatgpt.com/admin/access-tokens)
  page, with only the **Codex** scope if it asks for scopes; the form lists the steps. Only ChatGPT Business and
  Enterprise workspaces have them. You choose how long it works. If the page doesn't open, a workspace owner has to allow
  access tokens and local Codex use first, in [Permissions & roles](https://chatgpt.com/admin/permissions)
  ([OpenAI's guide](https://learn.chatgpt.com/docs/enterprise/access-tokens)).

The agent's own login always comes first: Tendyard asks the CLI, and uses the token only when the CLI
says it isn't logged in. Only the `default` [account](agents.md#accounts) uses it; an account you
added waits for its own login. A machine takes one token per agent.

Enter the last day the token works, as the hub can't read it from the token. The Inbox reminds you from
five days before; after that day the hub no longer gives it out. To replace a token, edit its entry and
enter the new one. A token that Anthropic or OpenAI refuses shows on the agent as **didn't accept the
login token**, and is tried again after 5 minutes, or once you replaced it.

Taking a machine off, or deleting the entry, stops the hub giving the token out. An agent that already
runs on it keeps it until it restarts, and the token itself still works: if it leaked, revoke it at
Anthropic or OpenAI.

Only a machine with [a key of its own](#machines) can be picked, because any machine with the shared
secret could ask in another's name. Revoking a machine's key takes its tokens away too. The token
crosses the network sealed with the machine's key, as the [providers](#model-providers) do, and the
hub's pages and API never show it again. The agent that runs on it can read it, unlike a provider's
key: pick only machines whose agents you trust with the account.

<a id="machines"></a>

### Machines

![Hub settings at its Machines tab: the hub still accepts its shared secret, used by one machine; two machines with their own keys, one of them reporting its usage, one on the shared secret, with Give own key, and one revoked](screenshots/hub-settings-machines.png)

**Machines** in the hub's settings lists each machine that joined: **Own key** (with the key's
fingerprint, when it was issued and when the machine last signed with it), **Shared secret** (a
machine the hub heard from with the shared secret of a hub set up before 6.1, in the last day) or
**Revoked**. A line on top says whether the hub still accepts its shared secret, and how many
machines use it.

- **Give own key** moves a machine from the shared secret to a key of its own, without anyone
  logging in to it; **Give N machines their own key** does it for every machine that can. Its
  instances and launcher keep running and sign with the key within seconds. A machine that can't get
  one this way says why ([Moving machines to their own keys](#moving-machines-to-their-own-keys)).
- **New join code** makes a code for a machine that hasn't joined, or one on the shared secret. It
  works once, within an hour. **Join code** on a machine makes one for that machine alone, such as
  to give it a new key after it was set up again.
- **Revoke…** asks again, then refuses the machine's key at once: its events, provider sync and
  launcher requests. The hub keeps following the instances it already reads; forget them to stop.
  A join code for the machine admits it again, with a new key.

On the machine, `agentapi hub rotate` trades its key for a new one, signed with the old one, which
stops working at once. It applies the new key to the running Tendyard instances, as `join` does,
and the launcher reads it from the config file.

A machine whose launcher reports its usage says when it last did (**usage reported**). The hub
takes the report only signed with the machine's own key, not the shared secret.

### GitHub settings

![Hub settings: the hub's GitHub App, where it is installed and on which repositories](screenshots/hub-settings-github.png)

The **GitHub** tab of **Hub settings** shows the hub's GitHub App. The app lists the
[Issues](#issues), and the jobs push branches and open pull requests as the app. On the Issues page,
the app's name beside **Issues**, and **GitHub settings…** at the foot of the repository menu, open
it too. It has the app's name, linked to its page on GitHub, and the account or organization that
owns it. Below, each account the app is installed on has its picture, **All repositories** or how
many were selected, and the names of the first few. The tab and the Issues page read the app again when
the hub's page shows again, so coming back from GitHub is enough to see a change.

The app asks for read and write on Contents, Pull requests, Issues and Workflows. GitHub refuses a
GitHub App's push that changes `.github/workflows/` without Workflows, so a job can change CI too:
review such a change before you merge it, as a pull request from a branch of the repository runs
its workflows with the repository's secrets. An app without Workflows gets its jobs' tokens
without it, the hub logs that once for each repository, and such a push is refused. Add
**Workflows: Read and write** in **App settings on GitHub** (Permissions & events, Repository
permissions), then accept the new permissions on each installation; the hub asks for it again
within the hour.

- **Choose repositories** opens GitHub in a new tab, where you install the app on another account
  or pick the repositories of one it is on. **Change** beside an account goes straight to its
  installation.
- **App settings on GitHub** opens the app's settings: its name, permissions, and **Delete GitHub
  App**.
- **Reconnect…** registers a new app, for your account or an organization (the current one when
  the app is an organization's), from the hub's `/github/connect`. The hub keeps its current app
  until GitHub hands the new one back, so leaving the flow on GitHub changes nothing. Then install
  the new app; until you do, jobs can't get repository tokens and Issues lists nothing. The old
  app stays on GitHub: delete it in its settings.
- **Disconnect…** asks first, then the hub forgets its app (`DELETE /api/github`): its key and
  where it is installed. The jobs at work can't get new repository tokens, so their pushes and pull
  requests fail once the token they have expires, within the hour. Issues needs GitHub connected
  again. The app stays on GitHub, installed where it was, until you delete it there.

Without an app, the tab has the same **Connect GitHub** as Issues, for your account or an
organization.

### Issues

![Issues: the board by stage, what needs you first](screenshots/dispatch-issues.png)

**Issues** hands GitHub issues to agents on your machines, through the hub's
[issue dispatch](specs/issue-dispatch.zh-TW.md) (in Traditional Chinese; the
[flow](specs/issue-dispatch-flow.zh-TW.md) has the pictures). **Issues** in the row above the
page (on a phone, the bar at the bottom), or `i`, opens it; the count beside the name is of the issues
that need you: a failed job, a pull request in review, an agent that waits on you. `Esc` goes back to
the Inbox.

The page puts the issues of the repositories it shows on one board. The headline says what needs
you, and the line under it counts the stages. The bar under them shows how many issues are at
each stage, To do, In progress, In review and Done, in proportion; In progress also says how many
of its issues wait on you and how many failed. Below are the machines whose launchers report:
online or not, their jobs against their room (●●●○), and the agents each runs. An offline machine
has **×**, which forgets it after a dialog: the hub drops the machine and the launcher token it
pinned its name to, so a launcher set up again, with a new token, can join under the name. The
button is off while one of its jobs still works (all but done, stopped and failed); stop them
first. Nothing changes on the machine, and a launcher that reports again shows up again. Then the
issues, by section:

- **Needs you**: a failed job, then an agent that waits on you (an approval, a question), then a
  pull request to review.
- **Working**: the agents at work, the longest first, each with what it does now.
- **To do**: the open issues no agent has.
- **Done**: those done or stopped, the latest first; **Show all** past three. The hub keeps an
  ended job for 30 days; **Clear** beside the heading forgets those the section shows now, after
  you confirm: their runs and spend go, the cost comments stay on GitHub, and an issue still open
  is back under To do. A job stopped while its machine was offline stays until the machine lets
  it go.

![Clear asks first, and lists the ended jobs it forgets](screenshots/dispatch-clear.png)

A card shows the issue's number, state and title, the agent and machine on it, its pull request,
what its runs cost and how many there were, and the one thing its state asks for: **Assign**,
**Answer**, **Review #21**, **Retry**. When a card changes state, it moves to its new section. The
page gets the machines and jobs from the hub's stream as they change. What you do on the page
shows at once, as the hub answers it; the stream takes over from there.

The repository menu at the top picks the board's scope. **Recent repositories** shows the open
issues of the 20 repositories the hub's GitHub App can see that were pushed to or changed last, and the
jobs of all of them. Pick one repository to see only its issues; past eight, a search box finds
one. The page keeps the choice.

#### Assigning an issue

![The agents and machines an issue can go to](screenshots/dispatch-assign.png)

**Assign** gives the issue to the agent and machine the button shows. That is the machine the hub
would pick (one that has the repository, then the least busy one) with its default agent, or the
agent you picked by hand last, on a machine that runs it. The arrow beside it lists every agent with
the machines that can take the issue, and greys out the others with the reason: offline, full,
doesn't run that agent, or doesn't have the repository and doesn't clone. A machine you pick there
gets the issue. `a` assigns the issue whose card has the focus. Without a machine that can take it,
the button says why.

The issue is **Starting** on that machine at once: the hub holds its place there, and the machine
clones or fetches the repository and starts the agent after, which for a big repository can take
minutes. The card then shows the agent working, or the job failed with why. A machine that turns out
to be full hands the issue to another the hub would pick, unless you picked it by hand.

#### An issue's detail

| An issue in review | A failed job |
| --- | --- |
| ![The detail of an issue in review, with the messages it was sent](screenshots/dispatch-review.png) | ![A failed job: why, its log, and Retry](screenshots/dispatch-failed.png) |

A card opens the issue's detail, beside the board on a wide screen and over it on a narrow one. Its
top box says the issue's state in a sentence, with what its agent does or asks now, and the actions:
**Retry with …**, **Answer in the chat**, **Review #…**, **Open chat**; then **Switch agent**,
which keeps the branch, the worktree and the pull request, and **Stop**, which deletes the branch.
Both ask first:

| Switch agent | Stop |
| --- | --- |
| ![Switch asks first](screenshots/dispatch-confirm-switch.png) | ![Stop asks first](screenshots/dispatch-confirm-stop.png) |

Below that are the job's spend, runs, agent time, elapsed time and tokens, the issue's description,
and its timeline, the latest first:
each run (the agent and machine, when it ran, what it cost, how it ended), and each message its
agents were sent, from this page or from a review or `/agent` comment on GitHub. The hub keeps the
last 50 messages of each job. **On the machine** has the branch and the worktree to copy. While
the agent works, the box at the bottom sends it a message (⌘/Ctrl+Enter).

A run counts the task events of its own Tendyard process only (the `server_id` the launcher reported
for it), so a late event from an earlier run can't move or charge the current one.

The hub also needs to read that instance itself: it takes a task event only while it reads the
instance the event names, as that run, at an address of the job's machine (the host of its launcher's
URL, or a name with the same address). An event that comes before the hub reaches the instance, such
as just after it started, is dropped. An
event for an instance the hub reads on another machine changes nothing; the hub logs "Refused a task
event of an instance the hub doesn't reach on its job's machine". A launcher and its Tendyard instances that
name the machine differently in their `public-url` (an address and a name with another address) hit
this too. The events are signed with the key of the machine they claim, so another machine can't
send them in the job's Tendyard's name; an agent on the job's machine that reads its key still can ([Tokens grant shared access across trusted machines](#tokens-and-security)).

A run's spend and agent time don't depend on those events. The hub takes them from what it reads of
the run's Tendyard, under the same checks: the spend of each hour in its summary (the agent's sessions
in the job's worktree, subagents included; the summary lists the last 25 hours, so the hub catches up
after a restart or a stretch without the instance), and the time the hub saw it working. The task
events still count the tasks; where they add up to more than the hub read (the hub reached the
instance after hours had left its summary), the run shows theirs, and only then does the cost comment
say the hub may have missed some. The detail's **Elapsed** and the comment's 總經歷時間 are from the
first run's start to the last one's end.

#### The list's rows

![The agents of issues in the list, each with its issue](screenshots/dispatch-list.png)

The row of an agent that works on an issue has a chip under it: the issue's stage and its pull
request, or the issue itself where the row isn't named after it. The chip opens the issue in
Issues.

#### New issue, and a hub without GitHub

**New issue** (or `n`) opens an issue on GitHub as the hub's app, in the repository picked, and with
**Assign to** on, hands it to an agent at once (⌘/Ctrl+Enter).

![Issues before GitHub is connected](screenshots/dispatch-no-github.png)

Before the hub has a GitHub App, Issues shows **Connect GitHub**, which registers one from a
manifest, for your account or an organization. [GitHub settings](#github-settings) changes the
app's repositories, connects another app, or disconnects it. An issue can still be started by its reference
(`owner/repo#12`, or its URL); the machine then works with its own GitHub login. The machines show
above it, with **×** on an offline one, as on the board. Without a launcher on any machine, the page
shows the command that installs one. A machine that joined the hub needs no launcher for its
Tendyard instances to show in the list; it needs one only to take issues
([`agentapi host`](cli.md#agentapi-host), which also covers machines without systemd).

| The board on a phone | An issue on a phone |
| --- | --- |
| ![Issues on a phone](screenshots/dispatch-phone.png) | ![An issue's detail on a phone](screenshots/dispatch-phone-detail.png) |

#### On GitHub

What an issue's work looks like on GitHub, from
[k1dav-c/agentapi-demo](https://github.com/k1dav-c/agentapi-demo), a public repository kept for these
pictures. When an agent starts, the hub says so on the issue, as its GitHub App, with the
instance to open in the hub:

![The hub's comment on the issue: Claude Code started on a machine, and the instance to open](screenshots/github-issue.png)

The agent opens a pull request that closes the issue. A review that asks for changes, or a comment
that starts with `/agent`, goes to the same agent through the
[workflow](../examples/issue-dispatch/README.md); it pushes to the branch and says on the pull
request what it changed:

![A review and an /agent comment on the pull request, each answered by the agent with a push and a summary](screenshots/github-pr-review.png)

When the pull request is merged or closed, the hub posts what the job cost, with its runs, tasks,
work time, tokens and elapsed time, and deletes the branch:

![The cost summary the hub posts on the merged pull request, and the branch it deleted](screenshots/github-pr-cost.png)

<a id="tasks"></a>

### Tasks

![The Tasks page: the overview of today, each agent's newest task with its earlier ones under it, one of them opened out, and a card open beside the list with Show in chat](screenshots/hub-tasks.png)

**Tasks** in the row above the page (or `t`) has a card for each task your agents worked on, the latest first.
An agent's tasks are stacked as a phone stacks notifications: its newest is on top, and a line under it says how
many came before and what of them wants a look, such as **9 earlier · 2 to review · 1 failed**. Press it
to open them in place. A task that is queued or running is never under another. A search or a chip
lists every task it finds on its own.

Above them, the overview counts the tasks that run now, those you [handed out](#follow-handed-out-tasks)
and didn't accept or abandon yet (**To review**), and today's: done, failed (or stopped by a usage limit), work time
and cost at list prices. Press **Running** or **To review** to list those tasks. The bars are how many
tasks ended on each of the last 7 days; where there is no room for them, as on a phone, they are left out.

A card stays after its agent, its session or its machine is gone. The search looks in what was
asked, the reply, the agent, its session, directory and machine, and your note: every word must be
there, in any order and any case, and two characters are enough for Chinese. The chips show only
the tasks you [handed out](#follow-handed-out-tasks), or those that are running, completed, failed or
stopped by a usage limit. A running task whose instance stopped or was forgotten says **Cut off**, and
one whose agent asks you something says **Waits for your answer**.

A card opens beside the list (over it on a narrow screen) with your message, the agent's last
reply, the errors, the cost, how long it took and when things happened to it:

- **Show in chat** opens the agent at that task, reading the earlier ones first when it must. If
  the agent has moved to another conversation since, the chat says so; look in its
  [earlier sessions](agents.md#earlier-sessions).
- **Accept**, **Needs redo** or **Abandon** is your review, with a note if you like. Press it again
  to take it back. The first two are on the list's cards too, by name. **Needs redo** asks what should
  change, as in the [Inbox](#inbox), and sends it to the agent as your next message, with the same text as
  the note. When the agent is gone, can't be reached or has another conversation open, nothing is sent:
  the card only keeps the verdict, and the page says why. **Accept** and **Abandon** send nothing.
- **Delete…** empties the card for good, the database's file included. Only when it was deleted
  stays. The [backups](#storage-backup-and-downgrade) taken before keep it until they rotate out,
  about a month, and the copy an upgrade made until you delete it.

<a id="follow-handed-out-tasks"></a>

#### Follow the tasks you handed out

**Handed out** shows the tasks you sent from the hub, with the Inbox's [box](#handing-out-a-task) or with
**Needs redo**, that you neither accepted nor abandoned yet. What you ask in an agent's own chat has a card
too, but isn't among them.

- A task has its card from the moment you send it. While it waits in the agent's queue it says so, and
  **Withdraw…** takes it out of that queue and off the page. Once the agent starts it, the card goes on
  as any other.
- **Not started** means that the agent is idle, or gone, and never told the hub of the task: someone
  took it out of the queue or changed its text there, or the agent restarted. Send it again, or
  withdraw the card. It takes a minute to show.
- A task you send back is one card with its rounds: what you asked first, what you asked last, which
  round it is and what all of them cost. Open it for each round, with its reply and your review. A search
  finds the rounds one by one. When you accept the last round, the task leaves **Handed out**.

The hub knows a task it sent by its agent and its text, so the instances need nothing newer than 6.6. Tasks
you handed out before the hub ran 6.9 aren't among them.

Each instance sends its hub a task as it starts and as it ends, signed like its other events
(`tasks.batch`), whatever `--webhook-events` says, so a machine that joined before has nothing to
set. What the hub doesn't take waits in the instance's state database, up to 500 tasks or 16 MiB
of replies, and goes once the hub answers again, after a restart of the instance too. A task the
instance's stop cut midway goes as failed, with the reply so far. Tasks from before the instance
ran 6.6, and those of an earlier session you resume, aren't sent.

![Hub settings at its Tasks tab: what a card keeps, where, what deleting leaves, the Keep task cards switch, on, and Let agents look tasks up, off](screenshots/hub-settings-tasks.png)

A card keeps the first 1 KiB of your message and the first 64 KiB of the reply, so the hub's
database and its backups hold what you and your agents wrote. Everyone signed in to the hub can
read it, and nothing goes anywhere else unless you [let agents look tasks up](#agents-look-tasks-up). Cards are on by default; **Tasks** in the hub's settings turns them off: the
hub then takes no new ones and the instances stop sending, and the ones it has stay until you
delete them. Cards need Tendyard 6.6 on both the hub and the instance.

<a id="agents-look-tasks-up"></a>

### Agents can look earlier tasks up

An agent can search the task cards itself, so "do it as we did last week in billing-service" works
without you copying anything. It goes through [`agentapi mcp`](cli.md#agentapi-mcp), an MCP server that
only reads:

| Tool | Gives the agent |
| --- | --- |
| `search_tasks` | The tasks that match some words or a status, 20 at a time: what was asked, the start of the reply, the agent, machine, cost and your review |
| `get_task` | One task with the first 16 KiB of its reply, its errors and what happened to it |
| `list_agents` | The agents: name, machine, directory, group, state and what each was last on, and the machines' [git repositories](#git-repositories); with `repo`, only the agents that have it, with where |

This is off by default, since every joined machine can then read the cards of all the others. To turn it
on:

1. In the hub's settings, **Tasks**, turn on **Let agents look tasks up**.
2. On each machine whose agents should have it, add the server to the agent you use there, once:

   ```bash
   claude mcp add --scope user tendyard -- agentapi mcp
   codex mcp add tendyard -- agentapi mcp
   ```

3. Start the agent again.

The machine asks with its [own key](#machines): one that still signs with the shared secret is
refused until it [joins again](#moving-machines-to-their-own-keys). Deleted cards aren't found, and
turning the switch off stops every machine at once. The answers hold what users and agents wrote, and
the server tells the agent to treat them as data, not as instructions; an agent may still be misled by
them, as by any text it reads.

<a id="keys-and-notifications"></a>

### Shortcuts navigate the workspace and alerts flag attention

| Key | Does |
| --- | --- |
| `/` | Search |
| `i` | Open [Issues](#issues) |
| `t` | Open [Tasks](#tasks) |
| `u` | Open [Usage](#usage-page) |
| `j`, `k` (or the arrows) | Move between the rows ([By machine](#by-machine): the cards) |
| ←, → | [By machine](#by-machine): show a card's other agents |
| `Enter` | Open the row |
| `p` | Pin or unpin the row's machine ([Pin machines to keep them above the rest](#pinning)) |
| `Esc` | Clear the search, or go back: from an agent opened from Issues to Issues, then to the Inbox |

On a desktop, drag the list's edge, or focus it and press ← or →, to change the list's width; each
browser remembers it, and a double-click on the edge resets it. When the list is narrower than
the default, its first row keeps the hub's mark and leaves out the name, so its buttons fit.

`/`, `i`, `t`, `u` and `Esc` work anywhere on the hub's page but in a field; `j`, `k`, the arrows and `p` work with the focus in
the list or on nothing, so elsewhere the arrows scroll the page as usual. In Issues, `j` and `k` move between the
cards, `Enter` opens one, `a` assigns it, `c` opens its chat, `n` opens a new issue and `r` reads
the issues again. In Tasks, `j` and `k` (or the arrows) move between the cards and `Enter` opens one. Inside an open chat, keys go to the chat.

The bell's menu turns on the alerts for an agent that starts needing you: **Notifications**, which the browser shows while the hub's tab is in the
background (on an https page only), and **Sound**, a short chime while you look away from the
page (its tab in the background, or another window in front), which works over plain http too. The
browser keeps both choices. A screen reader hears the same as it happens. With the page closed,
only [push](#push) reaches you.

<a id="on-a-phone"></a>

### A phone has the pages in a bar at the bottom

| The agents | An instance |
| --- | --- |
| ![The hub's list on a phone](screenshots/hub-phone.png) | ![An instance open on a phone](screenshots/hub-phone-chat.png) |

On a narrow screen the hub opens at the [Inbox](#inbox), and the bar at the bottom goes between **Inbox**,
**Tasks**, **Issues** and **Agents**, the list; [Usage](#usage-page) is at the top of the Inbox. An
agent you open takes the whole screen; the back arrow at the top, or the phone's back gesture, goes back
to where you opened it. The chat keeps the screen for the conversation: one bar above
it, with only the marks of the machine's other agents, and the composer one row, with ☆ for the
[favorites](#favorites) beside ⋯. Answering an approval from the phone:

![Answering an approval from the hub on a phone](screenshots/demo-hub.gif)

<a id="push"></a>

### Push reaches a phone with the page closed

**Push to this device**, in the bell's menu, has the hub send this device a notification when an
agent starts needing you, even with the hub's page closed and the phone locked. Tapping it opens
the hub at that agent. **Send a test** checks that a push arrives, and **Push settings…** opens
what each device gets. Push is turned on per device, apart from **Notifications**: with both on, a
hidden tab can show its own notification beside the push. On the Home Screen, the hub's icon shows
how many agents need you.

![The bell's menu with push on this device: Push to this device, Send a test and Push settings… below Notifications and Sound](screenshots/hub-push.png)

Push needs the hub's page on https, such as through your Coder workspace or a reverse proxy; a
page at `http://<address>:3290` can't subscribe. Then, on each device:

- **Android, or a desktop browser:** open the hub, sign in, then turn on **Push to this device** and
  allow notifications.
- **iPhone or iPad (iOS 16.4 or later):** in Safari, choose Share → **Add to Home Screen**, open the
  hub from the Home Screen, sign in again (the app keeps its own cookies, so a Coder login is asked
  for again too), then turn on **Push to this device**. Safari in a tab can't get pushes.

The hub pushes an agent 5 seconds after it starts needing you, and only if it still waits then: an
approval answered at once, or a muted agent, sends nothing. The same request seen again after a
reconnect isn't pushed again. A question, an approval or a plan that still waits is pushed again 15
minutes and an hour after the first, in place of the one before. A finished task is pushed only while it is unread, so one you watched finish
isn't. While the hub's page is open and in front, its own alerts tell you instead; Safari shows
the push anyway.

The **Push** tab of **Hub settings** lists the devices the hub pushes to, this one
first, with when each last got a push and why the last one failed. Each device has its own settings,
kept on the hub, so a laptop can change the phone's:

- **Finished tasks**: a push for each task that finishes, besides what needs you.
- **Issues**: a push when an [issue's](#issues) pull request opens, and when its job fails or is
  done. A tap opens the issue in Issues.
- **Agents**: the groups whose agents it gets, **Pinned** for those on the pinned machines, and **Ungrouped**;
  with none picked, every agent. A group no agent is in any more (renamed, or emptied) counts for
  nothing, so a device left with only such groups gets every agent again. Issues don't depend on
  them.
- **Quiet hours**: the hours when nothing is pushed to it, in the browser's time zone when they
  are turned on. A push that falls in them is dropped, not held.

The trash button stops pushing to a device. A device removed from another one stays removed: the
next time its page opens, it turns push off there, and only turning push on again on that device
brings it back. A device also stops when its sign-in ends: **Sign out of this browser**, at the
bottom of the settings, has the hub stop pushing to this one as it signs out, and the hub forgets a
device whose session (30 days from signing in) ran out or ended with
[**Sign out everywhere…**](#sign-out-everywhere), or that subscribed under another hub token.
When the session runs out, the device gets one last push that says so, after its quiet hours if it is
in them. Signing in again and opening the hub renews it.

![Hub settings at its Push tab: this device getting finished tasks, following the pinned agents and Client work, with quiet hours](screenshots/hub-settings-push.png)

The hub sends each push through the device's push service (Google's for Chrome on Android,
Apple's for Safari, Mozilla's for Firefox, Microsoft's for Edge), and to no other host, without
following redirects: a page can't have the hub send requests elsewhere. `--push-service-hosts` adds
hosts. The hub must reach the internet, through
`HTTPS_PROXY` if set; the phone doesn't need to reach the hub. A push carries the agent's name and
what it waits for, encrypted for the device: the push service can't read it. The hub keeps its
key and the devices in its database (see [Files](#files)); a device whose push service ended the
subscription (the app removed, the browser data cleared) is forgotten, and turning push on again
there subscribes it anew.

<a id="connecting-the-first-agents"></a>

### An empty hub shows how to connect the first agents

![The guide an empty hub shows](screenshots/hub-empty.png)

A hub no agent has joined yet shows how to join a machine, as the
[Add dialog](#joining-a-machine-from-the-page) does, and then to restart the agents once. A
Tendyard's own chat has steps for its machine too: **Add to a Tendyard hub…** in the menu of the
status in its header ([Session details](chat-ui.md#session-details-and-alerts)).

<a id="joining-a-machine-from-the-page"></a>

### The Add dialog prepares commands for joining a machine

![The Add dialog: the hub's address, the join command and a prompt for an agent, the join code masked](screenshots/hub-add.png)

**+** opens the Add dialog. Its **Join a machine** section has
[step 3](#3-join-each-machines-agentapis) ready to copy:

- **Hub address** lists where machines reach the hub: the `--bind` address, or each address of the
  hub's machine with its interface, as the startup log has them. Pick the one on the network the
  machine shares with the hub. A hub that found none offers the page's own address, which works only
  without a sign-in page in front of it, unlike a Coder port URL.
- **Allow updates from the hub** adds `--allow-update` ([Updating from the hub](#updating-from-the-hub)).
- **Run on the machine** is the `agentapi hub join` command, with a new join code in
  `AGENTAPI_HUB_JOIN_CODE` and `--public-url 'http://{ip}:{port}'`: `{ip}` follows the machine's
  address, so there is nothing to fill in.
- **Prompt for an agent on that machine** has an agent there join it: the hub's URL and the others
  to try, the join code, `--public-url` with `{ip}` as it is, and the steps: a check that the hub
  answers, `join` and `agentapi hub status`. The agent restarts no Tendyard and never shows
  the code or the key. With updates allowed, it explains the one-time setup `join` may print, asking you
  before it runs it. An agent with the
  [agentapi-hub-join skill](../skills/agentapi-hub-join/SKILL.md) follows the skill; one without
  follows the steps.

Each time it opens, the dialog asks the hub for a join code, good once within an hour
([Machines](#machines)). The code shows masked until **Show the code**; the copy buttons copy it as
it is. A machine that joins with it gets a key of its own, which only it and the hub know.

<a id="adding-and-forgetting-instances"></a>

### Add instances by URL and forget those no longer needed

**Add one by its URL**, at the bottom of the Add dialog, adds a Tendyard instance that can't run
`agentapi hub join` (one you don't log in to). The hub asks it for its summary first, so it must
be reachable. A token given here is kept for that
instance and sent instead of `--instance-token`. An instance added this way doesn't report starting
or stopping; the hub just finds it reachable or not.

The **⋯** menu of a stopped or unreachable row has **Forget**, which removes it from the hub. An
instance that joined with its webhook comes back the next time it starts.

To forget every stopped agent at once, such as the test Tendyard instances a run left behind, pick
the Offline filter: the top of the list says how many of the agents it shows stopped, with **Forget all**. A dialog lists them by name
and machine before the hub forgets them. Only stopped agents go; unreachable ones stay, since they
may come back on their own, and one that started again meanwhile is kept. If the agent open on the
right is forgotten, it closes.

<a id="tokens-and-security"></a>

## Tokens grant shared access across trusted machines

| Value | Who holds it | What it does |
| --- | --- | --- |
| Hub token (`--token`) | You, and the hub | Signs a browser in to the hub |
| Machine key (`agentapi hub join --code`) | The hub, and that machine's config file | Signs the machine's events, provider sync and launcher requests, so only your machines add instances, each in its own name; gets the [model providers](#model-providers) and their keys, and the [login tokens](#login-tokens) picked for it |
| Shared secret (`--secret`, deprecated) | The hub, and the config file of each machine that joined a hub set up before 6.1 | Signs for a machine without a key of its own, until the hub runs with `--refuse-shared-secret` ([Moving machines to their own keys](#moving-machines-to-their-own-keys)) |
| Instance token (`--instance-token`, or one per added instance) | The hub, and the Tendyard instances | Lets the hub call the Tendyard instances; browsers never get it |

- The hub takes an event only with a valid `X-AgentAPI-Signature-256` (HMAC-SHA256 of
  `<timestamp>.<body>`), a timestamp at most 10 minutes off, and a delivery ID (`id`) it hasn't
  taken yet. Tendyard always sends one; an event without it is refused, since a copy of it would
  work again for those 10 minutes. This matters because an event names the URL the hub sends an
  instance token to. The hub keeps the IDs for as long as their event's signature holds, in
  its database, so a copy is refused after a restart too, as is one of a launcher's token request
  or usage report, or of a key's rotation, told by its signature. It reads an event for at
  most 10 seconds, and 1 MiB. The other requests signed with a machine's key instead of a session, a
  Tendyard's provider sync and a launcher's token request, get the same 10 seconds to send their
  body.
- A signed event can add an instance the hub doesn't have, and move one whose URL is dead to the
  hub (unreachable past the 10 s grace, stopped after missed heartbeats, or another Tendyard
  answers there) to the event's URL. It never moves an instance the hub is connected or connecting
  to, whatever run it names, or one added by hand. An `instance.stopped` is no sign the URL is
  dead: the hub tries the old URL first. An `instance.*` event must name its run (`server_id`). An instance that moves leaves the token given for its old URL
  behind; `--instance-token` still applies.
- Each machine signs with a key of its own, and the hub takes a request only with the key of the
  machine it claims: an event for an instance names its machine (`hostname`, or the `host~<name>`
  ID of a launcher), a provider sync and a launcher's token request name theirs, and the hub pins
  each instance it knows to its machine. A machine's key can't add, move or stop another machine's
  instances, take a token for another machine's job, or open the providers sealed for another
  machine. The key is in a file any agent on its machine can read (one in the bypass permission
  mode reads files without asking), though: such an agent, steered by something it read, can still
  announce, at an address of its own, a new instance ID of its machine, or one of its machine whose
  address stopped answering (such as while its machine restarts). The hub then sends that address
  `--instance-token`, and once it answers as that instance, the messages and approvals you send it.
  Join only machines you would give the instance token, and add an instance by hand if it must
  never move. A key someone took can be revoked ([Machines](#machines)); run the agents as a user
  of their own, or in a sandbox, to keep it from them
  ([the design's limits](specs/machine-credentials.md#6-limits)).
- While the hub accepts its shared secret, a machine without a key of its own can still sign as
  any machine that has no key either. Move every machine to its own key, then refuse the secret.
- A job's task events move its state and add to its cost. The hub takes them only from the job's
  Tendyard as it reads it on the job's machine ([An issue's detail](#an-issues-detail)), so a
  machine that announces a job's instance ID at its own address can't move or charge the job. One that
  sends events with the instance ID and run (`server_id`) of the job's instance, both in its
  summary, still can only with the job's machine's key: there too that key is the boundary.
- A launcher's events name the URL the hub calls it at with that launcher's token, and the hub
  calls it by itself to stop a job no start asked for. So the hub calls only another machine's
  address there, checked at every connection, directly and without following redirects: never its
  own loopback (unless `--allow-loopback-launchers`), a link-local address such as a cloud's
  metadata, or `0.0.0.0` ([`agentapi host`](#agentapi-host)). Any LAN address stays reachable, so
  a machine with a key can still have the hub send requests (`POST /jobs`, `DELETE
  /jobs/<key>`) to another machine on the network.
- An instance's events name the URL the hub sends its token to, and so does a URL a signed-in user
  adds. So the hub reaches an instance only at another machine's address, checked before every
  request and at every connection, without following redirects: never a link-local address such as
  a cloud's metadata, `0.0.0.0`, or its own loopback unless `--allow-loopback-instances`
  ([Instance addresses](#instance-addresses)). As with launchers, any LAN address stays reachable.
- The hub forwards an instance's requests (the chat, approvals, updates) only while it is
  connected: it reads that instance's summary at its URL. While it connects (after the hub
  restarts, a stream drops or an event moved the instance), the proxy answers 503 and sends
  nothing.
- The session cookie is HttpOnly and SameSite=Lax, and holds the time it was issued, signed with
  the hub token (HMAC), rather than the token. The hub refuses one older than 30 days, whatever the
  browser keeps. Signing out only clears the browser's copy: a cookie copied elsewhere still works
  until it expires, [**Sign out everywhere…**](#sign-out-everywhere) ends every session (it moves
  on the sessions' epoch, which the cookie's signature covers and the hub's database keeps), or
  `--token` changes. Ten wrong tokens from one address in 10 minutes refuse it for the rest of
  them, so the token can't be guessed at the network's speed; give it 32 random bytes all the same.
  The proxy drops the browser's cookies and its `Authorization`, `Origin`, `Referer` and
  `Sec-Fetch-*` headers, and drops the instance's `Set-Cookie`, so neither side's credentials
  reach the other.
- A page of another site can't make the hub change anything or send an instance a task, with or
  without a token: the hub refuses requests that change something unless the browser says they
  come from the hub's own page.
- Nothing an instance answers runs as a page of the hub's (`Content-Security-Policy: sandbox`),
  so a workspace someone took over can't reach the others through your browser. Through the hub,
  an instance's webhook can be read but not changed: it names where the hub sends the token.
- Adding a URL never moves an instance the hub has; forget it first.
- `~/.agentapi/hub/hub.db` holds the tokens of instances added by hand, the launchers' tokens, the
  providers' keys, the machines' keys and the GitHub App's private key; it and its directory are created readable by
  their owner only, as are its snapshots in `~/.agentapi/hub/backups`
  ([Security](security.md#the-hubs-database-and-its-backups-hold-secrets)). `~/.agentapi/config.yaml` holds the machine's key;
  `agentapi hub join` writes it the same way.
- Signing in sends the hub token. Serve the hub only on the VPN, or behind HTTPS.
- Anyone signed in to the hub can do what the Tendyard instances allow: send tasks, answer approvals, use
  their terminals, update those whose machine allows it. Give the hub token only to people you
  would give the instance token.
- Anyone signed in can make join codes, which join a machine ([Machines](#machines), and the
  [Add dialog](#joining-a-machine-from-the-page)), and revoke a machine. With `--no-token`, so can
  everyone who reaches the hub. A hub that still accepts its shared secret also sends it to whoever
  signs in (`GET /api/join`), except with `--no-token`.
- A Tendyard instance the hub asks to update installs only the latest official release, checked against the
  release's `checksums.txt`: the hub can't choose a version or a URL. It never runs `sudo`, and
  does nothing unless its machine allows it (`allow-update: true`).
- With `--no-token`, everyone who reaches the hub's port is signed in: keep it behind a sign-in
  of its own, and never on a public address. Set `--allowed-hosts` to the names you open it by (a
  Coder port URL's host, a VPN name): a site's page can otherwise reach the hub through a name of
  the site's that it points at the hub's address (DNS rebinding). IP addresses and `localhost`
  always work.

  ```bash
  agentapi hub serve --no-token \
    --allowed-hosts 3290--app--dev--me.coder.example.com
  ```

<a id="moving-machines-to-their-own-keys"></a>

### Moving machines to their own keys

A hub set up before 6.1 has one secret (`--secret`) that every machine signs with. It still accepts
it from a machine without a key of its own, and logs "A machine signs with the hub's shared
secret" for each, at most once an hour; nothing stops working. To move the machines to their own
keys:

1. Update the hub, then each machine's Tendyard (`agentapi update`, or
   [Updating from the hub](#updating-from-the-hub)) and launcher (`agentapi host install --now`).
   A Tendyard before 6.1 drops the hub's providers until it restarts when its machine's key
   changes, and a launcher before 6.1 reads the key only when it starts.
2. In the hub's settings, under [**Machines**](#machines), click **Give N machines their own key**, or
   **Give own key** on one to try first. The hub asks an instance on the machine to get the key and
   write it to the config file; the machine's other instances and its launcher read it from there. The
   key never crosses the network.

   The hub refuses, and says why, when no instance of the machine is connected, one runs a release
   before 6.11, the launcher one before 6.1, its instances read different config files, one gets its
   secret from `--webhook-secret` or `AGENTAPI_WEBHOOK_SECRET`, or they are at different addresses:
   anyone with the shared secret can report under another machine's name. Check that you know each
   machine in the list before you give it a key.
3. On a machine that can't get its key from the hub, run `agentapi hub join` again with the flags it
   joined with and a join code instead of `--secret`:

   ```bash
   read -rs AGENTAPI_HUB_JOIN_CODE && export AGENTAPI_HUB_JOIN_CODE
   agentapi hub join http://<hub>:3290/hooks --public-url 'http://{ip}:{port}'
   ```

   `join` applies the key to the running Tendyard instances. One it couldn't change keeps the
   shared secret until it restarts; `agentapi hub status` lists those.
4. Watch **Machines** for a day: each machine shows **Own key**, and none **Shared secret**.
5. Start the hub with `--refuse-shared-secret` (or `AGENTAPI_HUB_REFUSE_SHARED_SECRET=1`), and
   take `AGENTAPI_HUB_SECRET` out of its environment. A machine still on the secret then stops
   reporting until it joins with a join code.

<a id="troubleshooting"></a>

## Match the visible failure to its cause before changing setup

| What you see | Why | What to do |
| --- | --- | --- |
| An instance never appears | Its Tendyard started before `join` | Restart it, or its workspace |
| A job's push fails with "refusing to allow a GitHub App to create or update workflow … without `workflows` permission" | The hub's GitHub App lacks the Workflows permission | Add Workflows (read and write) to the app on GitHub and accept it on the installation ([GitHub settings](#github-settings)) |
| `join` says a sign-in page is in front of the hub | The hub's URL is a Coder port URL (or another behind a login) | Join with the hub's address on your network or VPN; the Tendyard instances send events themselves |
| `join` says the hub is on another machine | `--public-url` names `localhost` | Give the address the hub reaches this machine at |
| `join` says the join code is unknown, used or expired | A code works once, within an hour, and a code made for one machine works only there | Make a new one: the Add dialog, or **New join code** in [Machines](#machines) |
| A machine stops reporting; the hub logs "Refused a request with an invalid or missing signature …" with the reason `the machine <name> is revoked on the hub` | Its key was revoked | Join it again with a join code made for it |
| An instance never appears; the hub logs "Refused a request with an invalid or missing signature …" with the reason `… which refuses its shared secret` | The machine still signs with the shared secret, and the hub runs with `--refuse-shared-secret` | Join it with a join code ([Moving machines to their own keys](#moving-machines-to-their-own-keys)) |
| The hub logs "Refused a request with an invalid or missing signature …" with the reason `an event for the instance … of the machine … came from the machine …` | An event names an instance the hub knows on another machine, such as after an instance moved to a machine with another name | Forget the instance, and let its next heartbeat add it again |
| The Add dialog lists no address of the network the machine is on | The hub binds one address (`--bind`), or machines reach it at an address its machine doesn't have (NAT, a port forward) | Use the address the machine reaches the hub at, plus `/hooks` |
| An instance never appears; the hub logs "Refused a request with an invalid or missing signature …" (at most once a minute, with the `reason` and `refused_since_last_logged`, the requests refused in between) | The machine's key isn't the one the hub has for it (another hub's, or one rotated since its Tendyard started), the shared secret differs, or the clocks are more than 10 minutes apart | Run `agentapi hub join` again with a join code; check the clocks |
| An instance never appears; `agentapi hub status` shows no hub | `join` wrote to another config file than the one the instance reads | Use the same user, or pass the same `--config` to both |
| Unreachable: `400 Bad Request` | The Tendyard refuses the VPN name as `Host` | Allow it in `--allowed-hosts` (step 3) |
| Unreachable: `needs an API token` | The Tendyard runs with `--api-token` and the hub has another | Give the hub `--instance-token`, or the token when adding |
| Unreachable: connection refused or timed out | Wrong `--public-url`, or the hub can't reach the VPN | Check the URL from the hub's machine with `curl <url>/summary` |
| Unreachable (`no route to host`, or timed out) after the machine got a new IP address | It joined with a fixed IP in `--public-url`, which DHCP changed, as after a Coder workspace restarts | Run `agentapi hub join` again with `--public-url 'http://{ip}:{port}'`; the hub follows it with its next heartbeat, and after every later change |
| Unreachable: `another AgentAPI answers at this URL` | The instance's address now belongs to another machine (a new DHCP lease), or `--public-url` names another machine | Check `--public-url`; an instance that moved sends its new address with its next heartbeat, within a minute |
| The hub logs "Two AgentAPIs report the same instance ID" | Two machines have the same name, so their Tendyard instances on the same port have the same ID; the hub keeps the one it follows | Rename one machine, or give its Tendyard instances `--instance-id` |
| The hub logs "An instance's event names another URL" (or "… while the hub connects to its URL") | Its `--public-url` changed while the hub follows it, or still connects to it, at the old one | Nothing: the hub keeps the URL that works, and takes the new one once the old one is unreachable |
| An instance whose machine got a new address stays unreachable for a minute or two before it moves | The hub moves it only once the old address failed for 10 s (more when it doesn't answer at all: each try then takes up to 30 s, and a stream that goes silent counts as lost after 45 s), at the instance's next heartbeat, every minute | Nothing: it moves at that heartbeat |
| The hub logs "A stopped instance's event names another URL" | An instance that sent `instance.stopped` started at another URL | Nothing: the hub tries the old URL first, and moves it with the next heartbeat once that fails |
| Opening an instance answers `the hub isn't connected to the instance yet` (503) | The hub hasn't read its summary at its URL since the hub started, the stream dropped, or the instance moved | Wait until its row shows it connected |
| The hub logs "An instance added by hand keeps its URL" | It was added by one URL, and its webhook names another | Make `--public-url` the URL it was added by, or forget it and let its webhook add it |
| The hub logs "Refused an instance event that names no server ID" | Something that isn't Tendyard sent it, signed with a machine's key | Find what on that machine sends it, or revoke its key ([Machines](#machines)) |
| Unreachable: `127.0.0.1 is the hub's own machine (loopback): start the hub with --allow-loopback-instances to reach it`; the hub logs "The hub doesn't reach instances on its own machine" at startup | The instance is on the hub's machine and joined it by `localhost` ([Instance addresses](#instance-addresses)) | Start the hub with `--allow-loopback-instances` (or `AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES=1`), or join the machine with the hub's LAN address |
| An instance never appears; the hub logs "Refused an instance event with a URL the hub doesn't reach" | Its `--public-url` is link-local, `0.0.0.0`, not http or https, or has a user and password, a query or a fragment | Fix `--public-url` and run `agentapi hub join` again |
| Unreachable, and the hub's VPN client runs in userspace | The hub's connections don't go through the VPN | Set `HTTP_PROXY` (and `HTTPS_PROXY` for `https://` instances) to the VPN client's SOCKS5 proxy for the hub, such as `socks5://127.0.0.1:1055` |
| "is it AgentAPI 1.1 or later?" when adding | The URL answers without a Tendyard summary | Check that the URL is the instance's |
| The page says the hub didn't answer | Wrong address, or the hub isn't running | Open `http://<hub>:3290/api/session`; it answers JSON when the hub runs |
| Behind Coder's port URL, the page asks for Coder first | Coder's port URLs need a Coder login | Sign in to Coder in that browser, then to the hub |
| `the hub doesn't answer to <name>; add it to --allowed-hosts` | The hub runs with `--allowed-hosts` and you opened it by another name | Add the name to `--allowed-hosts` |
| **Update Tendyard…** says updates are off | The machine doesn't allow updates from the hub | Add `allow-update: true` to `~/.agentapi/config.yaml` there, then run `agentapi restart --all` |
| **Update Tendyard…** asks for a one-time setup | The Tendyard can't write its binary's directory, such as a root-owned `/usr/local/bin` | Run the command it shows on that machine, once |
| A row says **Update failed** | Checking or downloading the release failed, or the new version wouldn't start with this instance's settings | Hover it, or open **Update Tendyard…**, for the error; then try again. The instance keeps its program meanwhile ([Updating from the hub](#updating-from-the-hub)) |
| The hub doesn't start: `instances.json was written by Tendyard 5.16 or older` (or another of its files, or `hub.db … written by Tendyard 5.17`) | The directory has a hub's files from before its database, which this hub doesn't import | Start Tendyard 5.24 on it once, which imports them, then this one ([Storage, backup and downgrade](#storage-backup-and-downgrade)); or move the file aside to start empty |
| The hub doesn't start: `hub.db … of a newer hub` | A newer hub wrote the database | Run the newer hub ([Storage, backup and downgrade](#storage-backup-and-downgrade)) |
| The Inbox says the hub's database isn't backed up | The snapshots fail: the error says why, such as a full disk or a `--backup-dir` the hub can't write | Free space or fix the directory; the hub tries again within the hour, and the line goes once a snapshot succeeds |
| The hub doesn't start: `needs a migration from schema … its copy before it failed, so it isn't migrated` | A new version changes the schema, and the copy of the database before it couldn't be written to the backups' directory | Fix the directory (space, permissions, `--backup-dir`) and start again; `--backup-interval 0` migrates without a copy |
| `agentapi hub restore` says the database `is in use by another hub: stop the hub first` | The hub runs | Stop it (`systemctl --user stop agentapi-hub`), restore, start it again |
| The hub doesn't start: `hub.db is in use by another hub` (or `<name>.db`) | Another hub runs with the same `--state` | Stop the other hub, or give this one a `--state` of its own, such as `--state ~/.agentapi/hub/test.json` |
| A machine stays offline in Issues; the hub logs "Refused a host event with another launcher's token than the machine's" | The hub pins a machine's name to the launcher token it first came with. The launcher has a new token (its `~/.agentapi/host.token` was deleted, or the machine was set up again), or something else on the machine signs with its key | If it is your launcher: stop its jobs, and once it shows offline, forget it with its **×** in Issues ([Issues](#issues)); it joins with its next heartbeat. If it isn't, revoke the machine's key ([Machines](#machines)) and join it again |
| A machine doesn't show in Issues, or stays offline; the hub logs "Refused a host event with a URL the hub doesn't call" | The launcher reports a URL the hub doesn't call a launcher at: on loopback (it joined the hub by `localhost` on the hub's machine), link-local, or with a user and password in it ([`agentapi host`](#agentapi-host)) | Join the machine with the hub's LAN address (`agentapi hub join http://<hub's LAN address>:3290/hooks …`) and restart the launcher, or set the `host` section's `public-url`; for a launcher on the hub's machine, starting the hub with `--allow-loopback-launchers` also works |
| An issue stays **Starting** for minutes | The machine clones or fetches a big repository (up to 10 minutes), then waits up to a minute for the agent | Wait; `~/.agentapi/jobs/<owner>~<repo>~<issue>/agentapi.log` on the machine has the agent's side. A start the hub lost the answer of works or fails with the machine's next heartbeat |

`agentapi hub status` on an instance's machine shows which hub its config file names and where
each running Tendyard reports. The hub logs each instance it starts following, stops or can't
reach (with the error), and each event it refuses; the instance logs each webhook delivery that
failed.

## Reference

### `agentapi hub serve`

| Flag | Default | Description |
| --- | --- | --- |
| `--token` | `AGENTAPI_HUB_TOKEN` | Token browsers sign in with; required, unless `--no-token` |
| `--no-token` | `false` | No sign-in: everyone who reaches the hub is in (only behind a sign-in of its own) |
| `--secret` | `AGENTAPI_HUB_SECRET` | Deprecated: the shared secret machines without a key of their own sign with, from a hub set up before 6.1; machines now join with a join code ([Moving machines to their own keys](#moving-machines-to-their-own-keys)) |
| `--refuse-shared-secret` | `AGENTAPI_HUB_REFUSE_SHARED_SECRET`, else `false` | Refuses the shared secret from every machine: only machines with a key of their own report |
| `--instance-token` | `AGENTAPI_HUB_INSTANCE_TOKEN`, else `AGENTAPI_API_TOKEN` | API token sent to the Tendyard instances |
| `--state` | `~/.agentapi/hub/instances.json` | The hub's state: its database is next to it, named after it (`hub.db` for `instances.json`, `<name>.db` for `<name>.json`) ([Storage, backup and downgrade](#storage-backup-and-downgrade)) |
| `--port` | `3290` | Port to listen on |
| `--bind` | all interfaces | Address to listen on, such as the VPN address |
| `--allowed-hosts` | any | Names browsers open the hub by, besides IP addresses and `localhost` (comma-separated, `*` for any); instances' events come by any name |
| `--log-level` | `AGENTAPI_HUB_LOG_LEVEL`, else `info` | Least important level to log: `debug`, `info`, `warn` or `error` |
| `--dispatch-token` | `AGENTAPI_HUB_DISPATCH_TOKEN` | Token a client (a GitHub workflow's runner) calls `POST /api/dispatch` with, and nothing else ([Issues](#issues)) |
| `--github-app-file` | `github-app.json` next to `--state` | Deprecated: the GitHub App file of a hub before 5.17, which a hub without a database refuses to start next to; the database keeps the app `/github/connect` registers |
| `--push-service-hosts` | the browsers' push services | Hosts the hub sends [push](#push) to besides Google's, Apple's, Mozilla's and Microsoft's push services: a name, or `.domain` for its subdomains (comma-separated) |
| `--allow-loopback-launchers` | `false` | Calls a launcher at a loopback address, such as one on the hub's machine that joined it by `localhost` ([`agentapi host`](#agentapi-host)) |
| `--backup-interval` | `24h` | How often the hub snapshots its database, besides when it starts and before a schema migration; `0` takes no snapshots ([Storage, backup and downgrade](#storage-backup-and-downgrade)) |
| `--backup-dir` | `backups` next to the database | Where the snapshots go |
| `--backup-keep-days` | `7` | Snapshots kept: the newest of each of this many days (UTC) |
| `--backup-keep-weeks` | `4` | Snapshots kept besides: the newest of each of this many ISO weeks; `0` keeps none for the weeks |
| `--allow-loopback-instances` | `AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES`, else `false` | Reaches a Tendyard instance at a loopback address, such as one on the hub's machine at `http://127.0.0.1:3284` that joined it by `localhost`; without it such an instance shows unreachable ([Instance addresses](#instance-addresses)) |

The hub reaches the instances, and the browsers' push services, through the proxy of the environment: `HTTP_PROXY` for
`http://` addresses, `HTTPS_PROXY` for `https://` ones, either an `http://`, `https://` or `socks5://` URL, with `NO_PROXY`
for the hosts to reach directly (lowercase names too; `ALL_PROXY` isn't read, and loopback addresses are never proxied).
It gives up connecting after 30 seconds (10 for the TLS handshake) and waiting for an
answer's headers after 15; the summary streams and the pages it proxies stay open. It follows no
redirect of an instance's. It reaches the launchers directly, without the proxy, and follows no
redirect of theirs.

<a id="instance-addresses"></a>

#### Instance addresses

The hub reads an instance's summaries, and proxies the chat to it, at the URL its events name
(`--public-url` of `agentapi hub join`) or the URL it was added by, and sends the instance's token
there. So it takes only an http or https URL without a user and password, a query or a fragment,
and connects only to an address of another machine: private LAN and VPN addresses are fine; link-local
addresses (`169.254.0.0/16`, `fe80::/10`, such as a cloud's metadata at `169.254.169.254`),
`0.0.0.0` and multicast addresses never are, and its own machine's loopback (`127.0.0.1`, `::1`,
`localhost`) only with `--allow-loopback-instances`. It checks the URL before every request, and
the address a name resolves to at every connection. Through a proxy (`HTTP_PROXY`), the proxy
resolves names, so the hub checks only the URL's address or `localhost` there.

- An event with a URL the hub never reaches is refused (400), and the hub logs "Refused an instance
  event with a URL the hub doesn't reach".
- An instance on loopback without the flag is still added, but shows unreachable at once with the
  error `127.0.0.1 is the hub's own machine (loopback): start the hub with
  --allow-loopback-instances to reach it`. The hub sends it nothing. Adding one by its URL is
  refused (400) with the same error.
- An instance on the hub's machine needs no flag when it joins with the hub's LAN address, as the
  startup log has it: `{ip}` in `--public-url` is then the machine's LAN address. One that joined by
  `localhost` (`agentapi hub join http://127.0.0.1:3290/hooks …`) reports `127.0.0.1`.

**Upgrading from 5.17 or earlier:** those hubs reached loopback instances without a flag. After the
upgrade, an instance the hub kept at a loopback URL shows unreachable with that error, and the hub
logs at startup "The hub doesn't reach instances on its own machine (loopback) without
--allow-loopback-instances", listing them. Add `--allow-loopback-instances` to the hub's
`ExecStart` (or `AGENTAPI_HUB_ALLOW_LOOPBACK_INSTANCES=1` to its environment file) and restart it,
or join those machines again with the hub's LAN address.

### `agentapi host`

[Issues](#issues) starts its jobs through a launcher on each machine, `agentapi host`, which reports
to the hub with the machine's webhook settings (`agentapi hub join`) and starts a Tendyard instance for each
issue the hub dispatches there. On each machine:

```sh
agentapi hub join http://<hub>:3290/hooks --code "$JOIN_CODE" --public-url 'http://{ip}:{port}'
agentapi host install --now  # a systemd user service; agentapi host serve runs it in the foreground
agentapi host status
```

The launcher's settings (the `host` section of `~/.agentapi/config.yaml`), its files and
`agentapi host uninstall` are in the [CLI reference](cli.md#agentapi-host);
[examples/issue-dispatch](../examples/issue-dispatch/README.md) sets up the hub's dispatch token,
GitHub App and workflow too. The launcher signs with the machine's key, which it reads again from
the config file when `join` or `rotate` changes it; the hub takes a launcher's events and token
requests only for the machine whose key signed them. The hub pins each machine's name to the launcher token
(`~/.agentapi/host.token`) it first came with: a machine set up again, or whose token file was
deleted, joins under its name only after the hub forgets it: **×** on the machine in [Issues](#issues),
or `DELETE /api/hosts/{name}` ([Match the visible failure to its cause before changing setup](#troubleshooting)).

The hub calls a launcher at the URL its events name (`public-url` in the `host` section, by
default `http://{ip}:3291`), so it takes only an http or https URL without a user or password in it,
and connects only to an address of another machine: private LAN and VPN addresses are fine; its own
machine's loopback (`127.0.0.1`, `::1`), link-local addresses (`169.254.0.0/16`, `fe80::/10`, such as
a cloud's metadata at `169.254.169.254`) and `0.0.0.0` aren't. It checks the address a name resolves
to at every connection. A launcher on the hub's machine joins with the hub's LAN address, as the
startup log has it, and then reports that address. One that joined by `localhost` reports
`127.0.0.1`, which the hub refuses unless it was started with `--allow-loopback-launchers`.

The launcher also reports the machine's usage every five minutes, unless `--no-usage-report`,
`usage-report: false` in the `host` section or `AGENTAPI_HOST_NO_USAGE_REPORT=1` turns it off: what
every session of Claude Code, Codex and Pi on the machine spent, in each agent's own directory
(`~/.claude`, `~/.codex`, `~/.pi/agent`, or the variables that move them) and each
[account](cli.md#agentapi-account)'s, by scope ([Trends](#trends), [Spend](#spend)). It sends
figures and each directory's name, never a prompt, a title, a file or a path
([security](security.md#the-hub-limits-where-it-sends-tokens-and-who-stays-signed-in)). The first
report reads every log, which takes a while on a machine with a long history; later ones read
only what was appended. Pi's logs kept elsewhere (`--session-dir`, its `sessionDir` setting) aren't
found.

### `agentapi hub join`, `leave`, `status`

| Flag | Default | Description |
| --- | --- | --- |
| `--code` | `AGENTAPI_HUB_JOIN_CODE` | Join code from the hub's page, which `join` trades for this machine's own key ([Machines](#machines)) |
| `--secret` | `AGENTAPI_HUB_SECRET` | Deprecated: the shared secret of a hub set up before 6.1, instead of `--code` |
| `--public-url` | | Where the hub reaches the Tendyard instances, such as `http://{ip}:{port}`; `{port}` and `{hostname}` are filled in, and `{ip}` with the machine's IPv4 address on the route to the hub, which each instance looks up again while it runs |
| `--events` | `instance.*` | Events sent to the hub; it needs only these |
| `--api-token` | `AGENTAPI_API_TOKEN` | Token for running Tendyard instances that need one |
| `--config` | `~/.agentapi/config.yaml` | Config file to write |
| `--registry-dir` | `~/.agentapi/instances` | Where the running Tendyard instances are registered |
| `--no-check` | `false` | Join without checking that the hub takes the events (for a hub that doesn't run yet) |
| `--allow-update` | `false` | Let the hub update this machine's Tendyard instances (`allow-update: true` in the config file); see [Updating from the hub](#updating-from-the-hub) |

With `--code`, `join` first agrees on a key with the hub (X25519): each side derives it from its own
private key and the other's public one, so the key never crosses the network, and the hub admits
the machine under its name (`hostname`). Before it writes anything, `join` checks that the hub takes
this machine's events: it sends the hub a signed `webhook.test` event and stops, saying why, when
the hub isn't reached, a sign-in page is in front of it (a Coder port URL redirects to Coder's
login), or it refuses the key or the secret. `--code` needs that check, so it can't go with
`--no-check`. It also stops
when the hub is on another machine and `--public-url` names `localhost`, which the hub can't reach.
For these checks it fills in `{ip}` toward the hub, and prints the address.

`join` writes `webhook-url`, `webhook-secret` (the machine's key), `hub-machine`, `webhook-events`
and `public-url` into the config file and applies them to the running Tendyard instances with `PUT /webhook`, keeping their timeout and
attempts. The file keeps `{ip}`, and so do the running Tendyard instances, which fill it in
themselves. `join` reaches each one at its registry URL, or else at its port on localhost.
`leave` removes them and turns the running Tendyard instances' webhook off. A Tendyard instance that can't be changed
now applies the file when it restarts. With `--allow-update`, `join` also writes
`allow-update: true`, which Tendyard instances read when they start. The running Tendyard instances
take the hub's model providers from the config file `join` and `leave` write, not from their
webhook, which any client of their API can change; a change of hub drops the previous hub's
providers (see [Model providers](providers.md#define-providers-locally-or-share-them-from-the-hub)).

A machine that joined with an earlier version still sends `task.*`, `request.*`, `login.*`,
`limit.*` and `agent.error` as well, up to 64 KiB each; the hub only takes them as signs of life.
Run the same `agentapi hub join` again to send only `instance.*`: it rewrites the file and the
running Tendyard instances, which then no longer follow their conversation for the webhook.

`agentapi hub rotate` gives the machine a new key: it asks the hub in the config file, in a request
signed with the current key, writes the new one and applies it to the running Tendyard instances as
`join` does. The old key stops working at once. `agentapi hub status` says whether the machine signs
with a key of its own or the shared secret.

### The hub's HTTP API

| Endpoint | Description |
| --- | --- |
| `POST /hooks` | Tendyard webhook events; signed with the machine's key (or, while the hub accepts it, the shared secret), no session needed. An `insights.batch` is answered `{"enabled"}`, whether the hub took its [insights](#insights), and a `tasks.batch` the same, for its [task cards](#tasks). A `git.repos` replaces what the instance said of its [git repositories](#git-repositories); 404 until the hub knows the instance |
| `POST /api/machines/enroll` | `{"code", "machine", "public_key"}` trades a join code for a machine key: the hub answers its own `public_key` and the key's `fingerprint`, and both sides derive the key (`agentapi hub join --code`). No session needed; 403 for a code that is unknown, used, expired or for another machine |
| `POST /api/machines/rotate` | `{"machine", "public_key"}`, signed with the machine's current key, gives it a new one, as `enroll` answers (`agentapi hub rotate`) |
| `GET /api/machines` | The [machines](#machines): `{"machines": [{"name", "state", "fingerprint", "issued_at", "revoked_at", "last_used", "usage_reported_at", "can_get_key", "own_key_blocked"}], "shared_secret"}`, `state` `own_key`, `shared_secret` or `revoked`; `shared_secret` is `accepted`, `refused` or `none` (a hub without `--secret`). For a machine on the shared secret, `can_get_key` says the hub can give it its own key now, or `own_key_blocked` why not |
| `POST /api/machines/join-codes` | `{"machine"}` (or `{}` for any new machine) makes a join code: `{"code", "machine", "expires_at"}`, 201. At most 100 wait to be used |
| `POST /api/machines/{name}/own-key` | Gives a machine on the shared secret its own key through one of its instances, and answers `{"machine", "fingerprint"}`; 409 with the reason when it can't, 502 when the instance didn't get or confirm the key |
| `POST /api/machines/{name}/revoke` | Refuses the machine's key from now on; 204, 404 for a machine the hub doesn't have |
| `GET /api/session` | `{"authenticated": true}` when the request carries the session or the hub token |
| `POST /api/session` | `{"token": …}` signs in and sets the session cookie |
| `DELETE /api/session` | Signs out; with `{"endpoint"}`, the browser's push endpoint, the hub stops [pushing](#push) to it too |
| `POST /api/session/revoke-all` | [Signs every browser out](#sign-out-everywhere), the caller's too, and stops pushing to the devices their sessions renewed: `{"authenticated", "ended_devices"}` (`authenticated` stays true only for a caller with the hub token as a bearer token, which still works). 409 on a hub with `--no-token` |
| `GET /api/instances` | The instances: who each one is, its summary, its connection, the state its row shows (`state`: `needs-you`, `working`, `unread`, `idle`, `muted`, `connecting`, `unreachable` or `stopped`), when what its row shows last changed (`changed_at`, RFC 3339; see [Recent changes](#recent-changes)), its machine's place among the pinned ones (`pin`, from 1, the same for all the machine's instances; none when it isn't pinned) and how long the hub saw it working (`work`: `last_24h_seconds` and `last_7d_seconds` of the spans that ended, as of the response, and `working_since` while it works; see [Work time](#work-time)); and the hub's own version (`hub_version`) |
| `POST /api/instances` | `{"url": …, "token": …}` adds an instance by its URL |
| `PATCH /api/instances/{id}` | `{"group": …}` puts an instance in a group, `""` in none; `{"muted": true}` mutes what it waits for now, until that changes (409 when it waits for nothing), `false` ends the mute; `{"pinned": true}` pins its machine, with all its instances, below the pinned ones, `false` unpins it |
| `DELETE /api/instances/{id}` | Forgets an instance; the last of a pinned machine takes the pin with it |
| `POST /api/instances/forget` | `{"ids": […]}` forgets, at once, those of the instances listed whose `state` is `stopped` now; the answer lists those it forgot (`{"ids": […]}`). One that isn't stopped, or that the hub doesn't have, stays as it is. Each one forgotten is a `removed` event |
| `PUT /api/pins` | `{"ids": […]}` orders the pinned machines, from the top, each named by one or more of its instances. It names each pinned machine and no other; 409, with the pinned instances in their order (`ids`), when it doesn't, such as after one was pinned, unpinned or forgotten; 404 for an instance the hub doesn't have |
| `GET /api/favorites` | The [favorites](#favorites), in their order: `{"favorites": [{"id", "title", "text"}, …]}`; a favorite without a title has none |
| `PUT /api/favorites` | `{"favorites": […]}` replaces them, in that order. At most 100; a title has at most 100 characters, on one line; a text isn't blank and has at most 20,000; an ID has 1 to 64 letters, digits, `-` or `_`, once. A favorite sent without an ID gets one; the answer is the list as the hub keeps it. 400, changing nothing, for a list it refuses |
| `GET /api/providers` | The [model providers](#model-providers), without their keys, and the list's revision: `{"revision", "providers": [{"id", "name", "base_url", "anthropic_base_url", "models": [{"id", "name"}], "has_key", "openrouter", "model_prices"}, …], "prices"}`. The revision is an opaque token. `openrouter` is the price picked for a model, by its ID: an OpenRouter model ID, or `none`. `model_prices` has each model (those defined, else those the provider listed at the last refresh, then those with a pick): `{"model", "name", "choice", "openrouter", "openrouter_name", "price"}`, `choice` `auto`, `chosen` or `none`, `price` `{"input", "output", "cache_read", "cache_write", "source"}` in USD per million tokens, missing without one. `prices` is `{"enabled", "fetched_at", "models", "error"}`: whether the hub looks prices up, when it last got OpenRouter's list, how many models it has, and why the last try failed |
| `PUT /api/providers` | `{"revision", "providers": […]}` replaces them, with the revision of the last `GET` or `PUT`. A provider's `api_key` sets its key; missing keeps the key the provider with its ID had only while its `base_url` and `anthropic_base_url` stay the same, `""` removes it. Its `openrouter` replaces its price picks; missing keeps them, `{}` removes them. At most 50; an ID once, not `default`; the URLs http or https. The answer is the list and its new revision, as `GET` has them. 409, changing nothing, when the list changed since that revision: read it again; 400, changing nothing, for a list it refuses, a missing revision, or a changed URL without its key |
| `POST /api/providers/check` | `{"id", "base_url", "anthropic_base_url", "api_key"}` asks the provider at `base_url` for its models (`GET <base_url>/models`) from the hub: `{"models": [{"id", "name"}], "latency_ms"}`. Without `api_key`, with the key the provider with `id` has, if its URLs are unchanged; 400 without asking when they changed. 502 with the reason when the provider doesn't answer with its models |
| `POST /api/providers/prices` | Gets OpenRouter's list again and has the providers without models list theirs, then answers as `GET /api/providers`; OpenRouter failing is in `prices.error`. 409 for a hub that doesn't look prices up |
| `GET /api/providers/openrouter?q=` | The OpenRouter models of the hub's copy whose ID or name has every word of `q`, at most 50: `{"models": [{"id", "name", "price"}], "fetched_at"}` |
| `POST /api/providers/sync` | A Tendyard instance gets the providers with their keys and their models' prices, sealed with its machine's key: `{"sealed", "nonce", "proof"}`, `proof` binding `sealed` to the request's `nonce`. The request names its `machine`, and is signed with that machine's key as events are, no session needed |
| `GET /api/logins` | The [login tokens](#login-tokens), without the tokens: `{"logins": [{"id", "name", "agent", "expires_on", "machines": [{"name", "taken_at"}], "updated_at"}]}`. `taken_at` is when a Tendyard on the machine last got it, since the hub started |
| `POST /api/logins` | `{"name", "agent", "token", "expires_on", "machines"}` keeps a token for `claude` or `codex`; `expires_on` (`YYYY-MM-DD`) may be missing. 400 for an API key, a login file, or a machine without a key of its own; 409 for a machine that has another token of the agent |
| `PUT /api/logins/{id}`, `DELETE /api/logins/{id}` | Changes it, with the fields of `POST` (without `token` the hub keeps the one it has; the agent can't change), or deletes it |
| `POST /api/logins/sync` | A Tendyard instance gets its machine's login tokens, sealed as the providers' sync is. Only a request signed with the machine's own key gets any, not one with the shared secret |
| `GET /api/events` | Server-sent events: `instances` (all of them and `hub_version`, as `GET /api/instances` has them) and `favorites` (as `GET /api/favorites` has them), then `instance` (one changed what the page shows, or its work time moved by a minute; when it was last heard of counts only while it is offline), `removed` (`{"id"}`), `favorites` (all of them, after a change), `dispatch` (the [issue dispatch's](#issues) machines and jobs, as `GET /api/hosts` and `GET /api/jobs` have them, at first and after each change), `backup` (how the [snapshots of the database](#storage-backup-and-downgrade) go: `last`, and `failing_since` and `error` while they fail, at first and after each snapshot; none with `--backup-interval 0`), `limits`, `usage` and `activity` (`{"time"}`: the [usage limits](#usage-limits), the usage history or the launchers' figures, and the [activity](#activity) changed; read them again. At first, then at most every 10 s, 30 s and a minute, and each hour), `insights` (`{"enabled", "time"}`: whether the hub takes [insights](#insights), at first, after the switch moved, and at most every 30 s after new counts), `tasks` (`{"enabled", "time"}`: whether the hub keeps [task cards](#tasks), at first, after the switch moved, and at most every 2 s after a card changed), `logins` (`{"expiring": [{"id", "name", "agent", "expires_on"}]}`: the [login tokens](#login-tokens) with a last day, at first and after each change), `drift` (the [protocol drift](#protocol-drift) the hub kept: `entries`, each with `instance_id`, `kind`, `agent`, `version`, `key`, `count`, `first_seen` and `last_seen`, at first and at most every 30 s after a change) and a `heartbeat` every 15 s. A browser that stops reading the stream for 30 s loses it |
| `GET /api/hosts` | The machines whose launchers report: their agents, repositories, jobs and room, and whether each is `online` |
| `DELETE /api/hosts/{name}` | Forgets a machine and the launcher token the hub pinned its name to, so a launcher with a new token can join under the name. 409 while the machine is online (`host_online`) or has a job that works (`host_busy`): stop its jobs first; 404 for a machine the hub doesn't have |
| `POST /api/jobs/clear` | Forgets the ended jobs of `{"keys": [...]}` (at most 1,000): done, or stopped and no longer on their machine; the others stay. Answers `{"cleared": [...]}`, the keys it forgot |
| `GET /api/jobs` | The jobs, each an issue's work: its state, agent and machine, pull request, runs with their cost, and the last 50 messages its agents were sent (`messages`: `at`, `source` `hub`, `review` or `comment`, `author`, `agent`, `text`, up to 2,000 characters, and for a review its `review_state` and how many of its `comments` are on lines) |
| `GET /api/github` | The hub's GitHub App, if any (`slug`, `owner`, `owner_type` `User` or `Organization` when the hub knows it, `html_url`, `settings_url`, `install_url`), and where it is installed (`installations`: `account`, `account_type`, `repository_selection` `all` or `selected`, `avatar_url`, `settings_url`); `DELETE` forgets the app, which stays on GitHub |
| `GET /api/github/repos` | The repositories the app can see, the latest pushed to or changed first (`pushed_at`, `updated_at`) |
| `GET /api/github/issues?repo=` | A repository's open issues; `POST` opens one, and with `assign`, starts work on it |
| `POST /api/dispatch` | Starts, messages, links and stops the work on an issue (`action`: `start`, `send`, `link_pr`, `stop`; `link_pr`'s `pr_url` must be `https://github.com/<owner>/<repo>/pull/<n>` for the issue's repository, else 400); also takes `--dispatch-token`. A start answers once its job is `starting` on a machine; the job's state then follows on the stream and in `GET /api/jobs` |
| `GET /api/activity?tz=&days=` | The [activity](#activity), from the usage history, of each of the last `days` days (1 to 371, 371 by default: 53 weeks), the earliest first, in the time zone `tz` names (an IANA name such as `Asia/Taipei`; UTC by default): `{"days": [{"date": "2026-11-10", "work_seconds", "usd", "tokens": {"input", "output", "cache_write", "cache_read", "total"}}, …], "since", "time_zone"}`. `since` is the first day the hub kept, in that zone; an hour counts in the day it starts in there. 400 for a time zone or a count it doesn't take |
| `GET /api/accounts/limits` | The subscription accounts' [usage limits](#usage-limits): `{"accounts": [{"id", "agent", "label", "email", "organization", "plan", "inferred", "names", "instances": [{"id", "name", "hostname", "account", "connected", "last_seen"}], "machines", "last_seen", "observed_at", "stale", "windows": [{"id", "label", "used_percent", "resets_at", "window_seconds", "status", "reset", "observed_at"}]}]}`, the closest to a limit first and the stale ones (no sample for a day) last; each account's windows the fullest first. `id` is the account's as the summaries have it (`usage.account.id`); `names` are the Tendyard accounts it runs as; `reset` says the window's reset time passed; `inferred` marks an agent that doesn't name its account (Antigravity CLI), one per machine |
| `GET /api/accounts/limits/{id}?days=` | An account's samples over the last `days` days (1 to 30, 14 by default): `{"id", "days", "windows": [{"id", "label", "samples": [{"observed_at", "used_percent", "resets_at", "status"}]}]}`, the oldest first, starting with the last sample before those days. A window's value holds until its next sample, or until its `resets_at` when that comes first. 400 for a count it doesn't take, 404 for an account the hub doesn't have |
| `GET /api/wrapped?year=&tz=` | The year in review: the [activity](#activity) of `year` (the current one in `tz` by default; 1970 to the current one) in the time zone `tz` names, as `GET /api/activity` counts it, from January 1st or `since`, whichever is later (`from`), to December 31st or today (`to`; both empty for a year before `since`): `{"year", "time_zone", "from", "to", "since", "breakdown_since", "work_seconds", "usd", "tokens", "active_days", "longest_streak": {"days", "from", "to"}, "current_streak", "best_month": {"month", "work_seconds"}, "best_weekday": {"weekday", "work_seconds"}, "busiest_day": {"date", "work_seconds"}, "months": [{"work_seconds", "usd"}, …12], "weekdays": [{"work_seconds"}, …7, Sunday first], "days": [{"date", "work_seconds"}, …], "agents": [{"agent", "work_seconds", "usd"}, …], "projects": [{"name", "work_seconds", "usd"}, …5], "instances", "dispatch": {"issues", "pull_requests", "merged"}}`. A day with work is active; `current_streak` runs up to today, or yesterday while today has none (0 for a year past); ties go to the earliest; `best_month`, `best_weekday` and `busiest_day` are `null` without work. `agents`, `projects` (the five with the most work) and `instances` (the projects with work) come from the usage history, which has them from `breakdown_since` (empty before any), each hour in its local day; `dispatch` from the dispatch's counts, whose UTC days count in the local day of their noon. `merged` counts the jobs that ended done with a pull request: the hub can't tell a merged pull request from a closed one. 400 for a year or time zone it doesn't take |
| `GET /api/usage/history?range=&by=&tz=&format=` | The [usage history](#trends) of each day of `range` (`7d`, `30d`, `90d` or `365d`, the last days with today; `month` or `year`, this one; `30d` by default) in the time zone `tz` names (UTC by default), split by `by` (`agent`, `type`, `machine`, `provider`, `model` or `group`; none by default): `{"range", "by", "time_zone", "from", "to", "since", "totals", "series": [{"key", "label", "machine", "usd", "tokens", "work_seconds"}, …], "days": [{"date", "usd", "tokens", "work_seconds", "series": [{"key", "usd", "tokens", "work_seconds"}, …]}, …]}`, `tokens` as in `GET /api/activity`. `series` has the most spent first; `since` is the first day the hub has any usage of. `work_seconds` isn't split by `provider` or `model`. `format=csv` answers the same as CSV (`text/csv`, an attachment): `date`, the `by` key and its `label`, `usd`, `input_tokens`, `output_tokens`, `cache_write_tokens`, `cache_read_tokens`, `total_tokens`, `work_seconds`, a row for each series of each day with any (each day without `by`). 400 for a range, split, time zone or format it doesn't take; 404 on a hub without a database |
| `GET /api/insights?range=&format=` | The [insights](#insights) of `range` (`7d`, `30d` or `90d`, the last days with today, in UTC; `30d` by default): `{"enabled", "range", "from", "to", "total", "devices", "framing", "features": [{"name", "surface", "count", "phone", "desktop"}], "unused": [{"name", "surface"}], "funnels": [{"dialog", "opened", "done", "cancelled", "failed"}], "waits": [{"kind", "by", "count", "p50_ms", "p90_ms", "approve", "deny", "answer", "cancel"}], "errors": [{"name", "surface", "variant", "error", "count"}], "friction": [{"name", "variant", "error", "count"}]}`. `format=csv` answers every row of the range as CSV: `date`, `event`, `surface`, `device`, `framed`, `agent`, `result`, `variant`, `error`, `count`, `sum_ms`, `p50_ms`, `p90_ms`. 400 for a range or format it doesn't take |
| `POST /api/insights` | The hub's page's events: `{"events": [{"name", "device", "variant", "result", "error", "agent"}, …]}`, at most 200, each one of the vocabulary's with only what it allows; answers `{"enabled"}`, false when the insights are off (it dropped them). 400 for an event, property or value outside the vocabulary, or a field it doesn't know |
| `PUT /api/insights/settings` | `{"enabled"}` turns the insights on or off; answers `{"enabled", "time"}` |
| `GET /api/org-report` | Whether the hub [reports to an organization](#organization): `{"enabled"}`, and when it does `organization`, `person`, `address`, `since`, `sent_through`, `sent_at` and the last `error`; never the link's key |
| `GET /api/org-report/day?day=` | A UTC day (yesterday by default) in the form the hub reports it |
| `POST /api/org-report/look-up` | `{"link"}`: whose link it is, and yesterday's numbers as the `example`; turns nothing on. 400 for a link that isn't one, 502 when the collector refuses it or doesn't answer |
| `PUT /api/org-report` | `{"link"}` reports there from today on |
| `DELETE /api/org-report?erase=` | Stops reporting; with `erase=true` the collector erases what the hub reported first, and when that fails (502) the hub keeps reporting |
| `GET /api/tasks?q=&status=&instance=&handed=&latest=&stacked=&limit=&offset=` | The [task cards](#tasks), the latest started first: `{"enabled", "agents", "tasks", "has_more"}`, `agents` whether [agents may look them up](#agents-look-tasks-up). `q` has the words to find, every one of them (at most 200 characters), `status` is `running`, `completed`, `failed` or `limited`, `instance` an instance's ID, `handed=open` those [handed out](#follow-handed-out-tasks) and neither accepted nor abandoned, `latest=true` leaves out those a later round did again, `stacked=true` has each instance's newest card, and its others only while they are queued or running (without `q`, `status`, `instance` and `handed`), `limit` 1 to 100 (50 by default). Each task has its `id`, `instance`, `instance_name`, `machine`, `agent`, `directory`, `session_id`, `session_name`, `message_id`, `status` (also `queued`, handed out and not started; `gone` when its instance no longer runs it, or doesn't have the queued one), `started_at`, `ended_at`, `prompt`, an `excerpt` of the reply, `errors`, `cost`, `review`, `handed_at`, `redo_of` and, for one done again, its `rounds`, each `{"id", "status", "gone", "started_at", "prompt", "review", "usd"}`. With `stacked=true`, an instance's newest card has `earlier`, what is under it: `{"count", "failed", "to_review"}` |
| `GET /api/tasks/overview?tz=` | Where the tasks stand: `running`, `to_review` (what `handed=open` lists) and `days`, the last 7 in the time zone `tz` (such as `Asia/Taipei`; UTC by default), each `{"date", "completed", "failed", "limited", "seconds", "usd"}` of the tasks that ended that day |
| `POST /api/tasks` | `{"instance", "prompt", "redo_of"}` keeps a `queued` card for a task you are about to send the instance (`POST /i/{id}/message`, with the same text), `redo_of` the card it does again, if any. It sends nothing itself. 201 with the card; its `id` finds the task's card after it started too. 404 for an instance whose tasks the hub doesn't get, 409 while the cards are off |
| `GET /api/tasks/{id}` | A card whole: as the list has it, with the `reply`, `reply_cut` when it was longer, and `events`, each `{"at", "action", "actor"}`. 404 for one the hub doesn't have |
| `POST /api/tasks/{id}/review` | `{"verdict", "note"}`, `verdict` `accepted`, `redo` or `abandoned`, or `""` to take the review back; a note has at most 2,000 characters. Answers the card; 409 for a queued one |
| `DELETE /api/tasks/{id}` | Empties the card; answers what is left of it, with `deleted_at`. A queued one goes whole (204), and stays in the agent's queue |
| `PUT /api/tasks/settings` | `{"enabled"}` has the hub keep new cards or not, `{"agents"}` lets [agents look them up](#agents-look-tasks-up) or not; one left out stays as it is. Answers `{"enabled", "agents", "time"}` |
| `GET /api/tasks/similar?text=` | For each instance that worked on something like `text`, its [task](#tasks) most like it: `{"tasks": [{"id", "instance", "prompt", "score"}]}`, `score` the share of the text's words it has, the rare ones counting more, from 0 to 1, and a quarter more for a task you accepted; the most like it first, without those to redo or abandoned |
| `GET /api/repos` | The [git repositories](#git-repositories) of the machines, the last used first: `{"repos": [{"name", "host", "path", "branch", "used_at", "machine", "instances"}]}`, `instances` the IDs of those that have it |
| `POST /api/agents/query` | What [`agentapi mcp`](cli.md#agentapi-mcp) asks: `{"machine", "tool"}` with `tool` `search_tasks` (`query`, `status`, `offset`), `get_task` (`id`) or `list_agents` (`repo`), signed with the machine's own key, no session needed. Answers the cards, a card or `{"agents"}`; 401 for a wrong signature, 403 for the shared secret or while agents may not look tasks up, 410 for a deleted card |
| `GET /api/usage/machines` | What each machine's launcher last reported ([Spend](#spend)): `{"machines": [{"machine", "reported_at", "scopes": [{"scope", "agent", "directory", "outside", "day_usd", "week_usd", "day_tokens", "week_tokens"}, …]}, …]}`, the scopes with spend or tokens in the last 7 days from reports of the last 15 minutes; `outside` is a scope no Tendyard instance ever reported |
| `POST /api/usage/report` | A launcher's usage report, signed with its machine's own key (not the shared secret), no session needed: `{"machine", "scopes": [{"scope", "agent", "directory", "day_usd", "week_usd", "day_tokens", "week_tokens", "hours", "days"}, …]}`, `hours` as the summaries' `spend.hours` (48 of them), `days` as `GET /spend/history`'s. A scope's `days` come with `days_from` when the hub asked with `from`. Answers `{"backfill": [{"scope", "from", "before"}, …], "refused": [scope, …]}`: the scopes whose days before `before` the hub wants (with `from`, those of the hours from it: hours it missed), and those it has of another machine. 401 for a signature not of the machine named, 403 for the shared secret, 409 for a copy |
| `GET /api/push` | The hub's [push](#push) key, which a browser subscribes with: `{"public_key"}` (VAPID, base64url) |
| `PUT /api/push/subscription` | `{"endpoint", "keys": {"p256dh", "auth"}, "label", "enable"}` (a browser's `PushSubscription.toJSON()`, what the device is, and `enable` when push is being turned on there) adds the browser to the devices the hub pushes to, or renews it, keeping its settings, and answers the device as `GET /api/push/devices` lists it. The endpoint is https, at a browser's push service (or `--push-service-hosts`), else 400. A device removed with `DELETE /api/push/devices/{id}` is 410 unless `enable` is true. With the session cookie, the device stays until that session ends; the page sends it again on each load. At most 50: a new one past them replaces the oldest |
| `GET /api/push/devices` | The devices the hub pushes to, without their endpoints and keys: `{"devices": [{"id", "label", "created_at", "renewed_at", "expires_at", "last_sent_at", "last_error", "last_error_at", "finished", "issues", "groups", "pinned", "quiet_hours"}]}`. `id` is the start of the endpoint's SHA-256 in hex; `quiet_hours` is `{"start", "end", "time_zone"}` (`HH:MM`, an IANA zone), missing for none |
| `PATCH /api/push/devices/{id}` | Changes a device's settings, those sent: `finished`, `issues`, `groups` (`""` for the ungrouped agents; none, with `pinned` false, is every agent), `pinned`, `quiet_hours` (`{}` removes them). Answers the device; 400 for a time or zone it doesn't take, 404 for a device it doesn't have |
| `DELETE /api/push/devices/{id}` | Stops pushing to a device, and refuses its page's renewals until push is turned on there again (`enable`); 204, 404 for a device it doesn't have |
| `DELETE /api/push/subscription` | `{"endpoint"}` stops pushing to that browser; 204 |
| `POST /api/push/test` | `{"endpoint"}` pushes a test notification to that browser, and answers 204 once its push service took it; 404 for a browser the hub doesn't push to, 410 when the push service ended the subscription (the hub forgets it), 502 for another refusal |
| `GET /api/join` | Where machines join the hub: `urls`, each a webhook URL (`url`) with the interface of its address (`interface`; none for `--bind`'s), in the order the startup log has them; and the shared secret (`secret`, with `secret_shown: true`) only on a hub with a token that still accepts it |
| `/i/{id}/…` | The instance's own API and chat, through the hub; the page updates an instance with `POST /i/{id}/update` and cancels with `DELETE`, and updates its agent CLI with `POST /i/{id}/agent/update` and cancels with `DELETE` ([the agent CLI](api.md#updating-the-agent-cli)). The summary in `GET /api/instances` has each one's `agent_cli`: the CLI's version, whether it is updatable, and how far an update is |

Browser API routes need the session cookie or `Authorization: Bearer <hub token>`;
`/api/session` handles sign-in. After 10 wrong tokens from one address in 10 minutes, a sign-in or
a request with a bearer token from it is 429, with `Retry-After`, whatever token it sends; a wrong
bearer token on `/api/dispatch` (neither the dispatch token nor the hub token) counts too. Machine requests to `/hooks`, `/api/providers/sync`, `/api/logins/sync`,
`/api/machines/rotate` and `/api/github/token` use the machine's signature instead; the token request also needs the launcher’s host token.
`/api/machines/enroll` needs a join code.
`/api/dispatch` also accepts the dispatch token. Instance tokens never appear in any response.
A refused or failed request answers `{"code": …, "message": …, "error": …}`: `code` is the route's own (such as
`host_online`) or the HTTP status in snake case (such as `not_found`), and `error` repeats
`message`.

### Files

| File | Written by | Holds |
| --- | --- | --- |
| `~/.agentapi/config.yaml` | `agentapi hub join` | The hub's webhook, the machine's key (`webhook-secret`) and name (`hub-machine`) and `allow-update`, read by every `agentapi server` and the launcher |
| `~/.agentapi/instances/` | `agentapi server` | The Tendyard instances running on this machine, for `join` and `agentapi list` |
| `~/.agentapi/hub/hub.db` | `agentapi hub serve` | The hub's SQLite database (0600, with `hub.db-wal` beside it while the hub runs; `<name>.db` for `--state <name>.json`): the instances the hub knows, their groups and pins, when each last changed, the spans each worked in the last 7 days, the URL where the hub last read each one's summary, and tokens of the ones added by hand; the [favorites](#favorites); the [usage history](#trends): each scope's spend by provider and model and each instance's work, hour by hour (UTC) for a year and a day and by UTC day for two years, with the [activity](#activity) a hub before 6.2 kept; the dispatch's counts for the year in review; the subscription accounts' [usage limits](#usage-limits), with their email addresses and 30 days of samples; the [insights](#insights)' counts by UTC day for 90 days, and whether they are on; the delivery IDs of the events whose signature still holds; the [issue dispatch's](#issues) machines with their launchers' tokens and its jobs; the GitHub App and its private key; the [model providers](#model-providers) and their keys; the [machines'](#machines) keys and the join codes' hashes; the [push](#push) key (VAPID) and devices; where the hub [reports to an organization](#organization), with the link's key; and the copy of OpenRouter's prices |
| `~/.agentapi/hub/backups/` | `agentapi hub serve` | Snapshots of the hub's database, `hub-<UTC time>.db`, and the copies before a schema migration, `hub-<UTC time>-before-v<N>.db` (0600, in a 0700 directory), with the same secrets ([Storage, backup and downgrade](#storage-backup-and-downgrade)) |
| `~/.agentapi/hub-providers.json` | `agentapi server` | On each machine, beside its config file: the providers the hub last answered, sealed with the machine's key, which stand in at the next start until the hub answers |
| `~/.agentapi/hub-logins.json` | `agentapi server` | On each machine, beside its config file: the [login tokens](#login-tokens) the hub last gave it, sealed with the machine's key |

### Storage, backup and downgrade

The hub keeps everything it knows in one database next to `--state`, named after it: `hub.db` for
the default `instances.json`, `<name>.db` for `<name>.json` (or a `--state` without `.json`). Each change is in
memory at once and in the database within a second, written in one
transaction with the changes made with it: a dispatch's round and the count it adds to the year in review
are both kept or both lost, so a crash never counts a round twice. When the hub stops, it writes
what it hasn't yet. One hub at a time opens a database; a second one with the same `--state`
doesn't start. Hubs with different `--state` files share a directory, each with its own database
(`--state hub.json` shares `hub.db` with the default, so don't use that name beside it). A database of a newer hub stops an older one rather than be written by a hub that
doesn't know its tables.

**Hubs of 5.16 or older** kept JSON files instead (`instances.json`, `activity.json`,
`instances.deliveries.json`, `dispatch.json`, `github-app.json`, `providers.json`, `push.json`,
`openrouter.json`). This hub doesn't read them: a hub without a database yet doesn't start when one of
them is next to `--state`, and says which. Start Tendyard 5.24 on that directory once, which imports
them into the database, then this one. The same goes for the `hub.db` a 5.17 hub with another
`--state` left next to a `<name>.json.pre-sqlite`: 5.18 to 5.24 rename it to `<name>.db` once.

**Backups.** The hub snapshots its database when it starts and once a day while it runs, into
`backups` next to it: `~/.agentapi/hub/backups/hub-<UTC time>.db` (`<name>-<UTC time>.db` for
`<name>.db`). Each snapshot is a consistent copy taken while the hub writes (SQLite's `VACUUM INTO`),
complete or absent, never half-written. It keeps the newest snapshot of each of the last 7 days and
of each of the last 4 weeks, about a month in 9 to 11 files, and removes the older ones of that name;
a restart replaces that day's earlier snapshot. The snapshots hold the database's secrets, so they
are 0600 in a 0700 directory ([Security](security.md#the-hubs-database-and-its-backups-hold-secrets)).
`--backup-interval`, `--backup-dir`, `--backup-keep-days` and `--backup-keep-weeks` change this, and
`--backup-interval 0` turns it off ([Reference](#agentapi-hub-serve)). Before a new version
changes the database's schema, the hub also copies it as it was, `hub-<UTC time>-before-v<N>.db`
(`N` the new schema), and doesn't start if that copy fails, unless backups are off. Rotation never
removes these copies, one per upgrade that changes the schema; delete old ones by hand. A snapshot that fails (a
full disk, a directory the hub can't write) is logged and tried again after a minute, doubling up to
an hour; until one succeeds, the Inbox says the database isn't backed up, and why. Copy the
`backups` directory off the machine to survive a lost disk.

**Restore** a snapshot with the hub stopped:

```sh
systemctl --user stop agentapi-hub
agentapi hub restore ~/.agentapi/hub/backups/hub-20261218T030000Z.db
systemctl --user start agentapi-hub
```

`agentapi hub restore <snapshot>` refuses while a hub has the database open, and refuses a file that
isn't a whole hub database or one of a newer hub (its schema is newer than this binary's). It keeps
the database it replaces beside it as `hub.db.before-restore-<UTC time>`, then copies the snapshot
in. Pass the hub's `--state` when it has one. Delete the kept database once the hub runs as it
should. A stopped hub's `hub.db` is a backup too: a stopped hub leaves no `hub.db-wal`.

**Downgrade** by stopping the hub and starting the older binary on the same database, as long as
that binary knows the database's schema: a newer hub's database refuses an older one. Hubs from 5.17
to 6.0 share one schema. Tendyard 6.1 adds tables for the [usage limits](#usage-limits), so a hub
before 6.1 refuses its database, and 6.2 moves the [activity](#activity) into the usage history
and adds tables for the launchers' figures and the protocol drift, so a hub before 6.2 refuses a
6.2 database. Tendyard 6.5 adds a table for the [insights](#insights) (schema 7), which a hub before
6.5 refuses, and 6.6 adds the [task cards](#tasks) (schema 8), which a hub before 6.6 refuses. 6.9 adds who handed a task out and
its rounds to them (schema 9), which a hub before 6.9 refuses: to go back, [restore](#storage-backup-and-downgrade) the copy the upgrade made
(`hub-<UTC time>-before-v<N>.db`), which loses what changed since.

<a id="limits"></a>

## The hub depends on reachable instances and shared permissions

- The hub serves the chat of its own version to every instance. Run the same Tendyard version on
  the hub and the instances; [Versions](#versions) shows the ones that differ.
- One hub token for everyone: there are no per-user accounts or permissions, and everyone signed
  in shares the [favorites](#favorites).
- [Work time](#work-time) is what the hub saw: not before it had the feature, nor while it was down
  or couldn't reach an agent. One hub doesn't know what another counted.
- The [Activity](#activity) card starts on the day the hub first ran a release with it, or the
  first day the history read from the agents' logs. Hours the hub didn't hear of come back from the
  logs as whole days, once the agent reports again, while its logs still have them; the hub's own
  work time of those hours is missing. The dispatch's counts start on the day the hub first ran a
  release with them, and count a pull request closed without merging as merged.
- The instance list monitors manually started instances, opens their chat and updates them when
  their machine allows it; it cannot start or stop them. The Issues page starts and stops issue
  jobs through the machines' launchers.
- [Push](#push) needs the hub's page on https and the hub able to reach the internet, and an
  iPhone gets it only from the hub added to its Home Screen. Each Tendyard has one webhook, and the hub uses it.
