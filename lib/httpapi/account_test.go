package httpapi_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/httpapi"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/nativetest"
)

// storeAccounts are the accounts of a lib/accounts store, as the server's
// are.
type storeAccounts struct{ accounts.Store }

func (s storeAccounts) Env(name string) ([]string, error) {
	env, _, err := s.Store.Env(name)
	return env, err
}

// scratchAccounts gives the test its own home with Claude Code's default
// directory signed in and a second account, work, signed in too.
func scratchAccounts(t *testing.T) storeAccounts {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	store := accounts.Store{Root: filepath.Join(home, ".agentapi", "accounts"), Agent: accounts.Claude}
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte("{}"), 0o600))
	dir, _, err := store.Add("work")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte("{}"), 0o600))
	return storeAccounts{store}
}

func TestNative_SettingsAccountRelaunchAndRestore(t *testing.T) {
	acc := scratchAccounts(t)
	path := filepath.Join(t.TempDir(), "state.db")
	withAccounts := func(config *httpapi.ServerConfig) { config.Native.Accounts = acc }
	configure := func(a *nativetest.Adapter) {
		configurableAdapter(a)
		a.AutoStartTurn = true
	}
	n, srv, db, err := persistentServerConfig(t, path, "/work", configure, withAccounts)
	require.NoError(t, err)

	var got httpapi.SettingsResponse
	require.Equal(t, http.StatusOK, n.do(http.MethodGet, "/settings", nil, &got.Body))
	assert.Equal(t, "default", got.Body.Settings.Account)
	assert.Equal(t, []native.AccountOption{{Name: "default", SignedIn: true}, {Name: "work", SignedIn: true}}, got.Body.Options.Accounts)

	code, _ := n.send("remember 7", "")
	require.Equal(t, http.StatusOK, code)
	a := n.factory.Last()
	require.Eventually(t, func() bool { return len(a.Turns()) == 1 }, 5*time.Second, 5*time.Millisecond)
	a.Sink().TurnCompleted(native.TurnResult{})
	require.Eventually(t, func() bool {
		var status convstate.StatusChangeBody
		n.do(http.MethodGet, "/status", nil, &status)
		return status.Status == "stable"
	}, 5*time.Second, 5*time.Millisecond)

	require.Equal(t, http.StatusOK, n.do(http.MethodPut, "/settings", map[string]any{"account": "work"}, &got.Body))
	assert.Equal(t, "work", got.Body.Settings.Account)
	require.Len(t, n.factory.Adapters(), 2)
	next := n.factory.Last()
	require.NotNil(t, next.Account)
	// The agent process gets the account's directory.
	assert.Equal(t, []string{"CLAUDE_CONFIG_DIR=" + acc.Dir("work")}, next.Account.Env)
	assert.Equal(t, "session-1", next.ResumeRef, "the same session")
	assert.Equal(t, http.StatusBadRequest, n.do(http.MethodPut, "/settings", map[string]any{"account": "nope"}, nil))

	// A usage limit on work is remembered across the restart too.
	resets := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	code, _ = n.send("go on", "")
	require.Equal(t, http.StatusOK, code)
	require.Eventually(t, func() bool { return len(next.Turns()) == 1 }, 5*time.Second, 5*time.Millisecond)
	next.Sink().TurnCompleted(native.TurnResult{StopReason: native.StopReasonLimited, Error: "limit", ResetsAt: &resets})
	require.Eventually(t, func() bool {
		n.do(http.MethodGet, "/settings", nil, &got.Body)
		return got.Body.Options.Accounts[1].LimitedUntil != nil
	}, 5*time.Second, 5*time.Millisecond)
	stop(t, srv, db)

	n, srv, db, err = persistentServerConfig(t, path, "/work", configure, withAccounts)
	require.NoError(t, err)
	defer stop(t, srv, db)
	first := n.factory.Last()
	require.NotNil(t, first.Account)
	assert.Equal(t, "work", first.Account.Name, "the account chosen before the restart")
	require.Equal(t, http.StatusOK, n.do(http.MethodGet, "/settings", nil, &got.Body))
	assert.Equal(t, "work", got.Body.Settings.Account)
	require.NotNil(t, got.Body.Options.Accounts[1].LimitedUntil)
	assert.True(t, resets.Equal(*got.Body.Options.Accounts[1].LimitedUntil))
}

func TestNative_AccountAutoSwitchContinuesTheTurn(t *testing.T) {
	acc := scratchAccounts(t)
	n := newNativeServerConfig(t, func(a *nativetest.Adapter) {
		configurableAdapter(a)
		a.Ref = "session-1"
	}, func(config *httpapi.ServerConfig) {
		config.Native.Accounts = acc
		config.Native.AccountAutoSwitch = true
	})
	code, _ := n.send("work hard", "")
	require.Equal(t, http.StatusOK, code)
	a := n.factory.Last()
	require.Eventually(t, func() bool { return len(a.Turns()) == 1 }, 5*time.Second, 5*time.Millisecond)
	a.Sink().TurnCompleted(native.TurnResult{StopReason: native.StopReasonLimited, Error: "You've hit your limit"})

	// The agent starts on work and is asked to go on, by itself.
	require.Eventually(t, func() bool {
		next := n.factory.Last()
		return next != a && len(next.Turns()) == 1
	}, 10*time.Second, 5*time.Millisecond)
	next := n.factory.Last()
	assert.Equal(t, "work", next.Account.Name)
	assert.Equal(t, "session-1", next.ResumeRef)
	assert.Equal(t, native.ContinuePrompt, next.Turns()[0].Text)
}
