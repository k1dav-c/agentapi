# Spec: the native agent's lifecycle as a state machine

This spec makes the lifecycle of the native agent (`lib/native`) an explicit state machine with one
owner. Today eleven code paths start or replace the agent, and each one checks a generation,
unlocks, launches and checks the generation again.

- **Problem:** a stale login-retry timer can pass its generation check, unlock, and still create an
  adapter after an account switch moved on (`TestAccountSwitchRacesTheLoginWhileWaiting`). The race
  is in the design, not in one path.
- **Change:** one locked transition function handles every lifecycle event. Timers, launches and
  account lookups are effects that post their result back as events with the attempt ID they
  belong to. The adapter is created inside a transition, so a stale attempt never creates one.
- **Kept:** the public API that `lib/httpapi` uses (`Supervisor`, `Replacement`, the `Begin*`
  methods, `Gate`, `Observer.Replacement`), the adapters and the sink.

Status: implemented on `arch10/lifecycle`, based on v5.24.0 (`b1e8c9d6`). The file:line references
in "Today" are to that commit.

## 1. Today: states are implied by fields

The lifecycle has no state variable. It is implied by these fields of `Conversation`
(`lib/native/conversation.go:139-230`) and `Supervisor` (`lib/native/supervisor.go:163-177`):

| Field | Meaning |
|---|---|
| `generation` | The adapter epoch. A sink, a turn or a timer of an older generation is ignored. |
| `adapter`, `started` | The current adapter, and whether it accepts turns. |
| `login`, `loginWaiting` | The agent waits for a login; a start is a login check. |
| `relaunchWake` | A timer waits before a start; closing it fires the start now or cancels it. |
| `restarts` | Starts after exits since an agent last ran for 5 minutes. |
| `sup.active`, `sup.gen`, `sup.stopping` | The replacement under way, the replacement counter, AgentAPI stops. |

Read together, they give these implied states:

| Implied state | Fields |
|---|---|
| not started | `generation == 0`, no adapter, `started == false` |
| starting | a `launchAsync` or `relaunchAfter` goroutine is between `Factory` and `markStartedLocked` |
| running | `started && adapter != nil` |
| waiting for login | `!started && login != nil && loginWaiting && relaunchWake != nil` |
| restart delay | `!started && relaunchWake != nil && sup.active.reason == exit` |
| replacing (server) | `sup.active != nil && !sup.active.launched`, the adapter retired |
| failed | `!started`, no timer, no replacement |
| closed | `sup.stopping` |

### 1.1 Paths that start or replace the agent

| Path | Where | How it launches |
|---|---|---|
| First start | `Start`, `lifecycle.go:18` | `launchAsync` goroutine, `retry = true` |
| Server restart, switch, relaunch | `BeginRestart` `lifecycle.go:506`, `BeginSwitch` `:553`, `BeginRelaunch` `:533`, then `Replacement.Start` `:457` | `replaceLocked` retires; `Start` closes the old adapter and runs `launchAsync`, `retry = false` |
| Provider switch | `beginProviderSwitch`, `provider.go:388` | `replaceLocked(ReasonProvider)`, then `Replacement.Start` |
| Account switch | `beginAccountSwitch`, `account.go:185` | `replaceLocked(ReasonAccount)`, then `Replacement.Start` |
| Account auto-switch | `accountLimitedLocked` `account.go:244` starts `autoSwitchAccount` `:276` | lists the accounts unlocked, locks, checks the generation, `replaceLocked(ReasonAccountLimit)`, then its own goroutine closes the old adapter, checks `current(gen)` and calls `launch` |
| Provider recovery | `recoverProviderLocked`, `provider.go:158` | `replaceLocked(ReasonRecovery)`, then its own goroutine, as auto-switch |
| Login retry timer | `awaitLogin` `login.go:16`, `awaitLoginLocked` `:40`, `relaunchLocked` `lifecycle.go:376`, `relaunchAfter` `:382` | the timer goroutine checks the generation, unlocks, calls `launch` |
| Login retry now | `RetryLogin`, `login.go:110` | waiting: closes `relaunchWake`; running: begins `ReasonLogin`, retires, `launchAsync` |
| Crash restart | `signalExit` `lifecycle.go:267`, `failStart` `:244`, `startAgainLocked` `:320` | `relaunchLocked` with the next restart delay |
| Lost login, then exit | `signalExit` `lifecycle.go:277` | `awaitLoginLocked` |
| Usage-limit hold, auto-continue | `limitStoppedLocked` `hold.go:218`, `ContinueIfDue` `:198` | no launch; the queue's dispatcher sends the continuation |

