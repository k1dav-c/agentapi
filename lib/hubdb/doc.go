// Package hubdb is the hub's database: one SQLite file that keeps
// everything the hub keeps across restarts. That is the instances and
// their spans of work, the usage history (with the activity ledger of
// hubs before 6.2 moved into it), the dispatch's counts, the accounts'
// usage limits, the insights, the task cards, the instances' git repositories, the webhook delivery IDs, the push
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
// change the caller answers only once it is kept. [DB.Erase] is an Update
// that leaves nothing of what it deleted in the files: every write zeroes
// what it frees (secure_delete), and Erase then truncates the WAL. [DB.Close] writes what is
// left; [DB.Kill] closes without writing, for tests.
//
// Small state kept whole is a versioned document: [DB.Document] returns a
// [DocumentWriter] (a Part), and [LoadDocument] and [SaveDocument] read and
// write one at once. A document of another version, or one that doesn't
// parse, is an error, unless the caller drops it (a cache). [Each] and
// [CloseRows] read rows; lib/statedb uses CloseRows too.
//
// # Backups
//
// [DB.Snapshot] writes a consistent copy of the database (VACUUM INTO on
// its one connection, so it waits for a write in progress) into a file
// and a directory only their owner can read, through a temporary file
// renamed into place. [DB.Backups] is the schedule lib/hub runs
// ([Backups.Run]): a snapshot when the hub starts and every interval
// (a day by default), named <name>-<UTC time>.db; it keeps the newest
// snapshot of each of the last 7 UTC days and of each of the last 4 ISO
// weeks, and removes the others of that name. A failed snapshot is logged
// and taken again after a minute, doubling up to an hour; [Backups.Status]
// and [Backups.Subscribe] tell the hub's page.
//
// [OpenWith] with [Options].BackupDir (lib/hub sets it unless backups are
// off) copies a database of an older schema into that directory before
// it migrates it: <name>-<UTC time>-before-v<N>.db, N the schema migrated
// to, at the old schema. If the copy fails, the database isn't migrated
// and OpenWith fails. The schedule never removes these copies (their names
// aren't its snapshots'); there is one per upgrade that changes the schema.
//
// [Restore] puts a snapshot in place of a database no hub has open
// ([ErrInUse] otherwise). It checks the snapshot first ([CheckSnapshot]:
// it opens, passes quick_check, has the hub's tables and a schema no newer
// than this hub's, else [ErrNewerSnapshot]), keeps the database it replaces
// as <path>.before-restore-<UTC time>, and copies the snapshot in with
// SQLite's backup API while it holds the database's lock.
//
// # Locking
//
// DB.writeMu serializes the transactions, and DB.mu guards the registered
// parts. A flush calls each Part's Persist with writeMu held, and a Persist
// takes its part's own lock. So never call [DB.Update], [Marker.Flush],
// [DB.Flush] or [DB.Close] while holding a lock that the part's Persist
// takes.
package hubdb
