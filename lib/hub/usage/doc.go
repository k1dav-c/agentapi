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
// instance's logs). The scopes keep their machine and source, so another
// reporter (a machine's launcher, covering every session on the machine)
// can add rows under its own scopes later.
//
// # Locking and writes
//
// [Usage] is a hubdb.Part: it keeps the scopes and instances and the rows
// it hasn't written in memory under its lock, and writes them about a
// second after a change. Reads ([Usage.History]) flush first, then query
// the database without the lock.
package usage
