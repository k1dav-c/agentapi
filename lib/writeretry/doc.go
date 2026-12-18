// Package writeretry keeps the state of a write that keeps failing: how many
// attempts in a row failed, when the next one is due, and whether the failure
// was reported. Writers that keep what they couldn't write and try it again
// later share it, so they count, back off and report one way; each logs in
// its own words.
//
// [Backoff] is the delay: Base after the first failure, doubled after each
// next one up to Max; Base == Max is a fixed delay. [State.Failed] notes a
// failure and says once per run of failures when to report it (after
// reportAfter in a row); [State.Succeeded] ends the run and returns the
// [Recovery]. A quartz clock makes it testable.
//
// A State is not safe for concurrent use: its writer guards it with its own
// lock.
//
// Users: lib/statedb (50 ms doubling to 30 s), lib/hubdb (a fixed second).
// lib/webhook uses only Backoff, for the delay between delivery attempts.
package writeretry
