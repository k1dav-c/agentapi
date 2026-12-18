// Package agentlog has what reading the agents' session logs takes,
// whichever agent wrote them. Each format is read by its own subpackage:
// claudelog (Claude Code), codexlog (Codex) and pilog (Pi). Antigravity CLI
// logs aren't read.
//
// It holds:
//
//   - the interfaces each format implements: [LineParser] (rich messages),
//     [SessionEventParser] (timeline events), [SessionNamer] (the session's
//     name), [CallReader] (model calls, as [Call]) and [Format];
//   - line reading: [ScanFile], [ReadLine] and [MaxLineLength] (64 MiB; a
//     longer line is skipped), and [Field], [Members] and [StringField],
//     which find a line's top-level fields without decoding all of it;
//   - [MessageEvents], the timeline events of rich messages, for the pi and
//     agy adapters, which get messages rather than log lines;
//   - [Index], what was read of a set of logs, file by file;
//   - [Drift], which counts what a log holds that its format doesn't know.
//
// # Index
//
// An [Index] keeps how far each file was read and the reader that read it,
// so a growing log is read only from where it stopped. Only complete lines
// are read. A file that shrank, was replaced (another inode or creation time)
// or rewritten before where its reader stopped is read again from the start
// by a new reader. The index keeps at most maxFiles files and readers of
// about maxBytes, forgetting the files read longest ago, except those a
// [Pass] read: a pass reads every log in the same order each time, and a
// bound that forgot the oldest would forget each file just before it is read
// again. An Index is safe for concurrent use; each file's reader is used
// under that file's own lock.
//
// # Drift
//
// Agents add record types and rename fields. A [Drift] counts, per log,
// records of unknown types, lines that don't decode, and model calls without
// a model or usage or whose usage reads as no tokens (which would cost $0
// without a word). [Drift.Report] logs each kind once per log at Warn, with
// the CLI version the log records; [Drift.Flush] hands out what was counted
// since the last flush, by agentstate.DriftKind and key, for lib/sessions
// to give the server's lib/drift collector.
//
// Users: lib/sessions (history, subagents, costs) and, through the
// subpackages, the native adapters, which parse their stream with the same
// code, so a prompt, injected context or tool result is decided once.
package agentlog
