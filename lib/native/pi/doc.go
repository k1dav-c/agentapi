// Package pi drives the Pi coding agent as a native.Adapter through its
// RPC mode: `pi --mode rpc --session-id <id>` (--fork <id> for a copy),
// with JSON commands on stdin and JSON events and responses on stdout,
// one object per line.
//
// Commands are prompt (also to steer), abort, get_state,
// get_available_models, set_model, set_thinking_level and compact.
// Extension dialogs arrive as UI requests, answered with
// extension_ui_response. Pi logs in from its own terminal UI, so a start
// whose state names no model and lists none is a missing login.
//
// A run ends with agent_settled. When one ends with agent_end that won't
// be retried and no agent_settled follows, the adapter ends the turn once
// Pi has been quiet for 10 seconds, and reports the drift
// (agentio.Drift.Unexpected). Pi's own retries (auto_retry_end without
// success) end a turn as transient.
//
// The adapter runs on agentio.Session; its timeline comes from
// lib/agentlog/pilog. Pi doesn't support Tendyard's provider switching.
// cmd/server builds its factory ([NewFactory]).
package pi
