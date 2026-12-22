package httpapi_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/agentstate"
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

// DefaultDirOrFail is the default account's directory.
func (s storeAccounts) DefaultDirOrFail(t *testing.T) string {
	t.Helper()
	dir, err := s.DefaultDir()
	require.NoError(t, err)
	return dir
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
	assert.Equal(t, []native.AccountOption{{Name: "default", Title: "default", SignedIn: true}, {Name: "work", Title: "work", SignedIn: true}}, got.Body.Options.Accounts)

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

func TestAccounts_CreateAddsAnAccountSettingsList(t *testing.T) {
	acc := scratchAccounts(t)
	require.NoError(t, os.WriteFile(filepath.Join(acc.DefaultDirOrFail(t), "settings.json"), []byte("{}"), 0o600))
	n := newNativeServerConfig(t, configurableAdapter, func(config *httpapi.ServerConfig) { config.Native.Accounts = acc })

	var created httpapi.CreateAccountResponse
	require.Equal(t, http.StatusCreated, n.do(http.MethodPost, "/accounts", map[string]any{"name": "side.project_2"}, &created.Body))
	dir := acc.Dir("side.project_2")
	assert.Equal(t, native.AccountOption{Name: "side.project_2", Title: "side.project_2"}, created.Body.Account, "not signed in")
	assert.Equal(t, dir, created.Body.Dir)
	assert.Equal(t, "CLAUDE_CONFIG_DIR="+dir+" claude auth login", created.Body.LoginCommand)
	assert.Contains(t, created.Body.Shared, "projects")
	assert.Contains(t, created.Body.Shared, "settings.json")
	assert.Empty(t, created.Body.Kept)
	assert.Empty(t, created.Body.Failed)
	assert.DirExists(t, dir)

	// The agent didn't switch, and GET /settings lists it from now on.
	assert.Len(t, n.factory.Adapters(), 1)
	var got httpapi.SettingsResponse
	require.Equal(t, http.StatusOK, n.do(http.MethodGet, "/settings", nil, &got.Body))
	assert.Equal(t, "default", got.Body.Settings.Account)
	assert.Equal(t, []native.AccountOption{
		{Name: "default", Title: "default", SignedIn: true},
		{Name: "side.project_2", Title: "side.project_2"},
		{Name: "work", Title: "work", SignedIn: true},
	}, got.Body.Options.Accounts)

	// Once more, or default: it exists.
	assert.Equal(t, http.StatusConflict, n.do(http.MethodPost, "/accounts", map[string]any{"name": "side.project_2"}, nil))
	assert.Equal(t, http.StatusConflict, n.do(http.MethodPost, "/accounts", map[string]any{"name": "work"}, nil))
	assert.Equal(t, http.StatusConflict, n.do(http.MethodPost, "/accounts", map[string]any{"name": "default"}, nil))

	// It can be switched to.
	require.Equal(t, http.StatusOK, n.do(http.MethodPut, "/settings", map[string]any{"account": "side.project_2"}, &got.Body))
	assert.Equal(t, "side.project_2", got.Body.Settings.Account)
}

func TestAccounts_CreateRefusesNamesOutsideTheAccounts(t *testing.T) {
	acc := scratchAccounts(t)
	n := newNativeServerConfig(t, configurableAdapter, func(config *httpapi.ServerConfig) { config.Native.Accounts = acc })
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	for _, name := range []string{
		".", "..", "../x", "../../../.ssh", "..%2f..%2fx", "a/b", "/tmp/x", `..\x`, ".claude", "-rf", "a b",
		"x\x00y", "work/../../x", "~", "ä", strings.Repeat("a", 65),
	} {
		assert.Equal(t, http.StatusBadRequest, n.do(http.MethodPost, "/accounts", map[string]any{"name": name}, nil), "%q", name)
	}
	// A name of another type doesn't fit the schema.
	assert.Equal(t, http.StatusUnprocessableEntity, n.do(http.MethodPost, "/accounts", map[string]any{"name": 7}, nil))

	// Nothing besides work, in the accounts or around them.
	entries, err := os.ReadDir(filepath.Join(acc.Root, "claude"))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "work", entries[0].Name())
	entries, err = os.ReadDir(home)
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.ElementsMatch(t, []string{".agentapi", ".claude"}, names)
}

