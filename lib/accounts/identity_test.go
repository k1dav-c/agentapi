package accounts_test

import (
	"encoding/base64"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/agentstate"
)

// codexAuth is an auth.json with a made-up, unsigned ID token.
func codexAuth(workspace, user, email string) string {
	claims := `{"email":"` + email + `","https://api.openai.com/auth":{"chatgpt_account_id":"` + workspace + `","chatgpt_user_id":"` + user + `","chatgpt_plan_type":"team"}}`
	token := "e30." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".sig"
	return `{"auth_mode":"chatgpt","tokens":{"id_token":"` + token + `","account_id":"` + workspace + `"}}`
}

func TestCodexIdentity(t *testing.T) {
	home, root := scratch(t)
	store := accounts.Store{Root: root, Agent: accounts.Codex}
	write(t, filepath.Join(home, ".codex", "auth.json"), codexAuth("ws", "user-1", "one@example.com"))
	for name, auth := range map[string]string{
		"apikey": `{"OPENAI_API_KEY":"x"}`,
		"broken": `{"tokens":{"id_token":"a.%.c","account_id":"ws"}}`,
		"other":  codexAuth("ws", "user-2", "two@example.com"),
		"same":   codexAuth("ws", "user-1", "one@example.com"),
	} {
		dir, _, err := store.Add(name)
		require.NoError(t, err)
		write(t, filepath.Join(dir, "auth.json"), auth)
	}
	_, _, err := store.Add("unsigned")
	require.NoError(t, err)

	list, err := store.List()
	require.NoError(t, err)
	byName := map[string]accounts.Account{}
	for _, a := range list {
		byName[a.Name] = a
	}
	assert.Equal(t, &agentstate.AccountIdentity{
		ID: agentstate.AccountID("codex", "ws", "user-1"), Agent: "codex", Name: "default",
		Label: "one@example.com", Email: "one@example.com", Plan: "team",
	}, byName["default"].Identity)
	assert.Equal(t, byName["default"].ID(), byName["same"].ID())
	assert.NotEqual(t, byName["default"].ID(), byName["other"].ID(), "another user of the workspace")
	for _, name := range []string{"apikey", "broken", "unsigned"} {
		assert.Nil(t, byName[name].Identity, name)
		assert.Empty(t, byName[name].ID(), name)
	}
	assert.True(t, byName["apikey"].SignedIn)
}

func TestClaudeIdentity(t *testing.T) {
	home, root := scratch(t)
	store := accounts.Store{Root: root, Agent: accounts.Claude}
	write(t, filepath.Join(home, ".claude", ".credentials.json"), "{}")
	write(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":{"accountUuid":"u","organizationUuid":"o","emailAddress":"dev@example.com","organizationName":"Example"}}`)
	list, err := store.List()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, &agentstate.AccountIdentity{
		ID: agentstate.AccountID("claude", "u", "o"), Agent: "claude", Name: "default",
		Label: "dev@example.com", Email: "dev@example.com", Organization: "Example",
	}, list[0].Identity)
}

func TestTitle(t *testing.T) {
	as := func(name, label string) accounts.Account {
		return accounts.Account{Name: name, Identity: &agentstate.AccountIdentity{Label: label}}
	}
	list := []accounts.Account{as("default", "a@example.com"), as("work", "b@example.com"), as("account-2", "c@example.com"), as("account-3", "a@example.com"), {Name: "account-4"}}
	for name, want := range map[string]string{
		"default": "default", "work": "work", "account-2": "c@example.com",
		"account-3": "a@example.com (account-3)", "account-4": "account-4", "gone": "gone",
	} {
		assert.Equal(t, want, accounts.Title(list, name))
	}
}
