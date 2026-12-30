// Package dispatch is the hub's issue dispatch. It starts work on a GitHub
// issue on a machine's launcher (agentapi host serve, lib/host), passes the
// reviews of its pull request to the agent, and stops it when the pull
// request closes. It keeps the machines, the jobs with their runs' costs
// and the last 50 messages each agent was sent, and the hub's GitHub App,
// from which the launchers get their jobs' tokens. The spec is
// docs/specs/issue-dispatch.zh-TW.md.
//
// lib/hub creates the [Service] ([New]) and mounts it when hub.Config.Dispatch
// is set. The dispatch uses the launcher's types from lib/hostapi, so the
// hub never builds the launcher.
//
// # Events and routes
//
//   - host.* events at the hub's /hooks ([Service.HostEvent]) add and
//     update the machines and reconcile their jobs: a start whose answer the
//     hub lost is adopted from the machine's next report, and a job no start
//     asked for is stopped with its worktree kept.
//   - task.* events ([Service.TaskEvent]) add up each run's cost, and
//     [Service.Saw] takes its spend and work time from what the hub read of
//     the run's instance (seen.go).
//   - POST /api/dispatch ([Service.MountDispatch]: a signed-in browser or
//     --dispatch-token) starts, messages, links a pull request to and stops
//     jobs ([Service.Dispatch]). A start answers once its job is starting
//     on the machine reserveStart picked; the hub then calls the launcher in
//     the background (runStart) and keeps the start in its state until it
//     ends.
//   - [Service.MountSession] adds the signed-in routes: /api/hosts,
//     /api/jobs, POST /api/jobs/clear ([Service.ClearJobs]), /api/github*
//     and the App's manifest flow under /github/ (githubapp.go).
//   - [Service.MountLauncher] adds /api/github/token, where a launcher's
//     request signed with its machine's key gets a token for one job's
//     repository.
//
// [Service.Subscribe] and [Service.Board] hand the hub's browser stream the
// machines and jobs after each change (its dispatch event); [Service.BoardJSON]
// marshals the board once per change for every browser.
//
// # Trust
//
// A launcher signs with its machine's key ([Config].Machines,
// lib/hub/machinekeys), which names the machine; one still on the hub's
// shared secret names none, as every machine that joined with it has it.
// A token request is checked with the key of the machine it names (the
// hub checks the host.* events the same way), and needs that machine's
// launcher token and a job working on it; its answer is sealed with that
// key (lib/hubsync) unless the launcher is too old to send a nonce. A machine's name is pinned to
// the launcher token it first came with, and an event with another token
// is refused; [Service.ForgetHost]
// (DELETE /api/hosts/{name}) frees the name. A task.* event and a sighting
// count only for the current run's process (server_id), read by the hub at
// an address of the run's machine's launcher URL (sameMachine, machines.go,
// which caches DNS answers). [Service.InstanceToken] gives a job's
// instance its launcher's token only at that address. The hub calls a
// launcher only at an http or https URL without credentials, on an
// address that isn't link-local, unspecified or (without
// --allow-loopback-launchers) loopback, checked in HostEvent and at every
// connection; that client uses no proxy and follows no redirect
// (launcher.go, through lib/netguard).
//
// # State and locking
//
// The state lives in the hub's database through [Config].Store
// (hub.Storage.DispatchStore); without a Store it stays in memory. A state
// of another version stops the hub (decodeState). Writes go through the
// Store's StateWriter about 200 ms after a change.
//
// Service.mu guards the machines, jobs and subscribers. The dispatches of
// one job are serialized by a lock picked by the key's hash (lockJob), taken
// before Service.mu. Calls to launchers and to GitHub run without
// Service.mu.
package dispatch
