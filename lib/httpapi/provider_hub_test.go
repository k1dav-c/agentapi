package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/httpapi"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/native/nativetest"
	"github.com/coder/agentapi/lib/provider"
	"github.com/coder/agentapi/lib/webhook"
)

// fakeProviderHub is a hub that answers provider syncs signed with secret
// with providers, takes any other event, and counts the syncs.
func fakeProviderHub(t *testing.T, secret string, providers []provider.Provider) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var syncs atomic.Int32
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != provider.SyncPath {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		syncs.Add(1)
		body, _ := io.ReadAll(r.Body)
		var request provider.SyncRequest
		if json.Unmarshal(body, &request) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		sealed, err := provider.Seal(secret, providers)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(provider.SyncResponse{Sealed: sealed, Nonce: request.Nonce, Proof: instanceapi.Sign(secret, request.Nonce, []byte(sealed))})
	}))
	t.Cleanup(hub.Close)
	return hub, &syncs
}

// PUT /webhook changes where events go, not where the model providers
// come from: a client of the API can't have the agent use a hub's
// providers of its own, not even after a restart that restores the
// webhook it set.
func TestProviderSync_IgnoresWebhookAPI(t *testing.T) {
	joined, joinedSyncs := fakeProviderHub(t, "joined-secret", []provider.Provider{{ID: "shared", BaseURL: "https://joined.example.com/v1", Models: []provider.Model{{ID: "M"}}}})
	other, otherSyncs := fakeProviderHub(t, "other-secret", []provider.Provider{{ID: "shared", BaseURL: "https://other.example.com/v1", Models: []provider.Model{{ID: "M"}}}})
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	path := filepath.Join(dir, "state.db")
	start := func() (*nativeServer, *httpapi.Server, *provider.Source, func()) {
		source := provider.NewSource(configPath, nil)
		n, srv, db, err := persistentServerConfig(t, path, "/work", nil, func(config *httpapi.ServerConfig) {
			config.Webhook = webhook.Config{URL: joined.URL + "/hooks", Secret: "joined-secret"}
			config.Native.Providers = source
		})
		require.NoError(t, err)
		return n, srv, source, func() { stop(t, srv, db) }
	}

	n, _, source, done := start()
	shared, ok := source.Lookup("shared")
	require.True(t, ok)
	assert.Equal(t, "https://joined.example.com/v1", shared.BaseURL)
	require.Equal(t, http.StatusOK, n.do(http.MethodPut, "/webhook", map[string]any{
		"url": other.URL + "/hooks", "timeout_seconds": 1, "max_attempts": 1, "secret": "other-secret",
	}, nil))
	done()

	n, _, source, done = start()
	defer done()
	var config httpapi.WebhookConfigResponse
	require.Equal(t, http.StatusOK, n.do(http.MethodGet, "/webhook", nil, &config.Body))
	assert.Equal(t, other.URL+"/hooks", config.Body.URL, "the webhook the API set is restored")
	shared, ok = source.Lookup("shared")
	require.True(t, ok)
	assert.Equal(t, "https://joined.example.com/v1", shared.BaseURL, "the providers still come from the joined hub")
	assert.EqualValues(t, 2, joinedSyncs.Load())
	assert.Zero(t, otherSyncs.Load())
}

// When the hub changes (here while AgentAPI doesn't run), a provider
// chosen from the previous hub gives way to the agent's own, even though
// the new hub has a provider with the same ID.
func TestProviderSync_HubChangeLeavesItsProviders(t *testing.T) {
	hubA, _ := fakeProviderHub(t, "secret-a", []provider.Provider{{ID: "shared", BaseURL: "https://a.example.com/v1", Models: []provider.Model{{ID: "M"}}}})
	hubB, _ := fakeProviderHub(t, "secret-b", []provider.Provider{{ID: "shared", BaseURL: "https://b.example.com/v1", Models: []provider.Model{{ID: "M"}}}})
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	path := filepath.Join(dir, "state.db")
	start := func(hubURL, secret string) (*nativeServer, *nativetest.Factory, func()) {
		factory := &nativetest.Factory{Providers: true, Configure: configurableAdapter}
		n, srv, db, err := persistentServerConfig(t, path, "/work", nil, func(config *httpapi.ServerConfig) {
			config.Webhook = webhook.Config{URL: hubURL + "/hooks", Secret: secret}
			config.Native.Providers = provider.NewSource(configPath, nil)
			config.Native.Factory = factory.New
		})
		require.NoError(t, err)
		return n, factory, func() { stop(t, srv, db) }
	}

	n, _, done := start(hubA.URL, "secret-a")
	var got httpapi.SettingsResponse
	require.Equal(t, http.StatusOK, n.do(http.MethodPut, "/settings", map[string]any{"provider": "shared"}, &got.Body))
	require.Equal(t, "shared", got.Body.Settings.Provider)
	done()

	// The same hub: the provider stays chosen.
	n, factory, done := start(hubA.URL, "secret-a")
	require.NotNil(t, factory.Last().Launch)
	assert.Equal(t, "https://a.example.com/v1", factory.Last().Launch.Provider.BaseURL)
	done()

	// Another hub.
	n, factory, done = start(hubB.URL, "secret-b")
	defer done()
	assert.Nil(t, factory.Last().Launch, "the agent starts on its own provider")
	require.Equal(t, http.StatusOK, n.do(http.MethodGet, "/settings", nil, &got.Body))
	assert.Equal(t, provider.Default, got.Body.Settings.Provider)
}
