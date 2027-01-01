// Package activity answers the hub's Activity card and year in review (GET
// /api/activity, GET /api/wrapped) from the usage history (lib/hub/usage),
// the one record of what the agents spent and worked.
//
// [Activity] holds no figures of its own: each request reads the days of
// the time zone it asks for ([usage.Usage.Days]) and, for the year in
// review, each agent type's and project's work and spend
// ([usage.Usage.Breakdown]). summarizeYear (wrapped.go) is a pure function
// over the year's days and breakdown.
//
// Until 6.2 the activity kept a ledger of its own, hour by hour; a lib/hubdb
// migration moved it into the usage history, which counts it only where
// its own rows don't have the day.
//
// lib/hub creates it with [New] and mounts its routes with the work going
// on ([usage.Ongoing]). The usage history tells of its changes, for the
// browsers' activity event. [WireTypes] lists its answers for the hub's
// schema.
package activity
