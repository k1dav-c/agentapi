// Package codex drives Codex CLI as a native.Adapter through
// `codex app-server`, its JSON-RPC 2.0 protocol over stdio
// (lib/native/jsonrpc).
//
// A session is a thread: thread/start, thread/resume or thread/fork open
// it, and turn/start (carrying the settings), turn/steer, turn/interrupt
// and thread/compact/start act on it. Approvals, questions and MCP
// elicitations arrive as server requests; the plan mode is a
// collaboration mode. model/list gives the setting options. Before the
// thread opens, account/read checks the login when the model provider
// needs an OpenAI one, and names the ChatGPT account the rate limits
// report. The user's codex arguments are split into
// app-server flags and thread settings; flags app-server can't honor are
// refused by [NewFactory].
//
// The adapter is a native.ProviderRunner, but every switch is a
// native.RelaunchError with Carry: Codex binds a thread to its provider,
// and a thread holds items another provider refuses. The new app-server
// runs on the provider as a model_providers entry named agentapi-<id>,
// which the session log records (codexlog.ProviderID), calling the
// provider proxy with the proxy's token in AGENTAPI_PROVIDER_API_KEY. The
// new thread gets the conversation as text through thread/inject_items,
// the latest messages that fit in 200,000 characters.
//
// The adapter shapes its rich messages as lib/agentlog/codexlog does, so
// the live messages and the history read the same. It runs its process on
// agentio.Host. cmd/server builds its factory.
package codex
