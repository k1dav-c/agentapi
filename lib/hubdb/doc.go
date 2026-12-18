// Package hubdb is the hub's database: one SQLite file that keeps
// everything the hub keeps across restarts. That is the instances and
// their spans of work, the activity, the webhook delivery IDs, the push
// devices, the model providers and their prices, the dispatch's machines
// and jobs, and the GitHub App. lib/hub names the file ([FileName], or
// <name>.db for --state <name>.json).
//
// [Open] creates it 0600 and opens it with the pure-Go modernc driver: WAL,
// synchronous FULL, one connection holding an exclusive lock (another hub
// gets [ErrInUse]). Migrations run by PRAGMA user_version (migrate.go: a
// migration that ran never changes; a new one goes at the end), and a
// database of a newer hub is refused.
//
// # Writes
//
// Each part of the hub keeps its state in memory, implements [Part] and
// calls [Marker.Mark] when it changed ([DB.Register]). One background
// goroutine writes every marked part in one transaction, within the
// shortest delay they asked for, so changes made together commit together
// and a crash leaves what the last transaction had of every part. A part
// whose transaction failed is written again a second later (the failure is
// logged once, through lib/writeretry). [DB.Update] writes at once, for a
// change the caller answers only once it is kept. [DB.Close] writes what is
// left; [DB.Kill] closes without writing, for tests.
//
// Small state kept whole is a versioned document: [DB.Document] returns a
// [DocumentWriter] (a Part), and [LoadDocument] and [SaveDocument] read and
// write one at once. A document of another version, or one that doesn't
// parse, is an error, unless the caller drops it (a cache). [Each] and
// [CloseRows] read rows; lib/statedb uses CloseRows too.
//
// # Locking
//
// DB.writeMu serializes the transactions, and DB.mu guards the registered
// parts. A flush calls each Part's Persist with writeMu held, and a Persist
// takes its part's own lock. So never call [DB.Update], [Marker.Flush],
// [DB.Flush] or [DB.Close] while holding a lock that the part's Persist
// takes.
package hubdb
