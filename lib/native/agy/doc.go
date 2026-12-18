// Package agy drives Antigravity CLI (agy) as a native.Adapter through the
// Agent Client Protocol of `agy acp`: JSON-RPC 2.0 on stdin and stdout,
// one message per line (lib/native/jsonrpc).
//
// A turn is one session/prompt request, whose response ends it; another
// session/prompt during the turn steers it, and session/cancel interrupts
// it. session/update notifications stream the reply and the tool calls.
// The session opens with session/new, session/resume or session/load;
// settings go through session/set_mode, session/set_model and
// session/set_config_option (the thinking level).
//
// agy asks for approvals with session/request_permission. Bypass is the
// adapter's own mode: agy runs in its default mode and the adapter
// approves each request itself. In agy's accept-edits mode the adapter
// approves only the edits in the working directory that agy still asks
// for. ACP reports no usage limits, so the adapter reads them from
// `agy -p /quota` in the background.
//
// The adapter runs on agentio.Session. agy keeps no session log that
// Tendyard reads; the timeline comes from agentlog.MessageEvents.
// cmd/server builds its factory ([NewFactory]).
package agy
