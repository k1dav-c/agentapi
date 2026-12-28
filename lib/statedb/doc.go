// Package statedb keeps a native session's conversation in a SQLite file
// (--state-db) so it survives restarts: messages, rich messages, timeline
// events, requests, the queue, the tasks, the task cards the hub hasn't
// taken (outbox.go, which another conversation keeps), and what resumes the
// agent's session. It uses modernc.org/sqlite, so builds need no cgo.
//
// # Storage
//
// [Open] creates the file 0600 and opens it in exclusive locking mode with
// WAL: no second process can use it ([ErrInUse]). [Check] tells, without
// changing the file, why it couldn't be opened. Numbered migrations update
// the schema, PRAGMA user_version holding its version; each names the oldest
// schema that may write the file once it ran (min_writer_schema in meta), so
// an older Tendyard refuses a file it would damage and goes on with one that
// only gained tables or columns. Unreadable rows are logged and skipped.
//
// The meta table holds the agent type, transport and working directory (the
// server refuses a file of another session, or of AgentAPI 2's PTY
// transport, in lib/httpapi), the epoch and seq, the session reference and
// name, the webhook settings changed through the API, seen_at, and
// conversation_state ([MetaState]): agentstate.StoredState as one versioned
// JSON object, version 2. A field added to it keeps the version; a change
// that would mislead an older reader raises it. A reader that finds a higher
// version, or an envelope it can't decode, restores no stored state and keeps
// the envelope through later writes. The per-part keys of 3.7.2 and earlier
// aren't read.
//
// # Reads
//
// [DB.LoadRecent] loads the messages and tasks, and the rich messages and
// timeline events of the latest tasks only ([Snapshot.Window] says where the
// rest begins). [DB.RichMessagesOf] and [DB.SessionEventsOf] read earlier
// pages; [DB.EachSessionEvent] and [DB.EachEarlier] go through the rows 500
// at a time, for the timeline export and the upload pruning, so writes go on
// in between.
//
// # Writes
//
// Writes are asynchronous: the emitter enqueues changes, which a background
// goroutine commits in one transaction every 200 ms, so streaming never waits
// for the disk. A message is encoded on the writing goroutine, when first
// tried. A batch that fails is kept, merged with later writes by key and
// tried again after 50 ms, doubling up to 30 s (lib/writeretry). After four
// failures in a row [DB.OnWriteError] is called once, and
// [DB.OnWriteRecovered] when a write goes through again; both run on the
// writing goroutine with no lock held. Kept writes over 64 MiB are dropped
// with an error wrapping [ErrChangesDropped]. [DB.Flush] writes at once
// (SIGUSR1, the history reads). [DB.Close] tries a failing final write three
// times within 10 s; a file with changes it couldn't write isn't marked clean,
// so the next start gives the conversation a new epoch.
//
// # Locking
//
// The lock order is writeMu, then mu (see [DB.Flush] and write.go). mu guards
// the pending writes and the retry state; writeMu keeps batches in the order
// they left pending. The enqueue methods take only mu and never touch the
// disk, so the emitter may call them under its own lock.
//
// Users: lib/httpapi opens and restores it, lib/convstate writes every change
// through its Persister, cmd/server checks it at startup. [WithClock] and
// [WithBegin] are for tests.
package statedb
