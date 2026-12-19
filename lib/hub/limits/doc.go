// Package limits is the hub's record of the subscription accounts the
// instances run on and their usage limits: each account's windows now, and
// their samples of the last 30 days. It serves GET /api/accounts/limits and
// GET /api/accounts/limits/{id}.
//
// An account is what an instance's summary names in usage.account (Claude
// Code and Codex say who they are signed in as; the ID hashes the CLI's own
// IDs for the account, so the same account on two machines is one). An
// agent that doesn't say (Antigravity CLI) counts as one account per agent
// and machine, marked inferred; Claude Code and Codex instances of earlier
// releases, which may run on any of a machine's accounts, aren't counted.
//
// [Limits.Observe] takes each instance's summary. Several instances report
// the same window, some of them with what they last heard long ago, so the
// hub takes a value only when it is news from that instance (changed since
// it last reported it) and the best it has of the window: one that resets
// later, or of the same window with as much used or more (use only grows
// within a window), or the instance's own update of its value. A window
// whose reset time passed counts as empty. Each value taken is a sample, at
// most one per window every 10 minutes (the bucket's latest), none when it
// says what the last one did. An account with no sample for a day is stale.
//
// The rows live in the hub's database (lib/hubdb): [Limits] is a
// hubdb.Part, written about a second after a change, only the rows that
// changed (limit_accounts, a JSON record of each account; limit_samples).
// It keeps everything in memory too, and its lock guards all of its state.
// Email addresses are kept and served to signed-in browsers, never logged.
//
// lib/hub creates it with [New] and feeds it the store's changes
// (lib/hub/limits_follow.go). [Limits.Notify] tells lib/hub of a change
// the answers show, for the browsers' limits event; the function runs under
// the limits' lock and must not block. [WireTypes] lists its answers for the hub's
// schema.
package limits
