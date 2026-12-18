// Package providerlog keeps the provider ledger: which model provider each
// agent session ran on, and from when. Claude Code's session log doesn't say
// which endpoint a call went to (Tendyard points the agent at a provider
// through its environment), so the ledger is what attributes a Claude Code
// session's calls to a provider. Codex's log names the provider itself.
//
// The ledger is a JSON Lines file, [FileName] beside the config file
// (~/.agentapi/provider-ledger.jsonl by default), mode 0600, shared by every
// Tendyard instance of the user on the machine. Each line is an [Entry]:
//
//	{"at": "<RFC 3339>", "agent": "claude", "session": "<ID>", "provider": "<ID or default>"}
//
// [Ledger.Record] appends one line in one O_APPEND write. At a process's
// first append, then at most once a day, it rewrites the file through
// lib/atomicfile without the entries older than [Retention] (90 days) and the
// lines it can't read; the file is rewritten only when it drops something.
// [Ledger.Sessions] reads only what was appended since its last read and
// starts over when the file shrank or the line it stopped at is gone (a
// rewrite). [At] gives the provider of a session at a time: the latest mark
// at or before it, "" (the agent's own) before the first.
//
// # Locking
//
// A Ledger is safe for concurrent use. Appends and rewrites take writeMu,
// then provider-ledger.jsonl.lock (lib/filelock, 5 s at most), so other
// processes' appends are never lost to a rewrite. Reads take mu only. The
// maps and slices Sessions returns are never changed afterwards.
//
// Users: cmd/server opens it (httpapi.NativeConfig.ProviderLedger);
// lib/httpapi appends what native.Config.ProviderUsed reports, in the
// background; lib/sessions reads it (sessions.Config.Providers).
package providerlog
