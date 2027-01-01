# Setting up Tendyard

English | [繁體中文](setup.zh-TW.md)

This guide takes you from empty machines to a hub that shows the agents of all of them. Do the
steps in order: each one needs the ones before it, and each ends with a check. The last two are
optional.

- **One machine, one agent:** you need only [Install the binary](#install-the-binary). Then
  `agentapi server -- claude` and open `http://localhost:3284/chat`, as in the
  [README](../README.md#quickstart).
- **Many machines on one page:** do the hub and worker steps, up to
  [Join each worker machine](#join-each-worker-machine).
- **Usage of sessions outside Tendyard:** add [the usage reporter](#usage-reporter) to the machines
  that have them.
- **GitHub issues in the hub:** add [the hub's GitHub App](#github-app).

## Contents

- [A hub and its workers share the work](#roles)
- [Check these before you start](#before-you-start)
- [Make the hub's token once](#credentials)
- [Install the binary where it can update itself](#install-the-binary)
- [Run the hub as a service](#run-the-hub)
- [Join each worker machine](#join-each-worker-machine)
- [Optional: report each machine's whole usage](#usage-reporter)
- [Optional: connect GitHub for the Issues page](#github-app)
- [Keep it up to date](#updates)
- [Symptoms seen during setup](#setup-problems)

<a id="roles"></a>

## A hub and its workers share the work

| Role | Runs | Needs |
| --- | --- | --- |
| Hub machine | `agentapi hub serve`, always on | Reachable from your browser and the workers; reaches `api.github.com` for the Issues page |
| Worker machines | The agents: `agentapi server` instances, and optionally the usage reporter `agentapi host serve` | The agent CLIs, logged in |

One machine can be both.

<a id="before-you-start"></a>

## Check these before you start

**Network.** Each arrow is a connection one side opens. Check it with `curl` from the machine on the
left:

| From | To | Port | For |
| --- | --- | --- | --- |
| Your browser or phone | Hub | 3290 | The hub's page |
| Workers | Hub | 3290 | Instances send their signed events to `/hooks`; the usage reporter sends its reports |
| Hub | Workers | Each instance's port (3284, …) | The hub reads summaries and proxies the chat |
| Hub | `api.github.com` | 443 | Only with the GitHub App: the hub reads issues and posts comments |

The hub needs no address on the internet: GitHub never calls it, and the GitHub App's setup goes
through your browser. Use addresses the machines reach each other at directly, such as a LAN or VPN
address. A URL behind a sign-in page, such as a Coder workspace's port URL, doesn't work for
`/hooks`: the events get a redirect to the sign-in page instead of the hub.

**On each worker,** as the user that runs the agents:

- The agent CLIs you want (`claude`, `codex`, `pi`, `agy`) are installed and logged in. Run each one once in
  a terminal to check. A missing login shows in the chat as a login card.
- If agents should push branches or open pull requests, `git` and `gh` work there with the machine's
  own credentials (`gh auth login`, an SSH key). The hub gives agents no GitHub access.
- Services keep running after you log out. `agentapi host install` and a user-level hub service
  need a systemd user instance that outlives your session: `sudo loginctl enable-linger <user>`.
  Containers without systemd, such as Coder workspaces, start the usage reporter another way
  ([`agentapi host`](cli.md#agentapi-host)).

<a id="credentials"></a>

## Make the hub's token once

Make the token you sign in to the hub with, and keep it in a password manager:

```bash
openssl rand -hex 32   # HUB_TOKEN: you sign in to the hub's page with it
```

| Value | Goes to | Can |
| --- | --- | --- |
| `HUB_TOKEN` | The hub (`AGENTAPI_HUB_TOKEN`), your browser | Everything the hub's page can do |
| Instance API token (optional) | The hub (`AGENTAPI_HUB_INSTANCE_TOKEN`), instances you start with `--api-token` | Use those instances' API |

Workers need no shared value: each gets a key of its own when it joins, with a join code from the
hub's page ([Join each worker machine](#join-each-worker-machine)). [Tokens grant shared access across
trusted machines](hub.md#tokens-and-security) says what each one exposes.

<a id="install-the-binary"></a>

## Install the binary where it can update itself

On every machine, install `agentapi` as the user that runs it, in `~/.local/bin`:

```bash
OS=$(uname -s | tr "[:upper:]" "[:lower:]")
ARCH=$(uname -m | sed "s/x86_64/amd64/;s/aarch64/arm64/")
mkdir -p "$HOME/.local/bin"
curl -fsSL "https://github.com/k1dav-c/agentapi/releases/latest/download/agentapi-${OS}-${ARCH}" \
  -o "$HOME/.local/bin/agentapi"
chmod +x "$HOME/.local/bin/agentapi"
agentapi --version
```

`agentapi update`, and updates from the hub, replace the binary where it is. A binary in a directory
the user can't write, such as a root-owned `/usr/local/bin`, can't update without `sudo`, and the hub
shows that machine as needing a one-time setup. If something must find it in `/usr/local/bin`, link
it there: `sudo ln -sf "$HOME/.local/bin/agentapi" /usr/local/bin/agentapi`.
[Updating from the hub](hub.md#updating-from-the-hub) has the fix for a machine already set up the other way.

**Check:** `agentapi --version` prints the release you downloaded.

<a id="run-the-hub"></a>

## Run the hub as a service

On the hub machine, put the token in a file only you can read:

```bash
mkdir -p ~/.config
cat > ~/.config/agentapi-hub.env <<'EOF'
AGENTAPI_HUB_TOKEN=<HUB_TOKEN>
EOF
chmod 600 ~/.config/agentapi-hub.env
```

Then run it as a systemd user service:

```ini
# ~/.config/systemd/user/agentapi-hub.service
[Unit]
Description=Tendyard hub

[Service]
EnvironmentFile=%h/.config/agentapi-hub.env
ExecStart=%h/.local/bin/agentapi hub serve --port 3290
Restart=on-failure

[Install]
WantedBy=default.target
```

```bash
systemctl --user daemon-reload
systemctl --user enable --now agentapi-hub
```

Without lingering (see [Check these before you start](#before-you-start)), use a system unit
instead: the same file in `/etc/systemd/system/` with `User=<you>`, the `EnvironmentFile` as an
absolute path, and `WantedBy=multi-user.target`, managed with `sudo systemctl`.

Add `--bind <address>` to listen on one interface only, such as the VPN's. The hub keeps the
instances, the tasks, the usage history, the GitHub App and the model providers in one database,
`~/.agentapi/hub/hub.db`.

**Check:**

```bash
systemctl --user status agentapi-hub
journalctl --user -u agentapi-hub | grep 'agentapi hub join'   # the join command for each address
```

Open `http://<hub>:3290/` and sign in with `HUB_TOKEN`. An empty hub shows how to connect the first
agents.

<a id="join-each-worker-machine"></a>

## Join each worker machine

On each worker, once, with a join code in the environment rather than in your shell history. **+**
on the hub's page makes one (its Add dialog), as does **New join code** in its settings' Machines
tab; a code works once, within an hour:

```bash
read -rs AGENTAPI_HUB_JOIN_CODE && export AGENTAPI_HUB_JOIN_CODE
agentapi hub join http://<hub>:3290/hooks --public-url 'http://{ip}:{port}' --allow-update
```

- `join` trades the code for this machine's own key, which its instances and usage
  reporter sign with, then sends a signed test event and stops if the hub doesn't take it.
- It writes the hub into `~/.agentapi/config.yaml`, which every `agentapi server` of this user reads
  at start. Instances that run now join at once.
- `{ip}` becomes the machine's address on the route to the hub and follows it when it changes.
- `--allow-update` lets the hub update this machine's instances. Leave it out to update by hand.

Each instance keeps its conversation across restarts and updates by default, in a
[state database](agents.md#persistent-sessions) under `~/.agentapi/state/`. A config file that
already has `state-db: ~/.agentapi/state/{port}.db` keeps using that file.

**Check:**

```bash
agentapi hub status   # the hub, and where each running instance reports
```

The hub's list shows the machine's instances. An instance on the hub's own machine, joined by
`127.0.0.1`, needs the hub started with `--allow-loopback-instances`.

<a id="usage-reporter"></a>

## Optional: report each machine's whole usage

The hub already counts what the instances it shows spend. The usage reporter (`agentapi host`) adds
the sessions of Claude Code, Codex and Pi that a machine runs outside Tendyard. Skip it on a machine
that has none. On a joined worker:

```bash
agentapi host install --now   # a systemd user service; see agentapi host for containers
```

It reports every five minutes, with the machine's own key, and sends figures and directory names
only ([`agentapi host`](cli.md#agentapi-host)). It listens on no port.

**Check:**

```bash
agentapi host status   # the hub, whether the report is on, and the service's state
```

In the hub's settings, the Machines tab shows **usage reported** on the machine after the first
report.

<a id="github-app"></a>

## Optional: connect GitHub for the Issues page

Signed in to the hub, open:

```text
http://<hub>:3290/github/connect?org=<organization>   # leave out ?org= for your own account
```

![Connecting the hub's GitHub App](screenshots/github-connect.png)

Confirm on GitHub, then pick the repositories to install the App on. Only your browser goes between
GitHub and the hub during the setup, so the hub can stay on a private network. The App asks for issues
(read and write) and metadata (read): the hub reads issues and posts the issues and comments you
write, as `<app>[bot]`.

An App connected before 7.0 has more permissions than the hub uses. It keeps working, and you can
lower them on GitHub: in the App's settings, **Permissions & events**, set Contents, Pull requests and
Workflows to **No access** and leave Issues at **Read and write**. Accept the change on the
installation if GitHub asks.

**Check:** the hub's settings, GitHub tab, shows the App and its installations
([GitHub settings](hub.md#github-settings)), and Issues lists the repositories' open issues. Press
**Hand out** on one: its title, link and text go into the Inbox's box, where you pick the agent
and send it ([Issues](hub.md#issues)).

<a id="updates"></a>

## Keep it up to date

- **Hub:** `agentapi update` on the hub machine, then restart its service
  (`systemctl --user restart agentapi-hub`). Update the hub before the workers: newer instances
  may need the newer hub, as for model providers.
- **Instances:** the Versions line on the Usage page updates the machines joined with `--allow-update`,
  each once its agent is idle ([Updating from the hub](hub.md#updating-from-the-hub)). Elsewhere, run
  `agentapi update --restart` on the machine.
- **Usage reporters:** after `agentapi update`, `systemctl --user restart agentapi-host`.
- **Coming from a release before 7.0:** the hub no longer starts agents for issues, and migrates its
  database when it starts, which an older hub then refuses. It copies the database first
  ([Storage, backup and downgrade](hub.md#storage-backup-and-downgrade)). Issue jobs still running
  keep running after `agentapi host` is updated, but nothing watches or stops them: finish them
  first, or stop them yourself. Remove the `AGENTAPI_HUB_DISPATCH_TOKEN` of the hub, and the workflow
  and runner that called it. Take `--dispatch-token`, `--allow-loopback-launchers` and
  `--github-app-file` out of the hub's service too: since 8.0 the hub doesn't start with them.

<a id="setup-problems"></a>

## Symptoms seen during setup

| Symptom | Cause | Fix |
| --- | --- | --- |
| `hub join` says the hub didn't take the test event | The join code was used or expired, the hub isn't reachable, or a sign-in page answers instead | Make a new join code; from the worker, `curl -s -o /dev/null -w '%{http_code}' http://<hub>:3290/` should print a status at once; use a direct address |
| Services stop when you log out | No lingering for the user | `sudo loginctl enable-linger <user>`, or a system unit |
| `agentapi host install` says `no systemd user instance` | A container without systemd | Start `agentapi host serve` from the workspace's start script ([`agentapi host`](cli.md#agentapi-host)) |
| The hub's Versions line asks for a one-time setup | The binary is in a directory the user can't write | Move it to `~/.local/bin` ([Updating from the hub](hub.md#updating-from-the-hub)) |
| `agentapi update` fails with GitHub's rate limit | Many machines behind one public address | Wait an hour, or download the release with `gh release download` and check it against `checksums.txt` |
| Issues lists no repository | The App isn't installed on any, or not on that one | Open the hub's settings, GitHub tab, and install the App on the repository |
| The machine shows no **usage reported** | The reporter isn't running, or the machine has no key on the hub | `agentapi host status` on the machine; [join it again](hub.md#moving-machines-to-their-own-keys) with a join code |

[Match the visible failure to its cause before changing setup](hub.md#troubleshooting) covers the
hub once it runs.
