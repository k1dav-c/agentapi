// Package usage is the hub's usage history: what each spend scope spent,
// by model provider and model, and how long each instance worked, kept in
// the hub's database for two years (731 days). It is the hub's one record
// of them: it serves GET /api/usage/history, as JSON or CSV, for the
// Usage page's Spend & tokens card, and lib/hub/activity reads it ([Usage.Days],
// [Usage.Breakdown]) for the Work card and the year in review.
//
// # Recording
//
// [Usage.SetSpend] takes a summary's spend.hours (the last 25 hours of a
// scope, each split by provider and model where the instance says) and sets
// each hour's rows to the latest figures, as the activity does
// (lib/hub/activity): an hour still under way grows, and instances of one
// scope set the same rows. Hours older than 48 hours, or more than 2 hours
// ahead, are left as they are. The first summary of a scope records from
// the start of its 25 hours (recorded_from). Each report notes the hour
// it came in (heard).
//
// [Usage.AddWork] adds a span of an instance's work, split by hour, from
// where it last counted the instance (counted): a span never counts twice,
// and lib/hub replays the store's 7 days of spans at start.
//
// Hours (usage_hours, usage_work_hours) fold into UTC days (usage_days,
// usage_work_days) once a whole UTC day is older than 367 days, so a year
// of hours counts in its days in any time zone; days older than 731 days
// go.
//
// # Reading
//
// read.go has every reader: [Usage.scan] calls a visitor with each row that
// counts in a range of local days, an hour in the day it starts in, a UTC
// day in the day its noon falls in, and the spans going on. The rows of
// the activity ledger that hubs before 6.2 kept, which a lib/hubdb
// migration moved in (source activity-import, scope ” and instance ”),
// count only for what the history's own rows lack: of the same hour
// first, then of the same UTC day's day rows, each figure apart; so an
// hour or day the history has is never counted twice, and one it lacks
// keeps the ledger's figure. The ledger's breakdown by agent and project
// (usage_import_by) counts the same way, by key and UTC day, in
// [Usage.Breakdown].
//
// # Backfill
//
// Each scope recorded from a summary is backfilled once: [Usage.Run] asks
// an instance of the scope for GET /spend/history?before=<recorded_from>,
// through the fetch lib/hub gives it, and keeps the days with source
// backfill. Those rows only cover the calls before the hub's own hours, so
// they never overlap or replace them; a backfill that runs again replaces
// the scope's earlier backfill. A failed one is tried again after an hour,
// or at once with another run of the instance. An instance too old to
// answer (404, [ErrNoHistory]) is asked again only once its run or version
// changes, logged at Debug, with one Info line of how many there are.
//
// # Gaps
//
// A report that comes more than the hours it lists after the last one
// (25 for a summary, 48 for a reporter's) leaves a gap: the hours from the
// one last heard of to the first the report lists, kept in the scope
// (usage_scopes.gaps). Run asks an instance of the scope for its days
// (GET /spend/history?from=&before=); a reporter is asked in its report's
// answer. The days are kept with source gap. An answer that says from back
// counts only the gap's hours: it replaces the scope's hour last heard of,
// which the hub recorded only up to then. One that doesn't (an instance or
// reporter before 6.2 counts every call of the day) keeps only the days
// wholly in the gap.
//
// # Sources
//
// A row's source says who reported it: instance (a summary), backfill (an
// instance's or a reporter's logs, before the hub's own hours), gap (the
// same logs, of hours the hub missed), launcher (a machine's launcher,
// which reports every session on its machine), activity-import (the
// ledger of hubs before 6.2).
//
// # Launchers
//
// [Usage.Report] takes a reporter's report (lib/hostapi's usage report),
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
// reporter's report (not the hourly fold). lib/hub turns it into the
// browsers' usage event; it must not block or call back.
//
// # Locking and writes
//
// [Usage] is a hubdb.Part: it keeps the scopes and instances and the rows
// it hasn't written in memory under its lock, and writes them about a
// second after a change. Reads ([Usage.History]) flush first, then query
// the database without the lock.
package usage