`launch` (`lifecycle.go:45`) is shared. It reads the provider and account under the lock, unlocks,
links the account's directory, calls `Factory`, locks and checks the generation (closing the new
adapter if it moved on), unlocks, calls `Start`, applies the chosen settings, and locks again for
`markStartedLocked`.

### 1.2 Events and transitions today

| Event | Handled in | Transition |
|---|---|---|
| `Start` | `lifecycle.go:18` | not started → starting |
| Server `Begin*` | `replaceLocked` `lifecycle.go:428` | any → replacing (supersedes an automatic replacement; refused while a server replacement runs) |
| `Replacement.Start` | `lifecycle.go:457` | replacing → starting |
| Adapter started | `launch` `lifecycle.go:101-112`, `markStartedLocked` `:122` | starting → running; replacement done |
| Start found no login | `launch` `:83`, `awaitLogin` `login.go:16` | starting → waiting for login; replacement done |
| Start failed | `failStart` `lifecycle.go:244` | starting → restart delay (automatic start) or failed (server start) |
| Agent exited | `signalExit` `lifecycle.go:267` | running → restart delay, or waiting for login after a lost login |
| Restart delays used up | `startAgainLocked` `lifecycle.go:330` | → failed |
| Timer fired | `relaunchAfter` `lifecycle.go:382` | restart delay / waiting for login → starting |
| `RetryLogin` | `login.go:110` | waiting → starting now; running with a lost login → starting (`ReasonLogin`) |
| Limit stop with auto-switch | `autoSwitchAccount` `account.go:276` | running → starting (`ReasonAccountLimit`) |
| Turn or compaction ended after an uncertain provider switch | `recoverProviderLocked` `provider.go:158` (called from `sink.go:68`, `conversation.go:318`, `conversation.go:701`, `provider.go:118`) | running → starting (`ReasonRecovery`) |
| `Close` | `lifecycle.go:593` | any → closed |

### 1.3 Why it races

Every timer or goroutine that launches does "check generation, unlock, launch". `launch` checks
again only after `Factory` returned. Between the two checks another path can retire the agent and
start its own launch, so two adapters exist for a moment and the stale one is closed unused. With
`Factory` cheap this is harmless, but it means "at most one adapter is created per attempt" is not
an invariant, and each new path has to get the dance right again. The checks are spread over
`lifecycle.go`, `login.go`, `account.go`, `provider.go` and `supervisor.go`.

## 2. The model

### 2.1 States

`lifecycle.phase` (`lib/native/machine.go`) is one of:

| Phase | Adapter | Meaning |
|---|---|---|
| `new` | none | Before `Start`. |
| `starting` | none, then the attempt's | A launch of the current attempt is under way. `retry` says whether a failed start is made again (automatic) or fails the replacement (a start a caller waits for). |
| `running` | the attempt's | The agent accepts turns. A lost login is a flag on `running`, not a phase. |
| `waitingLogin` | none | A start found no login; a timer starts the next attempt after `LoginRetryInterval`. |
| `restartDelay` | none | The agent exited or failed to start; a timer starts the next attempt after the next restart delay. |
| `replacing` | none | The server began a replacement (`Begin*`) and retired the agent; `Replacement.Start` launches. |
| `failed` | none | No agent runs until a replacement: the restart delays ran out, or a start a caller waited for failed. |
| `closed` | none | `Close` ran. Every event is dropped. |

The queue hold (a limit stop or a retry wait, `hold.go`) is a separate region, not a phase: it
lives through replacements and restarts, and is restored after AgentAPI restarts. Its only effect
on the lifecycle is the account auto-switch below. `holdingLimit` is therefore `running` with
`hold.kind() == HoldLimit`.

### 2.2 Attempts

`lifecycle.attempt` replaces `generation`. It names the agent the conversation is on now: the
adapter that runs, or the start that is under way or scheduled. It increases each time an agent is
gone or retired (exit, failed start, missing login, replacement, close). A sink, a turn, a timer
and every launch step carry the attempt they belong to; the transition drops any event whose
attempt is not the current one.

A wait and the start it schedules share an attempt: `waitingLogin(n)` → `starting(n)`. A timer
event is valid only in a waiting phase, so a timer that fires late finds `starting` or a newer
attempt and is dropped.

### 2.3 Events

Every event goes through `Conversation.stepLocked`, under `Conversation.mu`:

