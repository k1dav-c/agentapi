// Package filelock takes an exclusive lock on a file, which the Tendyard
// processes of one machine take in turn.
//
// [Lock] creates the file, takes an flock on it and polls every 100 ms while
// another process holds it, until the context ends. The file stays after
// unlock. Where flock is missing (Windows, AIX) Lock locks nothing: on
// Windows Tendyard doesn't restart in place, so only agentapi update
// replaces the program.
//
// Users: lib/selfupdate (replacing the program), lib/providerlog (appends
// and the rewrite of the provider ledger) and cmd/server (an agent CLI that
// updates itself).
package filelock
