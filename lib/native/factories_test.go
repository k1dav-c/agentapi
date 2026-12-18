package native_test

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agy"
	"github.com/coder/agentapi/lib/native/claude"
	"github.com/coder/agentapi/lib/native/codex"
	"github.com/coder/agentapi/lib/native/demo"
	"github.com/coder/agentapi/lib/native/pi"
	"github.com/coder/agentapi/lib/native/procutil"
	"github.com/coder/agentapi/lib/provider"
	"github.com/coder/agentapi/lib/providerproxy"
)

// factoryBudget is the longest a factory may take: the conversation calls
// it with Conversation.mu held (see native.Factory).
const factoryBudget = 50 * time.Millisecond

// factoryHooks are what a factory could reach beyond building the adapter:
// starting a process, the login check, the quota read and the provider
// proxy. While armed (during a Factory call), each call fails the test.
// The adapters get their Sink, their only way back into the conversation,
// in Start, so an adapter's factory can reach it only through these.
type factoryHooks struct {
	t     *testing.T
	armed atomic.Bool
}

func (h *factoryHooks) called(name string) {
	if h.armed.Load() {
		h.t.Errorf("the factory called %s; that belongs in the adapter's Start", name)
	}
}

func (h *factoryHooks) start(procutil.Command) (procutil.Process, error) {
	h.called("StartProcess")
	return nil, errors.New("this test starts no process")
}

func (h *factoryHooks) authStatus(context.Context, procutil.Command) ([]byte, error) {
	h.called("AuthStatus")
	return nil, errors.New("this test runs no auth status")
}

func (h *factoryHooks) quota(context.Context) (string, error) {
	h.called("Quota")
	return "", errors.New("this test reads no quota")
}

// Endpoint implements native.ProviderProxy.
func (h *factoryHooks) Endpoint(string) (providerproxy.Endpoint, error) {
	h.called("ProviderProxy.Endpoint")
	return providerproxy.Endpoint{}, errors.New("this test has no provider proxy")
}

func TestFactoriesOnlyBuild(t *testing.T) {
	t.Parallel()
	// A program that doesn't exist: building an adapter needs no CLI.
	missing := filepath.Join(t.TempDir(), "no-such-cli")
	logger := slog.New(slog.DiscardHandler)

	// Each factory is built as cmd/server builds it (agents.go), with the
	// hooks it could reach.
	tests := []struct {
		name string
		new  func(t *testing.T, h *factoryHooks) native.Factory
		// noFork: the agent can't fork a session, which its factory says.
		noFork bool
	}{
		{name: "claude", new: func(t *testing.T, h *factoryHooks) native.Factory {
			f, err := claude.NewFactory(claude.Config{
				Program: missing, CWD: t.TempDir(), Logger: logger, ProviderProxy: h,
				StartProcess: h.start, AuthStatus: h.authStatus,
			})
			require.NoError(t, err)
			return f
		}},
		{name: "codex", new: func(t *testing.T, h *factoryHooks) native.Factory {
			f, err := codex.NewFactory(codex.Config{
				Program: missing, CWD: t.TempDir(), Logger: logger, ProviderProxy: h,
				StartProcess: h.start,
			})
			require.NoError(t, err)
			return f
		}},
		{name: "pi", new: func(t *testing.T, h *factoryHooks) native.Factory {
			f, err := pi.NewFactory(pi.Config{
				Program: missing, CWD: t.TempDir(), Logger: logger, StartProcess: h.start,
			})
			require.NoError(t, err)
			return f
		}},
		{name: "agy", noFork: true, new: func(t *testing.T, h *factoryHooks) native.Factory {
			f, err := agy.NewFactory(agy.Config{
				Program: missing, CWD: t.TempDir(), Logger: logger, StartProcess: h.start, Quota: h.quota,
			})
			require.NoError(t, err)
			return f
		}},
		{name: "demo", new: func(*testing.T, *factoryHooks) native.Factory {
			return demo.Factory(demo.Options{})
		}},
	}

	// The resumes the conversation passes: a new session, a resumed one, a
	// fork, and a new one on a provider and an account carrying an earlier
	// conversation (a provider switch).
	resumes := []struct {
		name   string
		resume native.Resume
		fork   bool
	}{
		{name: "new"},
		{name: "resume", resume: native.Resume{Ref: "session-1"}},
		{name: "fork", resume: native.Resume{Ref: "session-1", Fork: true}, fork: true},
		{name: "provider", resume: native.Resume{
			Provider: &native.ProviderRun{Provider: provider.Provider{ID: "gateway", BaseURL: "https://gateway.invalid/v1"}, Model: "m"},
			Account:  &native.AccountRun{Name: "work", Env: []string{"CLAUDE_CONFIG_DIR=/nonexistent"}},
			Carry:    []conv.Message{{Role: conv.RoleUser, Message: "hello"}},
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hooks := &factoryHooks{t: t}
			factory := tt.new(t, hooks)
			for _, r := range resumes {
				t.Run(r.name, func(t *testing.T) {
					// The least of a few runs, so a loaded machine doesn't
					// fail it: one fast run shows the factory doesn't wait.
					best := time.Duration(1<<63 - 1)
					for range 5 {
						hooks.armed.Store(true)
						began := time.Now()
						adapter, err := factory(r.resume)
						took := time.Since(began)
						hooks.armed.Store(false)
						best = min(best, took)
						if r.fork && tt.noFork {
							require.ErrorIs(t, err, native.ErrUnsupported)
							continue
						}
						require.NoError(t, err)
						require.NotNil(t, adapter)
					}
					assert.Less(t, best, factoryBudget, "the factory took %s", best)
				})
			}
		})
	}
}
