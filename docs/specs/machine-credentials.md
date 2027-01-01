# Spec: a credential per machine instead of one shared hub secret

- Status: implemented (arch11), and the transition is over: 8.0 removed the shared secret, with
  `--secret`, `--refuse-shared-secret` and **Give own key**. What this spec says of them (§1, §2.2, §4,
  §5 and parts of §3) describes releases before 8.0; the hub now refuses every request of a machine
  without a key. 7.0 removed the GitHub issue
  dispatch and its launcher: what this spec says of `host.*` events, launcher tokens, jobs and
  `POST /api/github/token` describes releases before 7.0. `agentapi host` is now the usage reporter,
  which signs `POST /api/usage/report` with the machine's own key
- Scope: `agentapi hub serve`, `agentapi hub join`/`rotate`, the launcher, the instances' webhook and
  provider sync
- Date: 2026-12-18

## 1. Today: one secret does four jobs

`agentapi hub serve --secret` is a single HMAC key. `agentapi hub join` writes it into every joined
machine's `~/.agentapi/config.yaml` (`webhook-secret`), and it:

1. signs every instance's webhook events to `/hooks` (`instanceapi.SignRequestAt`, checked with
   `instanceapi.Verify`);
2. signs the launcher's `host.*` events and its requests for a job's GitHub token
   (`POST /api/github/token`);
3. signs the provider sync (`POST /api/providers/sync`), whose answer is sealed (AES-256-GCM) with a
   key derived from it;
4. is what `agentapi hub join` checks with a signed `webhook.test` event.

## 2. Threat model

### 2.1 The attacker

An agent on machine A, steered by text it read (a GitHub issue the dispatch fed it, a web page, a
file in a repository). Agents run in the bypass permission mode as the same Unix user as Tendyard,
so the attacker can read any file that user can: `~/.agentapi/config.yaml` included. It can reach
the hub over the network the machine shares with it. It can't read other machines' files, and it
doesn't have the hub token.

Out of scope: an attacker on the hub's machine, one who can change traffic on the VPN, and a hub
run with `--no-token` (everyone who reaches it is signed in, agents included, so it gives agents
everything anyway).

### 2.2 What the shared secret gives that attacker today

With the secret from A's config file, the agent can:

- **Impersonate any machine and instance.** Sign `instance.*` events for any instance ID, such as
  `dev-2:3285`. An event moves an instance whose URL went dead (a machine restarting) to the URL
  the event names, so the hub sends that instance's token, and then the user's messages and
  approvals, to an address the attacker picked. Sign `task.*` events in a job's name, and `host.*`
  events for a machine name not seen yet.
- **Fetch repository tokens.** The token request is signed with the secret. The launcher's own
  token (pinned per machine name) still stands between A and another machine's jobs, but it is the
  only thing that does.
- **Read every provider key.** Sign a sync request, open the answer with the same secret.
- **Join new machines** at will.

### 2.3 What it should be limited to afterwards

At most what machine A itself can do:

- sign events only for A's instances (IDs `A:<port>`) and A's launcher (`host~A`);
- fetch tokens only for jobs that run on A;
- get the provider list the hub gives A, sealed for A;
- nothing at all once A is revoked.

## 3. Design

### 3.1 The credential

Each machine gets its own key: 32 random bytes, written as `amk1_` and the bytes in unpadded
base64url (48 characters). It is a drop-in for the shared secret: it goes into the same
`webhook-secret` setting and signs with the same HMAC-SHA256 (`instanceapi.Sign`). So:

- instances on the machine get it from the config file, as today (`agentapi server` reads it at
  start; `join` and `rotate` hand it to the running ones with `PUT /webhook`, as `join` does today);
- the provider sync reads it from the config file whenever the file changes, as today;
- the launcher reads it again when the config file changes (new in this change: before, only at
  start);
- instances 5.22 and 5.24 sign with it without a code change, so re-running `join` on a machine
  moves its running instances too.

The machine's name is `os.Hostname()`, the name its instance IDs (`<hostname>:<port>`) and its
launcher (`host~<hostname>`) already carry. `join` writes it as `hub-machine` in the config file.

