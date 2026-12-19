package claude

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native/nativetest"
	"github.com/coder/agentapi/lib/native/procutil"
)

// writeClaudeJSON writes a .claude.json naming a made-up account into dir.
func writeClaudeJSON(t *testing.T, dir, email string) {
	t.Helper()
	data := `{"theme":"dark","oauthAccount":{"accountUuid":"00000000-0000-4000-8000-00000000000a","organizationUuid":"00000000-0000-4000-8000-00000000000b",` +
		`"emailAddress":"` + email + `","organizationName":"Example Org"}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(data), 0o600))
}

func TestAccountIdentity(t *testing.T) {
	t.Parallel()
	account := &initializeAccount{Email: "Dev@Example.com", Organization: "Example Org", SubscriptionType: "max", APIProvider: "firstParty"}
	byEmail := agentstate.AccountID("claude", "email", "dev@example.com", "Example Org")
	byUUID := agentstate.AccountID("claude", "00000000-0000-4000-8000-00000000000a", "00000000-0000-4000-8000-00000000000b")

	t.Run("without a .claude.json, by the email address", func(t *testing.T) {
		t.Parallel()
		got := accountIdentity(account, []string{"HOME=" + t.TempDir()})
		require.NotNil(t, got)
		assert.Equal(t, &agentstate.AccountIdentity{ID: byEmail, Agent: "claude", Label: "Dev@Example.com", Email: "Dev@Example.com", Organization: "Example Org", Plan: "max"}, got)
		assert.Len(t, got.ID, 32)
	})
	t.Run("the account's UUIDs from ~/.claude.json", func(t *testing.T) {
		t.Parallel()
		home := t.TempDir()
		writeClaudeJSON(t, home, "dev@example.com")
		assert.Equal(t, byUUID, accountIdentity(account, []string{"HOME=" + home}).ID)
	})
	t.Run("CLAUDE_CONFIG_DIR's .claude.json", func(t *testing.T) {
		t.Parallel()
		home, dir := t.TempDir(), t.TempDir()
		writeClaudeJSON(t, dir, "dev@example.com")
		assert.Equal(t, byUUID, accountIdentity(account, []string{"HOME=" + home, "CLAUDE_CONFIG_DIR=" + dir}).ID)
		assert.Equal(t, byEmail, accountIdentity(account, []string{"HOME=" + dir, "CLAUDE_CONFIG_DIR=" + home}).ID, "not the home's")
	})
	t.Run("a .claude.json of another account", func(t *testing.T) {
		t.Parallel()
		home := t.TempDir()
		writeClaudeJSON(t, home, "other@example.com")
		assert.Equal(t, byEmail, accountIdentity(account, []string{"HOME=" + home}).ID)
	})
	t.Run("no subscription", func(t *testing.T) {
		t.Parallel()
		assert.Nil(t, accountIdentity(nil, nil))
		assert.Nil(t, accountIdentity(&initializeAccount{APIProvider: "firstParty"}, nil), "an API key")
		assert.Nil(t, accountIdentity(&initializeAccount{Email: "dev@example.com", APIProvider: "bedrock"}, nil))
	})
}

func TestRateLimitsNameTheAccount(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeClaudeJSON(t, dir, "dev@example.com")
	proc := newFakeProcess("")
	proc.subscriptionUsage = getUsage
	cfg := Config{
		StartProcess: func(procutil.Command) (procutil.Process, error) { return proc, nil },
		AuthStatus:   loggedIn,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		// The test's environment, not the process's.
		Env: []string{"CLAUDE_CONFIG_DIR=" + dir},
	}
	a := newTestAdapter(t, cfg, "")
	sink := nativetest.NewSink(t)
	errCh := make(chan error, 1)
	go func() { errCh <- a.Start(context.Background(), sink) }()
	init := proc.waitWritten(t, 0)
	proc.answer(t, init, `{"claude_code_version":"2.1.302","account":{"email":"dev@example.com","organization":"Example Org","subscriptionType":"max","apiProvider":"firstParty"}}`)
	require.NoError(t, <-errCh)
	t.Cleanup(func() { _ = a.Close() })
	require.Eventually(t, func() bool { return len(sink.State().Usage) == 1 }, 5*time.Second, time.Millisecond)
	account := sink.State().Usage[0].Account
	require.NotNil(t, account)
	assert.Equal(t, agentstate.AccountID("claude", "00000000-0000-4000-8000-00000000000a", "00000000-0000-4000-8000-00000000000b"), account.ID)
	assert.Equal(t, "dev@example.com", account.Label)
	assert.Equal(t, "max", account.Plan)
}

func TestNoAccountWithoutRateLimits(t *testing.T) {
	t.Parallel()
	proc := newFakeProcess("")
	proc.subscriptionUsage = `{"rate_limits_available":false,"rate_limits":null}`
	proc.contextUsage = `{"totalTokens":10,"maxTokens":100}`
	a, sink := started(t, Config{}, proc)
	a.mu.Lock()
	a.identity = agentstate.NewAccountIdentity("claude", "x", "dev@example.com", "", "")
	a.mu.Unlock()
	a.readContextUsage()
	proc.barrier(t)
	require.NotEmpty(t, sink.State().Usage)
	assert.Nil(t, sink.State().Usage[len(sink.State().Usage)-1].Account, "no rate limits, no account to show them for")
}
