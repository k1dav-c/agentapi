package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/coder/agentapi/lib/agentstate"
)

// initializeAccount is the account in Claude Code's initialize response:
// who the CLI is signed in as. Its values are the user's: never logged.
type initializeAccount struct {
	Email            string `json:"email"`
	Organization     string `json:"organization"`
	SubscriptionType string `json:"subscriptionType"`
	// APIProvider is firstParty for Anthropic's own API, else bedrock,
	// vertex, ...: no subscription then.
	APIProvider string `json:"apiProvider"`
}

// oauthAccount is the part of .claude.json that names the signed-in
// account by Anthropic's IDs.
type oauthAccount struct {
	AccountUUID      string `json:"accountUuid"`
	OrganizationUUID string `json:"organizationUuid"`
	EmailAddress     string `json:"emailAddress"`
}

// claudeJSONPath is Claude Code's global state file for the environment
// env it runs with: in $CLAUDE_CONFIG_DIR when set, else ~/.claude.json.
// "" when neither is known.
func claudeJSONPath(env []string) string {
	var configDir, home string
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		switch name {
		case "CLAUDE_CONFIG_DIR":
			configDir = value
		case "HOME":
			home = value
		}
	}
	switch {
	case configDir != "":
		return filepath.Join(configDir, ".claude.json")
	case home != "":
		return filepath.Join(home, ".claude.json")
	}
	return ""
}

// readOAuthAccount reads the account noted in the .claude.json of env,
// read-only; false when it has none.
func readOAuthAccount(env []string) (oauthAccount, bool) {
	path := claudeJSONPath(env)
	if path == "" {
		return oauthAccount{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return oauthAccount{}, false
	}
	var state struct {
		OAuthAccount *oauthAccount `json:"oauthAccount"`
	}
	if json.Unmarshal(data, &state) != nil || state.OAuthAccount == nil || state.OAuthAccount.AccountUUID == "" {
		return oauthAccount{}, false
	}
	return *state.OAuthAccount, true
}

// accountIdentity is the subscription account Claude Code runs on, from its
// initialize response's account and the .claude.json of env: nil without
// one (an API key, Bedrock, Vertex, a model provider). Its ID hashes the
// account's and organization's UUIDs of .claude.json when that file names
// the same email address, else the email address and organization.
func accountIdentity(account *initializeAccount, env []string) *agentstate.AccountIdentity {
	if account == nil || account.Email == "" || (account.APIProvider != "" && account.APIProvider != "firstParty") {
		return nil
	}
	const agent = "claude"
	id := agentstate.AccountID(agent, "email", strings.ToLower(account.Email), account.Organization)
	if oauth, ok := readOAuthAccount(env); ok && strings.EqualFold(oauth.EmailAddress, account.Email) {
		id = agentstate.AccountID(agent, oauth.AccountUUID, oauth.OrganizationUUID)
	}
	return agentstate.NewAccountIdentity(agent, id, account.Email, account.Organization, account.SubscriptionType)
}