**Why the hub keeps the key, not a hash of it.** HMAC needs the same key on both sides: a hub that
kept only a hash couldn't check a signature, and whoever has the hash could sign. Keeping only a
verifier needs public-key signatures (Ed25519), which instances 5.22 and 5.24 can't make, so a
machine couldn't move to its own credential while its instances run, and the fleet would need
two signature schemes on every path. The hub keeps each key in `hub.db`, beside the provider keys,
the launchers' tokens and the GitHub App's private key, which a copy of that file already exposes;
the file stays 0600 in a 0700 directory. The hub shows a fingerprint (the first 8 bytes of the
key's SHA-256, hex) and never returns a key. Join codes (below) are kept hashed. A later version can
move signing to Ed25519 once no 5.2x instance is left; the claim and verification rules below stay
as they are.

### 3.2 Issuing: join codes

A signed-in user makes a **join code** on the hub's page (the Add dialog, or **New join code** in
the Machines tab) or with `POST /api/machines/join-codes`. A code is 128 random bits, single use,
valid for one hour, and the hub keeps only its SHA-256. It may name a machine.

`agentapi hub join <hub>/hooks --code <code>` (or `$AGENTAPI_HUB_JOIN_CODE`) on the machine:

1. makes an X25519 key pair for this exchange;
2. sends `POST /api/machines/enroll` `{code, machine, public_key}`;
3. the hub checks the code, makes its own X25519 pair, and both sides derive the key with
   HKDF-SHA256 over the shared secret, bound to the machine's name and both public keys. The hub
   answers its public key and the key's fingerprint; the key itself never crosses the network,
   which may be plain HTTP;
4. `join` checks the fingerprint, sends a test event signed with the new key, writes
   `webhook-secret` and `hub-machine`, and applies the key to the running instances.

A code that names no machine can only enroll a name the hub has no credential for (a new machine,
or one still on the shared secret). Replacing a machine's credential, or re-admitting a revoked
one, takes a code made for that name. So a code that leaks to an agent can add one machine, but not
take over a machine that already has its own credential.

From 6.11 the hub can start this itself for a machine on the shared secret (**Give own key**,
`POST /api/machines/{name}/own-key`): it asks an instance of the machine for a public key
(`POST /hub/key/offer`), makes a code that works for that key alone, for a minute and only while the
machine has none, and sends it (`POST /hub/key`). The instance does steps 2 and 3 at the hub its
config file names, and writes the key; the other instances look at the file every 5 seconds. Whoever
reads the code on the network can't use it. The hub knows the machine's instances only by events
signed with the shared secret, so it refuses while they are at more than one address.

### 3.3 Rotation

`agentapi hub rotate` sends `POST /api/machines/rotate` `{machine, public_key}`, signed with the
machine's current key, and derives the new one as `join` does. The hub replaces the key at once;
the old one stops working. A copy of the request is refused (the hub remembers its signature for as
long as it holds), so an observer can't replay it to lock the machine out. `rotate` then writes the
config file and applies the key to the running instances, as `join` does. `join --code` with a code
made for the machine does the same without the old key, for a machine whose config was lost.

### 3.4 Which machine a request claims, and how the hub checks it

Every signed request names a machine, from its body (which the signature covers):

| Request | The machine it claims |
| --- | --- |
| `/hooks`, instance or task event | the host of the instance ID `<host>:<port>`; else the instance's `hostname` |
| `/hooks`, launcher event (`host.*`; since 7.0 accepted and dropped) | `<name>` of the instance ID `host~<name>`; its data's `hostname` must be the same |
| `/api/github/token` (removed in 7.0) | the body's `hostname` |
| `/api/usage/report` | the body's `machine`; the shared secret never signs it |
| `/api/providers/sync` | the body's `machine` (5.24 and older sent none; since 8.3 such a request gets 400) |
| `join`'s test event | the instance's `hostname` |

An event whose instance names a `hostname` other than the machine its ID claims is refused.

The hub then checks the signature with that machine's key only:

- a machine with its own credential: its key, and nothing else (not the shared secret);
- a revoked machine: refused, whatever the signature;
- a machine without a credential: the shared secret, while the hub accepts it (§4), and the hub
  notes that the machine used it;
- a sync request that names no machine: each machine's key in turn, then the shared secret. The
  answer is sealed with the key that matched.

So A's key can't sign as B, the shared secret can't sign as a machine that has its own key, and
nothing signs as a revoked machine.

### 3.5 The provider sync, sealed per machine

The hub seals each sync answer, and its proof, with the key that signed the request: the
machine's own, or the shared secret. An answer sealed for A doesn't open with B's key. The list in
it is the same for every machine: every machine gets the hub's provider keys (§6).

