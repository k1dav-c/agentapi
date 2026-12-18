// Package drift collects, for one server, what its agent's CLI sent and
// its session logs held that AgentAPI doesn't understand: protocol drift.
//
// The native adapters (through agentio.Drift) and the session-log readers
// (through agentlog.Drift, read by lib/sessions) each count what they
// don't understand where they are, and report it to the server's one
// [Collector]: a kind (agentstate.DriftKind), the agent type, the CLI's
// version and a short key, such as the unknown record type or method.
// The collector keeps, for each, a count and when it was first and last
// seen ([Collector.Entries], the summary's drift and GET /drift), so the
// first sign of a changed protocol shows on the hub instead of only in
// each instance's log.
//
// Its memory is bounded: past maxEntries keys it forgets the one seen
// longest ago, and it cuts keys to maxKeyLength. [Collector.Record] also
// says when a sighting should be logged at Warn: the first time the
// server sees its key, then at most once per warnInterval, so a record
// the agent sends with every turn doesn't fill the log. [Collector.Changed]
// signals that the entries changed, for the server to put them in the
// summary.
//
// A Collector is safe for concurrent use; its lock is a leaf, held while
// nothing else is called. Its methods may be called on a nil Collector,
// which keeps nothing.
//
// Users: lib/native/agentio, lib/sessions, lib/native/demo, lib/httpapi
// and cmd/server, which makes one per server.
package drift