func TestAccounts_CreatePicksAName(t *testing.T) {
	acc := scratchAccounts(t)
	n := newNativeServerConfig(t, configurableAdapter, func(config *httpapi.ServerConfig) { config.Native.Accounts = acc })
	var created httpapi.CreateAccountResponse
	require.Equal(t, http.StatusCreated, n.do(http.MethodPost, "/accounts", map[string]any{}, &created.Body))
	assert.Equal(t, native.AccountOption{Name: "account-2", Title: "account-2"}, created.Body.Account)

	// Nobody signed it in: it is offered again.
	require.Equal(t, http.StatusCreated, n.do(http.MethodPost, "/accounts", map[string]any{}, &created.Body))
	assert.Equal(t, "account-2", created.Body.Account.Name)

	// Signed in, it is called by its login, and the next is another.
	require.NoError(t, os.WriteFile(filepath.Join(acc.Dir("account-2"), ".credentials.json"), []byte("{}"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(acc.Dir("account-2"), ".claude.json"), []byte(`{"oauthAccount":{"accountUuid":"u","emailAddress":"dev@example.com"}}`), 0o600))
	require.Equal(t, http.StatusCreated, n.do(http.MethodPost, "/accounts", map[string]any{}, &created.Body))
	assert.Equal(t, "account-3", created.Body.Account.Name)
	var got httpapi.SettingsResponse
	require.Equal(t, http.StatusOK, n.do(http.MethodGet, "/settings", nil, &got.Body))
	require.Len(t, got.Body.Options.Accounts, 4)
	assert.Equal(t, "account-2", got.Body.Options.Accounts[1].Name)
	assert.Equal(t, "dev@example.com", got.Body.Options.Accounts[1].Title)
}

func TestAccounts_CreateWithoutAccounts(t *testing.T) {
	n := newNativeServer(t, configurableAdapter)
	assert.Equal(t, http.StatusBadRequest, n.do(http.MethodPost, "/accounts", map[string]any{"name": "work"}, nil))
}

func TestAccounts_CreateNeedsTheToken(t *testing.T) {
	acc := scratchAccounts(t)
	n := startNativeServerConfig(t, configurableAdapter, func(config *httpapi.ServerConfig) {
		config.Native.Accounts = acc
		config.APIToken = "secret"
	})
	req, err := http.NewRequest(http.MethodPost, n.url+"/accounts", strings.NewReader(`{"name":"other"}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.NoDirExists(t, acc.Dir("other"))
}

func TestAccounts_SwitchToANewAccountWaitsForItsLoginAndBack(t *testing.T) {
	acc := scratchAccounts(t)
	n := newNativeServerConfig(t, func(a *nativetest.Adapter) {
		configurableAdapter(a)
		// An agent on an account without credentials finds no login.
		if a.Account != nil && a.Account.Name == "new" {
			a.StartErr = &native.LoginRequiredError{Login: agentstate.LoginRequired{Agent: "Claude Code", Message: "Claude Code is not logged in.", Command: "claude auth login"}}
		}
	}, func(config *httpapi.ServerConfig) { config.Native.Accounts = acc })
	require.Equal(t, http.StatusCreated, n.do(http.MethodPost, "/accounts", map[string]any{"name": "new"}, nil))

	var got httpapi.SettingsResponse
	require.Equal(t, http.StatusOK, n.do(http.MethodPut, "/settings", map[string]any{"account": "new"}, &got.Body))
	assert.Equal(t, "new", got.Body.Settings.Account)
	assert.Empty(t, got.Body.Options.Models, "the agent that knows them waits")
	assert.Equal(t, []native.AccountOption{{Name: "default", Title: "default", SignedIn: true}, {Name: "new", Title: "new"}, {Name: "work", Title: "work", SignedIn: true}}, got.Body.Options.Accounts)

	var status convstate.StatusChangeBody
	n.do(http.MethodGet, "/status", nil, &status)
	require.NotNil(t, status.LoginRequired)
	require.NotNil(t, status.Settings)
	assert.Equal(t, "new", status.Settings.Account, "as the PUT answered")

	// While it waits, the menu reads the accounts, and only the account
	// changes.
	got = httpapi.SettingsResponse{}
	require.Equal(t, http.StatusOK, n.do(http.MethodGet, "/settings", nil, &got.Body))
	assert.Len(t, got.Body.Options.Accounts, 3)
	assert.Equal(t, http.StatusConflict, n.do(http.MethodPut, "/settings", map[string]any{"model": "fast"}, nil))

	// Back to default, without signing new in.
	require.Equal(t, http.StatusOK, n.do(http.MethodPut, "/settings", map[string]any{"account": "default"}, &got.Body))
	assert.Equal(t, "default", got.Body.Settings.Account)
	assert.NotEmpty(t, got.Body.Options.Models, "the agent runs")
	assert.Equal(t, "default", n.factory.Last().Account.Name)
	status = convstate.StatusChangeBody{}
	n.do(http.MethodGet, "/status", nil, &status)
	assert.Nil(t, status.LoginRequired)
	assert.Equal(t, "default", status.Settings.Account)
}
