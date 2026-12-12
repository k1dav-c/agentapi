package httpapi_test

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/httpapi"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/nativetest"
	"github.com/coder/agentapi/lib/provider"
)

// providerSource is a provider source with the provider kimi.
func providerSource(t *testing.T) *provider.Source {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(configPath, []byte("providers:\n  - {id: kimi, name: Kimi, base_url: https://gw.example.com/v1, api_key: sk-1, models: [Kimi-K3]}\n"), 0o600))
	return provider.NewSource(configPath, nil)
}

// An agent the conversation replaced by itself after the CLI was updated
// (here, the recovery after a failed switch of providers) runs the new CLI:
// the update is done without restarting the agent a second time.
func TestAgentUpdate_AfterANativeRelaunchRestartsOnce(t *testing.T) {
	t.Parallel()
	cli := &fakeCLI{version: "2.1.300", next: "2.1.302"}
	block := make(chan struct{})
	var blockOnce atomic.Bool
	t.Cleanup(func() {
		if blockOnce.CompareAndSwap(false, true) {
			close(block)
		}
	})
	var blocking atomic.Bool
	factory := &nativetest.Factory{Providers: true, Configure: func(a *nativetest.Adapter) {
		configurableAdapter(a)
		if blocking.Load() {
			a.StartBlock = block
		}
	}}
	n := newNativeServerConfig(t, nil, func(config *httpapi.ServerConfig) {
		config.Native.Factory = factory.New
		config.Native.Providers = providerSource(t)
		config.Update.Allowed = true
		config.Native.AgentCLI = cli.config()
	})
	n.factory = factory
	u := &agentUpdateServer{nativeServer: n, cli: cli}
	require.Eventually(t, func() bool { return u.agentCLI().Version == cli.version }, 5*time.Second, 5*time.Millisecond)
	first := factory.Last()
	first.Sink().SessionRef("session-1")
	u.busy()

	code, _, _ := u.post("")
	require.Equal(t, http.StatusAccepted, code)
	u.awaitState(instanceapi.AgentUpdateStateWaiting)

	// A switch whose result is unknown while a turn runs: the conversation
	// starts the agent again on its previous provider once the turn ends.
	previous := agentstate.Settings{Provider: provider.Default, Model: "fast"}
	first.Relaunch = &native.RelaunchError{Recovery: &previous, Cause: native.Unconfirmed(errors.New("the control answer was lost"))}
	assert.NotEqual(t, http.StatusOK, n.do(http.MethodPut, "/settings", map[string]any{"provider": "kimi"}, nil))
	blocking.Store(true)
	u.idle()
	require.Eventually(t, func() bool { return len(factory.Adapters()) >= 2 }, 5*time.Second, 5*time.Millisecond, "the recovery starts a new agent")
	assert.Never(t, func() bool { return len(factory.Adapters()) > 2 }, 1500*time.Millisecond, 10*time.Millisecond,
		"the update waits for the recovery rather than restarting the agent as well")
	blockOnce.Store(true)
	close(block)

	assert.Equal(t, "2.1.302", u.awaitState(instanceapi.AgentUpdateStateDone).To)
	assert.Len(t, factory.Adapters(), 2, "the agent restarted once")
}

// A second PUT /settings while a switch of providers starts a new agent
// isn't held up by it until the restart ends: it answers within its own
// time.
func TestNative_SettingsDuringAProviderRelaunch(t *testing.T) {
	block := make(chan struct{})
	var released atomic.Bool
	release := func() {
		if released.CompareAndSwap(false, true) {
			close(block)
		}
	}
	t.Cleanup(release)
	var blocking atomic.Bool
	factory := &nativetest.Factory{Providers: true, Configure: func(a *nativetest.Adapter) {
		configurableAdapter(a)
		a.Relaunch = &native.RelaunchError{Carry: true}
		if blocking.Load() {
			a.StartBlock = block
		}
	}}
	n := newNativeServerConfig(t, nil, func(config *httpapi.ServerConfig) {
		config.Native.Factory = factory.New
		config.Native.Providers = providerSource(t)
	})
	blocking.Store(true)
	switched := make(chan int, 1)
	go func() { switched <- n.do(http.MethodPut, "/settings", map[string]any{"provider": "kimi"}, nil) }()
	require.Eventually(t, func() bool { return len(factory.Adapters()) == 2 }, 5*time.Second, 5*time.Millisecond)

	second := make(chan int, 1)
	go func() { second <- n.do(http.MethodPut, "/settings", map[string]any{"effort": "high"}, nil) }()
	select {
	case code := <-second:
		assert.Equal(t, http.StatusConflict, code, "the agent restarts")
	case <-time.After(3 * time.Second):
		release()
		<-second
		t.Fatal("the second PUT /settings waited for the switch of providers")
	}
	release()
	assert.Equal(t, http.StatusOK, <-switched)
}
