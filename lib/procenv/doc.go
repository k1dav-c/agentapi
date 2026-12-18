// Package procenv builds the environment of the processes Tendyard starts.
//
// [ForAgent] is the agent's environment, also used for its CLI's update and
// --version and for the headless drafts of lib/gitdraft. It drops the
// variables a parent agent session sets for the commands it runs (Claude
// Code's session markers and messaging token, Codex's thread and sandbox
// markers, PI_CODING_AGENT, AI_AGENT) and Tendyard's secrets (any
// AGENTAPI_*_TOKEN or AGENTAPI_*_SECRET, and AGENTAPI_HUB_JOIN_CODE), then appends the entries the
// caller sets. The agent's configuration (CLAUDE_CONFIG_DIR, CODEX_HOME,
// ANTHROPIC_*) stays. When an HTTP proxy variable is set, loopback is added
// to NO_PROXY and no_proxy, so the agent reaches the provider proxy on
// 127.0.0.1.
//
// [WithoutAgentAPI] drops every AGENTAPI_* variable, so an agentapi started
// from it isn't configured by ours. The terminal's shell (lib/httpapi) and
// the launcher's jobs (lib/host) get both filters.
//
// Users: the native adapters, lib/gitdraft, lib/httpapi, lib/host and
// cmd/server.
package procenv
