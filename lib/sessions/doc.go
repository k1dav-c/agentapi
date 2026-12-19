// Package sessions reads an agent's earlier sessions in a working directory
// from its session logs: the list of them, a session's conversation, the
// subagents it ran and what its model calls cost. It reads Claude Code's,
// Codex's and Pi's logs ([Supported]), through lib/agentlog.
//
// The server holds one [Store] for its agent and directory. It serves
// GET /sessions and resume ([Store.List], [Store.ReadHistory]), the
// subagents ([Store.Subagents], [Store.ReadSubagent], [Store.SubagentEvents]
// for GET /timeline?subagents=true) and the costs ([Store.Costs] for
// GET /sessions, GET /cost, the summary's spend and the webhook). A Store is
// safe for concurrent use.
//
// # Incremental reading
//
// The logs of a long session run to hundreds of megabytes, so the Store keeps
// what it read in agentlog indexes and reads only what was appended since.
// Costs reads every log of the directory as an agentlog.Pass, so the
// indexes' bounds never forget a log just before it is read again.
// Concurrent Costs calls share one reading (singleflight); a reading in which
// no log's calls changed returns the last result, and otherwise only the
// sessions whose logs changed are worked out again.
//
// # Costs
//
// Calls copied by a fork count once, in the earliest session, ordered by the
// logs' creation times (statx on Linux, stat on macOS; elsewhere their first
// lines'). lib/pricing prices each call. Claude Code's cost-state records add
// the tokens its log doesn't list (compaction) as unitemized calls; a cost
// that differs from Claude Code's for the same tokens is logged once per
// model.
//
// Each call counts toward its model provider ([ModelCall].Provider, empty for
// the agent's own; [SessionCost].Providers). Codex's log names it
// (codexlog.ProviderID). A Claude Code call takes the provider of its
// session's latest provider-ledger entry at or before it ([Config].Providers,
// lib/providerlog); a subagent's calls are its session's, a fork's copied
// calls the earlier session's, and a call before any entry is the agent's
// own. Pi's calls are always its own. A call to a provider that has a price
// for its model ([Config].ProviderPrices, from provider.Source.Prices) is
// priced at it instead of lib/pricing's. The reading keeps a digest of those
// prices; when it changes, every session is priced again though no log
// changed. [SessionCost.WithProviderNames] fills in the providers' names.
//
// # Spend
//
// [Store.SpendScope] hashes the machine's host name and ID with
// [Store.Scope]: every Tendyard instance of the agent in the directory, and
// the machine's launcher, find the same one. [SpendOf] and [SpendHistoryOf]
// add a [SessionCost] up as a summary's spend and GET /spend/history do;
// lib/httpapi and lib/host share them.
//
// # The whole machine
//
// [Config].Home reads another home of the agent's logs than lib/agenthome's
// (an account's CLAUDE_CONFIG_DIR or CODEX_HOME). [Workdirs] finds the
// working directories an agent's logs in one home record, from the start
// of each log, read once, so lib/host's launcher makes a Store of each and
// reports every session on the machine, those outside Tendyard too.
// Stores of one Codex home share the first lines of its logs
// ([Config].CodexMetas).
//
// # Drift
//
// Each log's agentlog.Drift counts what it holds that its format doesn't
// know. After a reading, the Store hands what is new to [Config].Drift (a
// lib/drift collector, for the summary) and logs the log's drift once at
// Warn only if the collector says one of its keys is due, so one record
// type in a thousand logs warns once.
//
// Users: lib/httpapi makes the Store and serves it; lib/host scans the
// machine with Workdirs and Stores.
package sessions