The instance's sync no longer drops the hub's providers when only the key changes at the same hub
URL (before, a new secret counted as another hub, and a session on a hub provider left it). Its
cache, sealed with the old key, is dropped quietly and filled by the next sync.

### 3.6 Dispatch tokens, scoped to the machine's jobs

Removed in 7.0, with the dispatch: no machine gets a GitHub token from the hub any more.

A token request must be signed with the key of the machine its body names, come with that
machine's launcher token (as today), and ask for a job that works on that machine (as today). A
launcher's `host.*` event must be signed by the machine it describes. So A's key gets tokens only
for A's jobs, and can't register or re-point another machine's launcher.

### 3.7 Revocation

`POST /api/machines/{name}/revoke` (signed in), or **Revoke** in the Machines tab of the hub's
settings. The hub drops the key and keeps the name as revoked: every event, sync and token request
that claims it is refused, signed with the old key or the shared secret alike. The machine's
instances already in the list stay until forgotten (the hub reads them, they don't push to it); its
dispatch machine stays and can be forgotten as today (before 7.0). A code made for the name admits it again.

### 3.8 The Machines view

**Hub settings → Machines** (`GET /api/machines`) lists:

- the machines with their own credential: name, fingerprint, when it was issued and last used;
- the machines that signed with the shared secret in the last 24 hours (the hub remembers this in
  memory, so after a restart a machine shows again with its next heartbeat);
- the revoked machines;
- whether the hub accepts the shared secret.

Each machine with a credential has **Revoke**; each name has **New join code** for it.

## 4. Transition

- `--secret` becomes optional. While it is set, the hub accepts it from machines without their own
  credential, by default, and logs a warning at start and once an hour per machine that still uses
  it. The Machines tab lists those machines.
- `--refuse-shared-secret` (`AGENTAPI_HUB_REFUSE_SHARED_SECRET=1`) refuses the shared secret on
  every path, even when `--secret` is set. A hub without `--secret` refuses it too.
- `agentapi hub join --secret` still works and warns that it joins with the shared secret.
- `GET /api/join` keeps its fields; it returns the secret only while the hub accepts it.
- A later release turns the default around (the shared secret only with a flag), and one after that
  drops it. Until the flag is set, nothing changes for a machine that hasn't moved.

## 5. Migrating the fleet

One hub, about 18 machines, every running instance on 5.22 or later.

1. Update the hub, then the instances and launchers to this release (the hub's Versions card, or
   `agentapi update --restart` on each machine). An instance on 5.22 or 5.24 works with its own
   credential too, but drops a hub provider it ran on when its key changes (§3.5).
2. Click **Give N machines their own key** in the Machines tab (the instances need 6.11). For a
   machine it refuses: make a join code, run `agentapi hub join <hub>/hooks --code <code>
   --public-url '…'` with the flags it joined with, and restart the instances `join` couldn't
   reach. The usage reporter picks the key up from the config file by itself.
3. Watch the Machines tab until no machine uses the shared secret for a day.
4. Restart the hub with `--refuse-shared-secret`, then remove `AGENTAPI_HUB_SECRET` from its
   environment.

## 6. Limits

- **Same user, same machine.** An agent running as the user that runs Tendyard on A can still
  read A's key, and with it do what A can (§2.3). Unix permissions can't hide a file from its own
  user. Closing that needs the agent to run as another user than Tendyard (the key, the launcher's
  token and the instance token in files that user can't read, and `/proc/<pid>/environ` of
  Tendyard's processes out of reach), or in a sandbox that denies it `~/.agentapi` (Landlock,
  bubblewrap, a container). We recommend running agents as a separate user, started by the
  Coder template; this change doesn't do it.
- **Provider keys go to every machine.** Per-machine sealing keeps an answer for A from opening
  with B's key, but A gets the same keys as B. An agent on A can read them from A's sync. Giving a
  machine only some providers would need a per-machine provider list.
- **The instance token is shared.** `--instance-token` (or `AGENTAPI_API_TOKEN`) is the same on
  every instance, and an agent can read its own instance's. With it, an attacker who reaches
  another instance's port can use it directly, without the hub. A token per machine would
  close this.
- **Instances of the machine itself.** With A's key, an agent can announce an instance of A at any
  address the hub may reach, and the hub sends that instance the instance token.
- **The hub keeps the keys** (§3.1).
- **Revocation doesn't stop the hub from reading** a revoked machine's instances it already
  follows: forget them.
