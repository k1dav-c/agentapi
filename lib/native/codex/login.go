package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agentio"
	"github.com/coder/agentapi/lib/native/procutil"
)

// loginHint tells the user how to log Codex in. AgentAPI usually runs on a
// server without a browser, where the browser sign-in's redirect to
// localhost can't come back, so the hint signs in with a device code.
var loginHint = agentstate.LoginRequired{
	Agent:   "Codex",
	Message: "Codex is not logged in.",
	Command: "codex login --device-auth",
	Detail:  "Signs in with your ChatGPT plan: open the link it shows, on any device, and enter its one-time code. `codex login` signs in with a browser on this machine instead, and `printenv OPENAI_API_KEY | codex login --with-api-key` uses an API key.",
}

// loginHint is loginHint for the account the adapter starts the agent
// on.
func (a *Adapter) loginHint() agentstate.LoginRequired {
	hint := a.account.Login(loginHint, "CODEX_HOME")
	if a.hubLogin != nil {
		hint = native.RefusedHubLogin(hint, a.hubLogin)
	}
	return hint
}

// loginStatusTimeout bounds `codex login status`.
const loginStatusTimeout = 10 * time.Second

// runLoginStatus runs `codex login status`.
func runLoginStatus(ctx context.Context, c procutil.Command) (stdout, stderr []byte, err error) {
	return procutil.OutputStderr(ctx, c, 64<<10)
}

// hubLoginEnv is the variable of the hub's login token, for a Codex that
// has no login of its own: none without a token, on a model provider, or
// unless `codex login status` clearly says it isn't logged in (it exits
// with 1 and says so on stderr). app-server's own answer to account/read
// comes too late: it reads the token when it starts.
func (a *Adapter) hubLoginEnv(ctx context.Context) []string {
	a.cfg.HubLogin.Using(nil)
	if a.launch != nil {
		return nil
	}
	login, refused := a.account.HubLogin(a.cfg.HubLogin)
	if login == nil {
		a.hubLogin = refused
		return nil
	}
	checkCtx, cancel := context.WithTimeout(ctx, loginStatusTimeout)
	defer cancel()
	stdout, stderr, err := a.cfg.LoginStatus(checkCtx, procutil.Command{
		Program: a.cfg.Program, Args: []string{"login", "status"}, Env: a.env(nil), Dir: a.cwd(),
	})
	if err == nil || !bytes.Contains(append(stdout, stderr...), []byte("Not logged in")) {
		return nil
	}
	a.hubLogin = login
	a.cfg.HubLogin.Using(login)
	a.log.Info("Codex isn't logged in on this machine; starting it on the hub's login token", "token", login.Name)
	return login.Env()
}

// checkLogin asks app-server for its account. No account where the model
// provider needs an OpenAI login means Codex is not logged in; app-server
// doesn't read OPENAI_API_KEY, so a key in the environment changes
// nothing. A provider that needs no login (requiresOpenaiAuth false), or
// an app-server without account/read, lets the start go ahead.
func (a *Adapter) checkLogin(ctx context.Context) error {
	result, err := a.call(ctx, "account/read", struct{}{}, nil)
	if err != nil {
		if ctx.Err() != nil || a.loopEnded() {
			return fmt.Errorf("read the codex account: %w", err)
		}
		a.log.Debug("codex app-server didn't report its account; starting anyway", "error", err)
		return nil
	}
	var resp getAccountResponse
	if err := a.drift.Decode("account/read response", result, &resp); err != nil {
		a.log.Debug("Unexpected account/read result; starting anyway", "error", err)
		return nil
	}
	loggedIn := len(resp.Account) > 0 && string(resp.Account) != "null"
	a.log.Debug("Codex account", "logged_in", loggedIn, "requires_openai_auth", resp.RequiresOpenaiAuth)
	if !loggedIn && resp.RequiresOpenaiAuth {
		a.cfg.HubLogin.Refused(a.hubLogin)
		return &native.LoginRequiredError{Login: a.loginHint()}
	}
	identity := accountIdentity(resp, a.drift)
	if identity == nil {
		identity = native.HubLoginIdentity("codex", a.hubLogin)
	}
	if identity != nil {
		_ = a.inLoop(ctx, func() { a.loop.setIdentity(identity) })
	}
	return nil
}

