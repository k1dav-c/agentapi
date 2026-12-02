package agy

import (
	"strings"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/jsonrpc"
)

// loginHint tells the user how to log agy in: `agy acp --login` signs in
// with Google by pasting a code, which works without a browser on the
// machine, and `agy acp` reuses the login.
var loginHint = agentstate.LoginRequired{
	Agent:   "Antigravity CLI",
	Message: "Antigravity CLI is not logged in.",
	Command: "agy acp --login",
	Detail:  "Run agy acp --login (or agy) in a terminal and log in with Google, or set GEMINI_API_KEY for AgentAPI.",
}

// isLoginError reports whether agy refused a request for want of a login:
// ACP's "Authentication required", or native.IsAuthError's words. agy
// gives most of its other failures the same code, so the code alone
// doesn't say.
func isLoginError(err *jsonrpc.Error) bool {
	if native.IsAuthError(err.Message) {
		return true
	}
	if err.Code != codeAuthRequired {
		return false
	}
	l := strings.ToLower(err.Message)
	return strings.Contains(l, "authentication required") || strings.Contains(l, "api key is missing") ||
		strings.Contains(l, "not authenticated") || strings.Contains(l, "not logged in")
}

// isLimitError reports whether an error says the account's quota is used
// up: native.IsLimitError's words, or Gemini's own ("You have exhausted
// your capacity on this model", "... quota will reset after 2h").
func isLimitError(text string) bool {
	if native.IsLimitError(text) {
		return true
	}
	l := strings.ToLower(text)
	return strings.Contains(l, "exhausted your") || strings.Contains(l, "quota will reset") || strings.Contains(l, "resource_exhausted")
}
