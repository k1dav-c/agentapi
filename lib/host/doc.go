// Package host is agentapi host serve: it reports to the hub what the
// agents on its machine used, sessions run outside Tendyard included.
// cmd/host has the commands, among them the systemd user service.
//
// Every five minutes [Reporter.Run] reads the session logs of Claude Code,
// Codex and Pi in each agent's home and each account's (lib/accounts; one
// home per place of logs, so a shared one is read once), finds their
// working directories (sessions.Workdirs) and keeps a sessions.Store of
// each, which reads only what was appended. Each store's scope
// (sessions.Store.SpendScope) is the one a Tendyard instance in the
// directory reports, so the hub counts it once. The first report of a run
// sends every scope, later ones those with calls in the last 7 days; then
// it sends the days of the scopes the hub asks for. Only figures and the
// directory's name go. The wire types are lib/hostapi's.
//
// [LoadConfig] reads ~/.agentapi/config.yaml: the hub and the machine's key
// (webhook-url and webhook-secret), and the host section, which agentapi
// server skips. Of that section only usage-report is left: the other keys,
// from when this was the launcher of issue jobs (before 7.0), are ignored,
// and the files and worktrees of those jobs are left as they are. Each
// report reads the hub and the key anew, as agentapi hub join and rotate
// replace them while it runs.
//
// A [Reporter] is used by its Run alone; it needs no lock.
package host
