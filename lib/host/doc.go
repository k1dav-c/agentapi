// Package host is agentapi host serve: the launcher on a machine that
// starts a Tendyard instance for each GitHub issue a hub dispatches to it,
// in a git worktree of its own, and stops it again. The spec is
// docs/specs/issue-dispatch.zh-TW.md; cmd/host has the commands, including
// the systemd user service.
//
// # Jobs
//
// [Launcher.Start] takes the repository (found by [ScanRepos], or cloned),
// makes a worktree on agent/issue-<n> beside it (<repo>.worktrees/<n>),
// then starts an agentapi server in a session of its own with a state
// database per run, the shared instance token and an environment without
// Tendyard's variables (lib/procenv); the job's git setup goes in
// GIT_CONFIG_COUNT entries (env.go). A start goes on when the hub's
// request ends; the hub waits up to hostapi.StartTimeout. If the new
// child's PID
// can't be saved, the child is stopped rather than reported as started.
// Until its instance serves, a job reports starting.
//
// The jobs are kept in jobs.json in the launcher's directory (~/.agentapi
// by default), written whole through lib/atomicfile; one that doesn't
// parse, or is of another version, stops the launcher (loadStore).
// [Launcher.Run] takes over the jobs still running after a restart and
// starts again those that exited, after 5 s, 15 s, 45 s, 2 min, then 5 min
// (restartDelays); a job that exits again after 5 restarts in 30 minutes
// fails. The instances outlive the launcher. The process's server_id tells
// one run from the next.
//
// # API and hub
//
// [Launcher.Handler] is the API for the hub (/host, /jobs), behind the
// host token (server.go). [Launcher.ServeSocket] listens on host.sock
// (0600), where the jobs' git credential helper and gh shim get the job's
// GitHub token (credentials.go): the hub's, through [HubCredentials]
// (hub.go), or one token from github-token-file ([FileCredentials]); each
// job keeps which it started with. hub.go also sends the hub the signed
// host.* events, with a heartbeat each minute (reportLoop). It signs them,
// and the token requests, with the config file's webhook-secret: the
// machine's own key since agentapi hub join --code, read again whenever
// the file changes (hubSecret), as join and rotate replace it while the
// launcher runs. The jobs'
// instances read the launcher's config file and send task.* events
// themselves. The launcher reads the host section of
// ~/.agentapi/config.yaml ([LoadConfig]), which agentapi server skips.
//
// # Usage
//
// Unless usage-report is false (--no-usage-report), usage.go reports the
// machine's usage to the hub every five minutes, signed as the events are:
// it reads the session logs of Claude Code, Codex and Pi in each agent's
// home and each account's (lib/accounts; one home per place of logs, so a
// shared one is read once), finds their working directories
// (sessions.Workdirs) and keeps a sessions.Store of each, which reads only
// what was appended. Each store's scope (sessions.Store.SpendScope) is the
// one a Tendyard instance in the directory reports, so the hub counts it
// once. The first report of a run sends every scope, later ones those with
// calls in the last 7 days; then it sends the days of the scopes the hub
// asks for. Only figures and the directory's name go.
//
// # Locking
//
// Launcher.locks serializes what changes one job ("job:<key>") and what
// changes one clone ("repo:<owner/name>"), so a slow clone holds up only
// its repository's jobs. Take a job's lock before its repository's, and
// both before Launcher.mu, which guards the jobs, the reservations and
// jobs.json.
//
// The launcher runs on Unix only ([Supported]).
package host