| Event | Posted by | Valid in | Goes to |
|---|---|---|---|
| `evStart` | `Start` | `new` | `starting` |
| `evReplace{reason}` (server) | `BeginRestart`, `BeginSwitch`, `BeginRelaunch`, `beginProviderSwitch`, `beginAccountSwitch` | not `closed`; `Supervisor` may refuse | `replacing`, attempt + 1 |
| `evLaunch{replacement}` | `Replacement.Start` | `replacing` with the replacement's attempt | `starting`, `retry = false` |
| `evAbandon{replacement}` | `Replacement.Run` when its run failed before the launch | `replacing` with that replacement | `failed`; `Run` then closes the retired agent |
| `evCreate{attempt, account}` | the launch effect, once the account's directory is linked | `starting` with that attempt | same; creates and installs the adapter |
| `evStartFailed{attempt, err}` | the launch effect: `Factory` or `Start` failed | `starting` with that attempt | `waitingLogin` (`LoginRequiredError`), `restartDelay` or `failed` (by `retry` and the delays left), attempt + 1 |
| `evStarted{attempt, caps, settings}` | the launch effect, once the chosen settings were applied | `starting` with that attempt | `running`; the replacement is done; the initial prompt's turn begins |
| `evExited{attempt, err}` | the exit watcher (`Adapter.Wait`) | `starting` (after `Start`) or `running` with that attempt | `waitingLogin` after a lost login, else `restartDelay` or `failed`, attempt + 1 |
| `evTimer{attempt}` | the timer effect | `waitingLogin` or `restartDelay` with that attempt | `starting`, `retry = true` |
| `evRetryLogin` | `RetryLogin` | waiting: as `evTimer` now; `running` with a lost login: an automatic replacement (`ReasonLogin`); else nothing | `starting` |
| `evRecover` | the end of a turn, a compaction, an undelivered turn, a refused relaunch | `running`, provider unsafe, no turn, not compacting | `starting` (`ReasonRecovery`), attempt + 1 |
| `evAccounts{attempt, stop, list}` | the account-list effect after a limit stop, unless `--account-auto-switch=false` | `running` with that attempt, the same limit stop, no turn | `starting` (`ReasonAccountLimit`), attempt + 1 |
| `evClose` | `Close` | any | `closed`, attempt + 1 |

### 2.4 Effects

A transition returns effects. `stepLocked` starts each one in its own goroutine before it returns;
an effect never holds `Conversation.mu` while it waits, and posts its result as an event.

| Effect | Does | Posts |
|---|---|---|
| `fxLaunch{attempt, resume, account, old}` | closes the retired adapter `old` first (an automatic replacement), links the account's directory, then posts `evCreate`; calls `Adapter.Start` unlocked; watches the exit; applies the chosen settings unlocked; sends the initial prompt | `evCreate`, `evStartFailed`, `evStarted`, later `evExited` |
| `fxTimer{attempt, delay, wake}` | waits for the clock (`"Conversation"`, `"restart"` or `"loginRetry"`) or `wake` | `evTimer` |
| `fxAccounts{attempt, stop, from}` | lists the accounts (reads files) | `evAccounts` |

`evCreate` calls `Config.Factory` under the lock. A factory only builds the adapter: it starts no
process, opens no listener, reads no file, takes no other lock and never calls back into the
conversation (see `native.Factory`). The process, the provider proxy's endpoint and the login check
come in `Adapter.Start`, which runs unlocked, so this holds the lock only briefly;
`factories_test.go` checks the real factories. In return, an adapter is created only for the
current attempt in `starting`: a stale launch is dropped before `Factory`.

A server replacement does not use `fxLaunch` for its old adapter: `Begin*` returns it inside the
`Replacement`, the caller may close it early (`CloseOld`, before a CLI update), and
`Replacement.Start` closes it before it posts `evLaunch`. `Replacement.Start` waits for the
launch's result on a channel; once its context ends it returns and the launch goes on.

### 2.5 One owner

The owner is one locked transition function, not an actor goroutine. `Begin*` must retire the agent
and run the server's `reset` in the same step under `httpapi.Server.mu`, and `Gate` must answer
synchronously under that lock. An actor would need a round trip for each and would still need the
lock for the conversation's other state. The transition function gives the same guarantee: every
lifecycle change happens in `stepLocked` under `Conversation.mu`, in one order, and the only code
that writes `phase`, `attempt` or `adapter` is in `machine.go`.

### 2.6 How the existing API maps onto it

- `Supervisor` keeps the replacement records: `beginLocked`, `endLocked`, `stopLocked`, the
  counters (`Generation`, `Launches`), `Changes`, the holds and `Gate`. Only transitions call its
  mutating methods. A replacement spans phases: it begins with `evReplace` (or with the first exit,
  `ReasonExit`), goes through `replacing`, `starting` and `restartDelay`, and ends done (`running`
  or `waitingLogin`), failed (`failed`), superseded (another `evReplace`) or stopped (`evClose`).
