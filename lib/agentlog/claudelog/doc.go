// Package claudelog reads Claude Code's session logs: the rich messages,
// timeline events, prompts, session name and model calls their records
// hold, and where Claude Code keeps them.
//
// Layout: a session's log is <config dir>/projects/<project dir>/<session
// ID>.jsonl ([ProjectDirName], [ProjectDirs], [LogsByID]); the project
// directory is the working directory encoded ([EncodeCWD]), cut at 200
// characters and followed by a hash for a long path. [Header] reads a log's
// session ID and start; up to [MaxPreambleLines] lines without a session may
// come first.
//
// [Parser] joins an assistant turn, which Claude Code logs one content block
// per line under one message ID. [UserText] and [UserBlocks] tell what the
// user wrote from tool results and what Claude Code adds. [Namer] follows the
// generated title and /rename (a custom title wins). [Calls] reads each
// assistant message's usage once per message ID, and the cost-state records,
// what Claude Code counted itself. [EventParser.Events] is also called by the
// native Claude adapter with the entries of its stream.
//
// Parsers, namers and call readers keep one log's state and are not safe for
// concurrent use.
//
// Users: lib/native/claude, lib/sessions.
package claudelog
