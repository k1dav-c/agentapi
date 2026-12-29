package claude

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/nativetest"
	"github.com/coder/agentapi/lib/native/procutil"
)

// Claude Code starts on the hub's login token only when it has no login of
// its own: CLAUDE_CODE_OAUTH_TOKEN would outrank that.
func TestHubLogin(t *testing.T) {
	t.Parallel()
	const variable = "CLAUDE_CODE_OAUTH_TOKEN"
	loggedOut := func(context.Context, procutil.Command) ([]byte, error) { return []byte(`{"loggedIn":false}`), errExit1 }
	source := func(refused bool) *hublogin.Source {
		s := hublogin.NewSource(instanceapi.AgentTypeClaude, nil)
		s.Set([]hublogin.Login{{ID: "1", Name: "Team", Agent: instanceapi.AgentTypeClaude, Token: "tok"}})
		if refused {
			login, _ := s.Take()
			s.Refused(login)
		}
		return s
	}
	start := func(t *testing.T, s *hublogin.Source, status authStatus, account *native.AccountRun) (*procutil.Command, error) {
		t.Helper()
		var spawned *procutil.Command
		a := newTestAdapter(t, Config{
			Env: []string{"PATH=/bin"}, AuthStatus: status, HubLogin: s, StopTimeout: 10 * time.Millisecond,
			StartProcess: func(c procutil.Command) (procutil.Process, error) {
				spawned = &c
				return newFakeProcess(""), nil
			},
		}, "")
		a.account = account
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		err := a.Start(ctx, nativetest.NewSink(t))
		_ = a.Close()
		return spawned, err
	}

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		s := source(false)
		cmd, _ := start(t, s, func(ctx context.Context, c procutil.Command) ([]byte, error) {
			assert.Empty(t, native.EnvValue(c.Env, variable), "asked about its own login")
			return loggedOut(ctx, c)
		}, &native.AccountRun{Name: "default"})
		require.NotNil(t, cmd)
		assert.Equal(t, "tok", native.EnvValue(cmd.Env, variable))
		assert.Equal(t, []string{variable + "=tok"}, s.Env(), "a draft runs on it too")
	})
	t.Run("logged in", func(t *testing.T) {
		t.Parallel()
		s := source(false)
		cmd, _ := start(t, s, loggedIn, nil)
		require.NotNil(t, cmd)
		assert.Empty(t, native.EnvValue(cmd.Env, variable))
		assert.Empty(t, s.Env())
	})
	t.Run("another account waits for its own login", func(t *testing.T) {
		t.Parallel()
		cmd, err := start(t, source(false), loggedOut, &native.AccountRun{Name: "work"})
		assert.Nil(t, cmd)
		var login *native.LoginRequiredError
		require.ErrorAs(t, err, &login)
		assert.Equal(t, loginHint.Message, login.Login.Message)
	})
	t.Run("refused lately", func(t *testing.T) {
		t.Parallel()
		cmd, err := start(t, source(true), loggedOut, nil)
		assert.Nil(t, cmd)
		var login *native.LoginRequiredError
		require.ErrorAs(t, err, &login)
		assert.Contains(t, login.Login.Message, `didn't accept the login token "Team"`)
	})
}
