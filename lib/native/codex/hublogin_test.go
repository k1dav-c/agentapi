package codex

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/procutil"
)

// Codex starts on the hub's login token only when codex login status says
// it has no login of its own.
func TestHubLogin(t *testing.T) {
	const variable = "CODEX_ACCESS_TOKEN"
	newSource := func() *hublogin.Source {
		s := hublogin.NewSource(instanceapi.AgentTypeCodex, nil)
		s.Set([]hublogin.Login{{ID: "1", Name: "Team", Agent: instanceapi.AgentTypeCodex, Token: "at-tok"}})
		return s
	}
	// with runs app-server with source, and codex login status answering
	// stderr and err; env gets app-server's environment.
	with := func(source *hublogin.Source, stderr string, err error, env *[]string) harnessOption {
		return func(cfg *Config) {
			start := cfg.StartProcess
			cfg.HubLogin = source
			cfg.LoginStatus = func(_ context.Context, c procutil.Command) ([]byte, []byte, error) {
				assert.Equal(t, []string{"login", "status"}, c.Args)
				assert.Empty(t, native.EnvValue(c.Env, variable), "asked about its own login")
				return nil, []byte(stderr), err
			}
			cfg.StartProcess = func(c procutil.Command) (procutil.Process, error) {
				*env = c.Env
				return start(c)
			}
		}
	}
	exit1 := errors.New("exit status 1")

	for name, tc := range map[string]struct {
		stderr string
		err    error
		want   string
	}{
		"not logged in": {"WARNING: something\nNot logged in\n", exit1, "at-tok"},
		"logged in":     {"Logged in using ChatGPT\n", nil, ""},
		"unclear":       {"Error checking login status: ...\n", exit1, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var env []string
			source := newSource()
			h := newHarness(t, "", nil, with(source, tc.stderr, tc.err, &env))
			h.handshakeAccount(`"result":{"account":{"type":"chatgpt","email":null,"planType":"plus"},"requiresOpenaiAuth":true}`)
			h.expectSent("thread/start")
			assert.Equal(t, tc.want, native.EnvValue(env, variable))
			assert.Equal(t, tc.want != "", len(source.Env()) > 0)
		})
	}

	t.Run("refused", func(t *testing.T) {
		var env []string
		source := newSource()
		h := newHarness(t, "", nil, with(source, "Not logged in", exit1, &env))
		h.handshakeAccount(`"result":{"account":null,"requiresOpenaiAuth":true}`)
		h.settle()
		var login *native.LoginRequiredError
		require.ErrorAs(t, h.err("start"), &login)
		assert.Contains(t, login.Login.Message, `didn't accept the login token "Team"`)
		assert.Equal(t, loginHint.Command, login.Login.Command)
		again, refused := source.Take()
		assert.Nil(t, again, "not tried again right away")
		assert.NotNil(t, refused)
	})
}
