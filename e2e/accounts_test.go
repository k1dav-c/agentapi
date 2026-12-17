//go:build unix

package main_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// accountSettings is what the test reads of GET and PUT /settings.
type accountSettings struct {
	Settings struct {
		Account string `json:"account"`
	} `json:"settings"`
	Options struct {
		Accounts []struct {
			Name     string `json:"name"`
			SignedIn bool   `json:"signed_in"`
		} `json:"accounts"`
	} `json:"options"`
}

func (s *nativeServer) accountSettings(ctx context.Context, method, body string) accountSettings {
	s.t.Helper()
	code, data := s.do(ctx, method, "/settings", body)
	require.Equal(s.t, http.StatusOK, code, "%s /settings: %s", method, data)
	var got accountSettings
	require.NoError(s.t, json.Unmarshal(data, &got))
	return got
}

// Claude Code moves to another account of agentapi account in the same
// conversation: it runs with the account's CLAUDE_CONFIG_DIR, its session
// log lands in the default directory, and it stays on the account after
// AgentAPI restarts.
func TestNativeClaudeAccounts(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*testTimeout)
	defer cancel()

	s := startNative(ctx, t)
	s.waitStable(ctx, "")
	home := filepath.Join(s.tmp, "home")
	add := exec.CommandContext(ctx, s.binary, "account", "add", "claude", "work", "--config", filepath.Join(s.tmp, "config.yaml"))
	add.Env = append(cleanEnv(), "HOME="+home)
	out, err := add.CombinedOutput()
	require.NoError(t, err, "%s", out)
	dir := filepath.Join(s.tmp, "accounts", "claude", "work")
	assert.Contains(t, string(out), "CLAUDE_CONFIG_DIR="+dir+" claude auth login")
	// What signing in would leave.
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte("{}"), 0o600))

	got := s.accountSettings(ctx, http.MethodGet, "")
	assert.Equal(t, "default", got.Settings.Account)
	require.Len(t, got.Options.Accounts, 2)
	assert.Equal(t, "work", got.Options.Accounts[1].Name)
	assert.True(t, got.Options.Accounts[1].SignedIn)

	s.post(ctx, "/message", `{"content":"one","type":"user"}`)
	s.waitMessages(ctx, []string{"one", "Echo: one"})
	session := s.sessionID(ctx)

	got = s.accountSettings(ctx, http.MethodPut, `{"account":"work"}`)
	assert.Equal(t, "work", got.Settings.Account)
	s.post(ctx, "/message", `{"content":"two","type":"user"}`)
	s.waitMessages(ctx, []string{"one", "Echo: one", "two", "Echo: two [account work]"})
	assert.Equal(t, session, s.sessionID(ctx), "the same session")
	logs, err := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", session+".jsonl"))
	require.NoError(t, err)
	require.Len(t, logs, 1, "the account's log is in the default directory")
	data, err := os.ReadFile(logs[0])
	require.NoError(t, err)
	assert.Contains(t, string(data), "Echo: two [account work]")

	s.stop()
	s.startAgain()
	s.waitStable(ctx, "")
	assert.Equal(t, "work", s.accountSettings(ctx, http.MethodGet, "").Settings.Account)
	s.post(ctx, "/message", `{"content":"three","type":"user"}`)
	s.waitMessages(ctx, []string{"one", "Echo: one", "two", "Echo: two [account work]", "three", "Echo: three [account work]"})
}
