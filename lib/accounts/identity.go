package accounts

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/coder/agentapi/lib/agentstate"
)

// identity is who the signed-in account in dir is: nil when its files
// don't say (an API key). Its ID is the one the agent's adapter reports
// once it runs on the account. It is the user's: never logged.
func (s Store) identity(dir string, isDefault bool) *agentstate.AccountIdentity {
	switch s.Agent {
	case Claude:
		return claudeIdentity(s.claudeJSON(dir, isDefault))
	case Codex:
		return codexIdentity(filepath.Join(dir, "auth.json"))
	}
	return nil
}

// claudeIdentity is the account noted in the .claude.json at path.
func claudeIdentity(path string) *agentstate.AccountIdentity {
	var state struct {
		OAuthAccount struct {
			AccountUUID      string `json:"accountUuid"`
			OrganizationUUID string `json:"organizationUuid"`
			EmailAddress     string `json:"emailAddress"`
			OrganizationName string `json:"organizationName"`
		} `json:"oauthAccount"`
	}
	if !readJSON(path, &state) || state.OAuthAccount.AccountUUID == "" {
		return nil
	}
	a := state.OAuthAccount
	const agent = string(Claude)
	return agentstate.NewAccountIdentity(agent, agentstate.AccountID(agent, a.AccountUUID, a.OrganizationUUID), a.EmailAddress, a.OrganizationName, "")
}

// codexIdentity is the ChatGPT account the auth.json at path is signed in
// as. It reads the claims of the ID token, which say who signed in, and
// neither checks nor keeps the token.
func codexIdentity(path string) *agentstate.AccountIdentity {
	var auth struct {
		Tokens struct {
			IDToken   string `json:"id_token"`
			AccountID string `json:"account_id"`
		} `json:"tokens"`
	}
	if !readJSON(path, &auth) {
		return nil
	}
	parts := strings.Split(auth.Tokens.IDToken, ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var claims struct {
		Email string `json:"email"`
		Auth  struct {
			AccountID string `json:"chatgpt_account_id"`
			UserID    string `json:"chatgpt_user_id"`
			Plan      string `json:"chatgpt_plan_type"`
		} `json:"https://api.openai.com/auth"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return nil
	}
	workspace := auth.Tokens.AccountID
	if workspace == "" {
		workspace = claims.Auth.AccountID
	}
	if workspace == "" || claims.Auth.UserID == "" {
		return nil
	}
	const agent = string(Codex)
	return agentstate.NewAccountIdentity(agent, agentstate.AccountID(agent, workspace, claims.Auth.UserID), claims.Email, "", claims.Auth.Plan)
}

// readJSON decodes the file at path into v; false when it can't.
func readJSON(path string, v any) bool {
	data, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(data, v) == nil
}
