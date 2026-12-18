// Package codexlog reads Codex's session logs (rollouts): the rich
// messages, timeline events, prompts, thread name and model calls their
// records hold, and where Codex keeps them.
//
// Layout: every directory's sessions are in one tree,
// $CODEX_HOME/sessions/YYYY/MM/DD/rollout-<time>-<thread ID>.jsonl
// ([SessionsRoot], [Rollouts], [LogOf]). The first line is the
// session_meta ([SessionMeta], [Header]), with the working directory;
// [Metas] reads each file's first line once, since finding a directory's
// sessions takes the first line of every file. A fork's log holds only what
// happened since it forked; [ScanLog] reads the forked thread's lines first
// ([ScanForked]).
//
// Lines are {type, timestamp, payload} envelopes. [Parser] emits a turn as it
// grows, and tells the context Codex adds in the user's name from what the
// user wrote (context.go). Code-mode exec calls are turned back into shell
// commands and their output (exec.go). [Namer] reads the thread name from
// $CODEX_HOME/session_index.jsonl, not the log. [Calls] takes each change of
// the thread's running token total as a call, with the turn's model and the
// thread's model provider: session_meta's, then each thread_settings_applied
// event's. [ProviderID] maps "agentapi-<id>" ([ProviderPrefix]) to Tendyard's
// provider <id>; any other name is the agent's own.
//
// Parsers and call readers keep one log's state and are not safe for
// concurrent use; [Namer] and [Metas] guard theirs with a lock.
//
// Users: lib/native/codex, lib/sessions.
package codexlog
