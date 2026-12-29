// Package fleetdrift is the hub's record of the protocol drift its
// instances reported (lib/drift, the summaries' drift): what each agent's
// CLI sent, or its session logs held, that Tendyard doesn't understand, by
// instance, kept for 30 days across restarts of the hub and of the
// instances. The Usage page's Protocol drift card shows it, from the
// browsers' drift event.
//
// An instance's summary lists its drift since that run of it started, so a
// restart counts from zero again. [Drift.Observe] keeps each entry by
// instance and run (server_id): an entry's row takes the run's count and
// times, and [Drift.Entries] adds up the runs of each instance. An entry
// not seen for 30 days goes ([Drift.Maintain], hourly); past maxRows rows,
// the one seen longest ago goes first. [Drift.Forget] drops an instance the
// hub forgot.
//
// The rows live in the hub's database (lib/hubdb, drift_entries): [Drift]
// is a hubdb.Part, written about a second after a change, only the rows
// that changed. It keeps them in memory too, and its lock guards all of its
// state. [Drift.Notify] tells lib/hub of a change, for the drift event; the
// function runs under the lock and must not block. [Drift.JSON] is the
// event's data, marshalled once for every browser until the next change.
//
// lib/hub creates it with [New] and feeds it the store's changes
// (lib/hub/drift_follow.go). [WireTypes] lists its body for the hub's
// schema.
package fleetdrift