// accountIdentity is the ChatGPT account of an account/read result, nil
// for an API key or none. Its ID hashes the ChatGPT account's and the
// user's IDs, else the email address.
func accountIdentity(resp getAccountResponse, drift *agentio.Drift) *agentstate.AccountIdentity {
	if len(resp.Account) == 0 || string(resp.Account) == "null" {
		return nil
	}
	var account accountInfo
	if drift.Decode("account/read account", resp.Account, &account) != nil || account.Type != "chatgpt" {
		return nil
	}
	const agent = "codex"
	workspace := ""
	if resp.WorkspaceRouting != nil {
		workspace = resp.WorkspaceRouting.ChatGPTAccountID
	}
	var id string
	switch {
	case resp.UserID != "" || workspace != "":
		id = agentstate.AccountID(agent, workspace, resp.UserID)
	case account.Email != "":
		id = agentstate.AccountID(agent, "email", strings.ToLower(account.Email))
	default:
		return nil
	}
	return agentstate.NewAccountIdentity(agent, id, account.Email, account.WorkspaceName, account.PlanType)
}

// isLimitError reports whether a turn error says that the account reached
// a usage limit: the usageLimitExceeded error code, or a limit message.
func isLimitError(e *turnError) bool {
	if e == nil {
		return false
	}
	if code, ok := errorCode(e); ok && code == "usageLimitExceeded" {
		return true
	}
	return native.IsLimitError(turnErrorText(e))
}

// transientError reports whether a turn error is an upstream failure that
// may pass, which AgentAPI tries again (app-server retried it already): the
// serverOverloaded, internalServerError and rateLimitExceeded codes, a
// connection or stream failure with no HTTP status or a 5xx or 429, or an
// error worded as one. status is the upstream HTTP status, 0 when the error
// doesn't say. ClassifyFailure puts isLimitError and isAuthError first.
func transientError(e *turnError) (status int, ok bool) {
	text := turnErrorText(e)
	if code, isCode := errorCode(e); isCode {
		switch code {
		case "serverOverloaded", "internalServerError", "rateLimitExceeded":
			return native.TransientStatus(text), true
		case "other", "":
			return native.TransientStatus(text), native.IsTransientError(text)
		}
		return 0, false
	}
	var kinds map[string]struct {
		HTTPStatusCode *int `json:"httpStatusCode"`
	}
	if json.Unmarshal(e.CodexErrorInfo, &kinds) == nil {
		for name, kind := range kinds {
			switch name {
			case "httpConnectionFailed", "responseStreamConnectionFailed", "responseStreamDisconnected", "responseTooManyFailedAttempts":
				if kind.HTTPStatusCode == nil {
					// The connection failed or dropped.
					return 0, true
				}
				return *kind.HTTPStatusCode, native.IsTransientStatus(*kind.HTTPStatusCode)
			}
		}
	}
	return native.TransientStatus(text), native.IsTransientError(text)
}

// isAuthError reports whether a turn error is a login problem: the
// unauthorized error code, an HTTP 401 on any of the error kinds, or a
// login message.
func isAuthError(e *turnError) bool {
	if e == nil {
		return false
	}
	code, ok := errorCode(e)
	if (ok && code == "unauthorized") || (!ok && unauthorizedKind(e.CodexErrorInfo)) {
		return true
	}
	return native.IsAuthError(turnErrorText(e))
}

// errorCode returns the error code codexErrorInfo is, when it is a code
// rather than error kinds with details.
func errorCode(e *turnError) (string, bool) {
	var code string
	if json.Unmarshal(e.CodexErrorInfo, &code) != nil {
		return "", false
	}
	return code, true
}

// unauthorizedKind reports whether any of the error kinds in info has
// HTTP status 401.
func unauthorizedKind(info json.RawMessage) bool {
	var kinds map[string]struct {
		HTTPStatusCode *int `json:"httpStatusCode"`
	}
	if json.Unmarshal(info, &kinds) != nil {
		return false
	}
	for _, kind := range kinds {
		if kind.HTTPStatusCode != nil && *kind.HTTPStatusCode == 401 {
			return true
		}
	}
	return false
}

// reportLogin tells the sink the login is gone, once per turn.
func (s *loopState) reportLogin(t *turnState) {
	if t != nil {
		if t.loginReported {
			return
		}
		t.loginReported = true
	}
	s.a.cfg.HubLogin.Refused(s.a.hubLogin)
	s.sink().LoginRequired(s.a.loginHint())
}
