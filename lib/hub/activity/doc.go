// Package activity is the hub's record of what the agents did, hour by
// hour, over the last year (a year and a day), with a breakdown by UTC day
// and the year in review. It serves GET /api/activity and GET /api/wrapped.
//
// [Activity] keeps the totals of each hour: the seconds of work and the
// spend from the summaries' spend.hours. Work goes in as each span ends,
// split across the hours it covers ([Activity.AddWork]); the activity keeps
// where it counted each instance up to, so a span never counts twice. A
// scope's spend stays apart and is set, not added ([Activity.SetSpend]),
// while summaries may still list its hours (48 hours); past that it folds
// into the totals. The breakdown (activity_by.go) keeps rows under
// agent/<type>, project/<name> and the dispatch's counts
// (dispatch/issues, dispatch/pull_requests, dispatch/merged), at most 500
// keys; the agents' and the dispatch's are always kept.
// [Activity.CountIssues] follows the dispatch's board and counts each job
// round once: the count and the mark that it counted commit in one
// transaction. summarizeYear (wrapped.go) is a pure function over the
// year's totals and breakdown.
//
// The rows live in the hub's database (lib/hubdb): [Activity] is a
// hubdb.Part, written about a second after a change, only the rows that
// changed. Its lock guards all of its state.
//
// lib/hub creates it with [New] and feeds it the store's changes
// (lib/hub/activity_follow.go: spans of work, spend hours) and the work
// going on ([Ongoing]). [Activity.Notify] tells lib/hub of a change its
// answers show, for the browsers' activity event; the function runs under
// the activity's lock and must not block. It never sees the hub itself. [WireTypes] lists
// its answers for the hub's schema.
package activity
