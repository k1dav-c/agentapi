// Package activity answers the hub's Activity card and year in review (GET
// /api/activity, GET /api/wrapped) from the usage history (lib/hub/usage),
// the one record of what the agents spent and worked, and keeps the issue
// dispatch's counts the year in review adds.
//
// [Activity] holds no figures of its own: each request reads the days of
// the time zone it asks for ([usage.Usage.Days]) and, for the year in
// review, each agent type's and project's work and spend
// ([usage.Usage.Breakdown]). summarizeYear (wrapped.go) is a pure function
// over the year's days and breakdown.
//
// [Counts] (dispatch.go) follows the dispatch's board ([Counts.CountIssues])
// and counts, by UTC day, the rounds of its jobs that started, opened a
// pull request and ended done with one, a year and a day of them. Each
// round counts once: the count and the mark that it counted commit in one
// transaction. It is a hubdb.Part (tables dispatch_counts and
// dispatch_jobs); its lock guards all of its state.
//
// Until 6.2 the activity kept a ledger of its own, hour by hour; a lib/hubdb
// migration moved it into the usage history, which counts it only where
// its own rows don't have the day.
//
// lib/hub creates it with [New], runs its counts' CountIssues and mounts
// its routes with the work going on ([usage.Ongoing]). [Activity.Notify]
// tells lib/hub of a change to the dispatch's counts, for the browsers'
// activity event (the usage history tells of its own). [WireTypes] lists
// its answers for the hub's schema.
package activity