- `Observer.Replacement` reports the same three phases as before, from the same transitions.
- `Gate` is unchanged. It reads the replacement record, the server's holds and, for queued turns,
  `phase == running` with no turn, no compaction and no queue hold.
- `Replacement.Run`, `Start`, `CloseOld`, `Restart`, `Switch`, `ApplySettingsAndRelaunch`,
  `RetryLogin` and `Close` keep their signatures and errors.

## 3. Invariants

The model test (`lib/native/machine_model_test.go`) checks 1-5 after every step, and 6 at every
quiet point.

1. **At most one live adapter.** `adapter != nil` only in `starting` and `running`, and `running`
   implies `adapter != nil`. No adapter is created while another one that is not retired exists.
2. **Every created adapter is closed or is the current one.** `Factory` runs only inside
   `evCreate` for the current attempt in `starting`, and the adapter is installed in the same step.
   Retiring hands it to exactly one closer: the `Replacement` (server), `fxLaunch.old` (automatic),
   the exit watcher, the failed launch or `Close`.
3. **Waiting phases have their timer.** `waitingLogin` and `restartDelay` have a `wake` channel and
   no adapter; `waitingLogin` has a login and no replacement under way.
4. **Status and settings report the target of an accepted replacement.** Once a provider or account
   switch is accepted (the replacement began), `Settings().Provider` and `Settings().Account` are
   its target, through `replacing` and `starting`, until the new agent reports its own.
5. **The turn gate.** A turn begins only in `running` with no turn and no compaction, and not while
   a failed provider switch left the provider unknown (`beginTurnLocked`). `Gate` refuses every
   turn while a replacement is under way or AgentAPI stops, and the turns AgentAPI starts by itself
   while a server hold or a queue hold holds them.
6. **Quiet.** Once no effect runs, every adapter but the current one is closed.

### 3.1 Lock order

Unchanged, and written once on `httpapi.Server.mu`: the conversation's settings lock, then
`Server.mu`, then `Conversation.mu`. Transitions run under `Conversation.mu` only; they call the
`Observer`, the emitter and the server's holds, none of which takes `Server.mu`. `Begin*` run with
`Server.mu` held and take `Conversation.mu` inside it. No effect takes `Server.mu`.

## 4. What stays outside

- **Adapters** (`claude/`, `codex/`, `pi/`, `agy/`, `demo/`): unchanged. The `Sink` contract
  stays: no concurrent calls, every call checked against the sink's attempt.
- **The sink** (`sink.go`): turn, request, usage and settings events change the conversation, not
  the lifecycle. A turn that ends may post `evRecover` (provider recovery) or start `fxAccounts`
  (limit stop with auto-switch).
- **The queue hold** (`hold.go`): its own small state (none, limit, retry) with `setHoldLocked`;
  continuations go out through the server's queue (`ContinueIfDue`), as before.
- **Settings in place** (`ApplySettings`, `switchProvider`): they call the running adapter and check
  the attempt afterwards; they start no agent.

## 5. Migration

1. Add the transition core (`machine.go`): phases, attempts, events, effects, `stepLocked`, and
   move the launch steps, failed starts, exits, the restart delay and the login wait onto it, with
   unit tests of the transitions (`machine_test.go`). This deletes `launchAsync`,
   `relaunchLocked`, `relaunchAfter`, `failStart`, `signalExit`, `awaitLogin`, `relaunchWake`,
   `loginWaiting`, `started` and `generation`.
2. Make `RetryLogin`, the provider recovery and the account auto-switch events (`evRetryLogin`,
   `evRecover`, `evAccounts` with `fxAccounts`), deleting `autoSwitchAccount` and
   `recoverProviderLocked`.
3. Make the server's replacements and `Close` events (`evReplace`, `evAbandon`, `evClose`), so only
   `machine.go` changes the phase, the attempt and the adapter.
4. Name the adapter epoch the attempt everywhere.
5. Add the model-based test (`machine_model_test.go`) and update the architecture docs,
   `CLAUDE.md` and `AGENTS.md`.

The model test found that a replacement whose run failed before its start left the retired agent
open; `Replacement.Run` now closes it.

## 6. Risks

- `Factory` now runs under `Conversation.mu`. A factory that blocks or calls back into the
  conversation would stall or deadlock it. The five adapters' factories only build a struct
  (`factories_test.go`); the test factory's `Configure` must stay as simple.
- The lifecycle counts its running launches and account lookups (`lifecycle.effects`) and calls a
  test hook on each transition (`stepHook`, an atomic pointer that is nil outside tests). Both are
  for the model test.
- Launches are counted when the transition enters `starting`, before the old adapter is closed and
  before `Factory`. `Supervisor.Launches` can only be earlier than before, which makes an agent CLI
  update restart once more rather than once less.
