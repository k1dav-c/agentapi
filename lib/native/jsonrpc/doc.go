// Package jsonrpc is the JSON-RPC 2.0 the codex and agy adapters speak
// with their agents, one message per line: the [Message] and [Error]
// types, and a [Client] that sends requests, notifications and responses
// over an agentio.Writer and matches the agent's responses to the
// requests waiting for them (agentio.Calls). The adapter's read loop
// hands each response to [Client.Resolve]; once the agent's output ends,
// every waiting call fails.
package jsonrpc
