// Package usage is the hub's usage history: what each spend scope spent,
// by model provider and model, and how long each instance worked, kept in
// the hub's database for two years (731 days). It serves GET
// /api/usage/history, as JSON or CSV, for the overview's Trends card.
//
// # Recording
//
// [Usage.SetSpend] takes a summary's spend.hours (the last 25 hours of a
// scope, each split by provider and model where the instance says) and sets
// each hour's rows to the latest figures, as the activity does
// (lib/hub/activity): an hour still under way grows, and instances of one
// scope set the same rows. Hours older than 48 hours, or more than 2 hours
// ahead, are left as they are. The first summary of a scope records from
// the start of its 25 hours (recorded_from).
//
// [Usage.AddWork] adds a span of an instance's work, split by hour, from
// where it last counted the instance (counted): a span never counts twice,
// and lib/hub replays the store's 7 days of spans at start.
//
// Hours (usage_hours, usage_work_hours) fold into UTC days (usage_days,
// usage_work_days) once a whole UTC day is older than 14 days; days older
// than 731 days go.
//
// # Backfill
//
// Each scope recorded from a summary is backfilled once: [Usage.Run] asks
// an instance of the scope for GET /spend/history?before=<recorded_from>,
// through the fetch lib/hub gives it, and keeps the days with source
// backfill. Those rows only cover the calls before the hub's own hours, so
// they never overlap or replace them; a backfill that runs again replaces
// the scope's earlier backfill. A failed one is tried again after an hour,
// or at once with another run of the instance.
//
// # Sources
//
// A row's source says who reported it: instance (a summary), backfill (an
// instance's or a launcher's logs, before the hub's own hours), launcher
// (a machine's launcher, which reports every session on its machine).
//
// # Launchers
//
// [Usage.Report] takes a launcher's report (lib/hostapi's usage report),
// which lib/hub checked was signed with the machine's own key. A scope the
// hub has of another machine is refused. A new scope is recorded from the
// start of the report's 48 hours, under the directory's name, as sessions
// outside Tendyard (the history's by=agent series machine/outside/...)
// until an instance reports it. Its hours replace the same rows a summary
// sets, the PK being (scope, at, provider, model), unless a connected
// instance reports the scope (Live): then the instance's stand. A scope not
// backfilled is asked for its days (UsageReportResponse.Backfill), which
// the next report brings and which are kept once, as an instance's.
// [Usage.Machines] (GET /api/usage/machines) has each machine's scopes'
// day and week figures from the reports of the last 15 minutes;
// usage_machines keeps when each machine last reported ([Usage.Reported]),
// and usage_machine_scopes each machine's latest figures, so a restarted
// hub has them before the next report. Its rows past those 15 minutes go
// with the next report's write.
//
// # Changes
//
// [Usage.Notify] gives a function the usage calls, under its lock, after
// what its answers show changed: hours, work, a backfill, names or a
// launcher's report (not the hourly fold). lib/hub turns it into the
// browsers' usage event; it must not block or call back.
//
// # Locking and writes
//
// [Usage] is a hubdb.Part: it keeps the scopes and instances and the rows
// it hasn't written in memory under its lock, and writes them about a
// second after a change. Reads ([Usage.History]) flush first, then query
// the database without the lock.
package usage
