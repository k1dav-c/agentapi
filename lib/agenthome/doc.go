// Package agenthome finds the directories the agents keep their state and
// session logs in, honoring the variables the agents do:
// $CLAUDE_CONFIG_DIR or ~/.claude, $CODEX_HOME or ~/.codex, and
// $PI_CODING_AGENT_DIR or ~/.pi/agent.
//
// lib/accounts takes them as the default account, and the session-log
// readers (lib/agentlog's per-agent packages, lib/sessions) look for logs
// there.
package agenthome
