// Package claude drives Claude Code as a native.Adapter through its
// stream-json protocol. The CLI runs headless (claude -p --input-format
// stream-json --output-format stream-json --permission-prompt-tool stdio),
// and Tendyard picks the session: --session-id for a new one, --resume
// (with --fork-session for a copy) for an earlier one. Arguments that
// conflict with that are refused by [NewFactory].
//
// Besides the messages, the stream carries Claude Code's control
// protocol: initialize, can_use_tool (approvals, questions and plans),
// set_permission_mode, set_model, apply_flag_settings, get_settings,
// get_context_usage, get_usage and interrupt. Control requests wait for
// their answers in an agentio.Calls.
//
// Before the session starts, `claude auth status --json` checks the login;
// a missing one is a native.LoginRequiredError. initialize's account names
// the subscription account, which the rate limits report (account.go); its
// ID hashes the account's and organization's UUIDs in .claude.json (read,
// never written) when that file names the same email address. The stream is parsed with
// the session log's parser (lib/agentlog/claudelog), so the live messages
// and the history read the same.
//
// The adapter is a native.ProviderRunner. It switches providers in place
// with apply_flag_settings, pointing ANTHROPIC_BASE_URL at the provider
// proxy with the proxy's token and the model in the model variables, then
// set_model. Going back to Claude Code's own provider needs a new process
// (native.RelaunchError); a switch that fails half-way asks for a recovery
// relaunch on the previous provider.
//
// The adapter runs its process on agentio.Host. cmd/server builds its
// factory.
package claude
