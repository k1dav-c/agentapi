// Package atomicfile replaces a file at once, so that a crash leaves the old
// data or the new, never part of either nor an empty file.
//
// [Write] writes a temporary file in the target's directory, syncs it, makes
// it 0600, renames it into place and syncs the directory. The directory must
// exist. Two writers of one path need their own lock; the last rename wins.
//
// Users: lib/userconfig (the config file), lib/registry (registry entries),
// lib/host (jobs.json and the instance token), lib/provider (the hub's
// providers it keeps), lib/providerlog (the ledger's rewrite) and
// lib/accounts (a new account's .claude.json).
package atomicfile
