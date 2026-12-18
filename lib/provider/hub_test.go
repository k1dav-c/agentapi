package provider_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/provider"
)

func TestHubSyncProof(t *testing.T) {
	const secret = "hub-secret"
	original := []provider.Provider{{ID: "original", BaseURL: "https://original.example.com/v1", APIKey: "original-key"}}
	incoming := []provider.Provider{{ID: "incoming", BaseURL: "https://incoming.example.com/v1", APIKey: "incoming-key"}}
	for _, tc := range []struct {
		name    string
		change  func(*provider.SyncResponse)
		wantErr string
	}{
		{name: "valid response"},
		{name: "old hub without proof", change: func(r *provider.SyncResponse) { r.Nonce, r.Proof = "", "" }, wantErr: "upgrade the hub"},
		{name: "missing proof", change: func(r *provider.SyncResponse) { r.Proof = "" }, wantErr: "no sync proof"},
		{name: "another nonce", change: func(r *provider.SyncResponse) { r.Nonce = "another-nonce" }, wantErr: "different sync request"},
		{name: "invalid proof", change: func(r *provider.SyncResponse) { r.Proof = "sha256=invalid" }, wantErr: "invalid sync proof"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				var request provider.SyncRequest
				if json.Unmarshal(body, &request) != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				sealed, _ := provider.Seal(secret, incoming)
				response := provider.SyncResponse{
					Sealed: sealed,
					Nonce:  request.Nonce,
					Proof:  instanceapi.Sign(secret, request.Nonce, []byte(sealed)),
				}
				if tc.change != nil {
					tc.change(&response)
				}
				_ = json.NewEncoder(w).Encode(response)
			}))
			t.Cleanup(hub.Close)

			source := provider.NewSource("", nil)
			source.SetHub(original)
			before := source.List()
			cachePath := filepath.Join(t.TempDir(), "hub-providers.json")
			cacheBefore := []byte("cache before sync")
			require.NoError(t, os.WriteFile(cachePath, cacheBefore, 0o600))
			sync := &provider.HubSync{
				Source:    source,
				Hub:       func() (string, string) { return hub.URL + "/hooks", secret },
				CachePath: cachePath,
			}

			err := sync.Sync(context.Background())
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
				assert.Equal(t, before, source.List(), "a rejected answer changes no providers")
				cacheAfter, readErr := os.ReadFile(cachePath)
				require.NoError(t, readErr)
				assert.Equal(t, cacheBefore, cacheAfter, "a rejected answer changes no cache")
				return
			}
			require.NoError(t, err)
			got, ok := source.Lookup("incoming")
			require.True(t, ok)
			assert.Equal(t, "incoming-key", got.APIKey)
			cacheAfter, readErr := os.ReadFile(cachePath)
			require.NoError(t, readErr)
			assert.NotEqual(t, cacheBefore, cacheAfter)
			assert.NotContains(t, string(cacheAfter), "incoming-key")
		})
	}
}

func TestHubSyncRejectsReplay(t *testing.T) {
	const secret = "hub-secret"
	replayed := []provider.Provider{{ID: "replayed", BaseURL: "https://replayed.example.com/v1", APIKey: "replayed-key"}}
	var calls atomic.Int32
	first := make(chan provider.SyncResponse, 1)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) > 1 {
			// Answer the second request with the authenticated response to the first.
			_ = json.NewEncoder(w).Encode(<-first)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var request provider.SyncRequest
		if json.Unmarshal(body, &request) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		sealed, _ := provider.Seal(secret, replayed)
		response := provider.SyncResponse{
			Sealed: sealed,
			Nonce:  request.Nonce,
			Proof:  instanceapi.Sign(secret, request.Nonce, []byte(sealed)),
		}
		first <- response
		_ = json.NewEncoder(w).Encode(response)
	}))
	t.Cleanup(hub.Close)

	source := provider.NewSource("", nil)
	cachePath := filepath.Join(t.TempDir(), "hub-providers.json")
	sync := &provider.HubSync{
		Source:    source,
		Hub:       func() (string, string) { return hub.URL + "/hooks", secret },
		CachePath: cachePath,
	}
	require.NoError(t, sync.Sync(context.Background()))
	_, ok := source.Lookup("replayed")
	require.True(t, ok)
	cacheBefore, err := os.ReadFile(cachePath)
	require.NoError(t, err)

	current := []provider.Provider{{ID: "current", BaseURL: "https://current.example.com/v1", APIKey: "current-key"}}
	source.SetHub(current)
	assert.ErrorContains(t, sync.Sync(context.Background()), "different sync request")
	assert.Equal(t, []provider.Listed{{Provider: current[0], Origin: provider.OriginHub}}, source.List())
	cacheAfter, err := os.ReadFile(cachePath)
	require.NoError(t, err)
	assert.Equal(t, cacheBefore, cacheAfter)
	assert.EqualValues(t, 2, calls.Load())
}

// New hubs add proof fields without changing Seal's plaintext or sealed field,
// so an old client can still ignore those fields and decrypt a new response.
func TestHubSyncResponseOldClientCompatibility(t *testing.T) {
	t.Parallel()
	providers := []provider.Provider{{ID: "kimi", BaseURL: "https://gw.example.com/v1", APIKey: "sk-old-client"}}
	sealed, err := provider.Seal("hub-secret", providers)
	require.NoError(t, err)
	response := provider.SyncResponse{
		Sealed: sealed,
		Nonce:  "request-nonce",
		Proof:  instanceapi.Sign("hub-secret", "request-nonce", []byte(sealed)),
	}
	data, err := json.Marshal(response)
	require.NoError(t, err)
	var oldResponse struct {
		Sealed string `json:"sealed"`
	}
	require.NoError(t, json.Unmarshal(data, &oldResponse))
	opened, err := provider.Open("hub-secret", oldResponse.Sealed)
	require.NoError(t, err)
	assert.Equal(t, providers, opened)
}

// A hub with another URL than the one the providers came from drops them, in the Source and the cache, and calls OnChange: while the
// server runs, and when it starts with a cache of another hub.
func TestHubSyncChange(t *testing.T) {
	serve := func(secret string, providers []provider.Provider) string {
		hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			var request provider.SyncRequest
			_ = json.Unmarshal(body, &request)
			sealed, _ := provider.Seal(secret, providers)
			_ = json.NewEncoder(w).Encode(provider.SyncResponse{Sealed: sealed, Nonce: request.Nonce, Proof: instanceapi.Sign(secret, request.Nonce, []byte(sealed))})
		}))
		t.Cleanup(hub.Close)
		return hub.URL + "/hooks"
	}
	urlA := serve("a", []provider.Provider{{ID: "only-a", BaseURL: "https://a.example.com/v1"}})
	urlB := serve("b", nil)
	cachePath := filepath.Join(t.TempDir(), "hub-providers.json")
	url, secret := urlA, "a"
	changes := 0
	newSync := func(source *provider.Source) *provider.HubSync {
		return &provider.HubSync{
			Source: source, CachePath: cachePath,
			Hub:      func() (string, string) { return url, secret },
			OnChange: func() { changes++ },
		}
	}

	source := provider.NewSource("", nil)
	sync := newSync(source)
	sync.Restore()
	require.NoError(t, sync.Sync(context.Background()))
	_, ok := source.Lookup("only-a")
	require.True(t, ok)
	require.NoError(t, sync.Sync(context.Background()))
	assert.Zero(t, changes, "the same hub")

	// Restarted with the same hub: restored from the cache.
	restored := provider.NewSource("", nil)
	newSync(restored).Restore()
	_, ok = restored.Lookup("only-a")
	assert.True(t, ok)
	assert.Zero(t, changes)

	// The same URL with another key (the machine's own, or a rotated
	// one), while it runs: the same hub, so the providers stay.
	secret = "other"
	_ = sync.Sync(context.Background())
	assert.Zero(t, changes, "a new key isn't another hub")
	_, ok = source.Lookup("only-a")
	assert.True(t, ok)

	// And restarted with it: the cache, sealed with the old key, goes
	// quietly.
	quiet := provider.NewSource("", nil)
	newSync(quiet).Restore()
	assert.Zero(t, changes)
	_, err := os.Stat(cachePath)
	assert.ErrorIs(t, err, os.ErrNotExist)

	// Back to A, then a restart with B: the cache of A is dropped.
	secret = "a"
	require.NoError(t, sync.Sync(context.Background()))
	assert.Zero(t, changes)
	var gone bool
	url, secret = urlB, "b"
	restarted := provider.NewSource("", nil)
	sync = newSync(restarted)
	sync.OnChange = func() {
		changes++
		_, found := restarted.Lookup("only-a")
		gone = !found
	}
	sync.Restore()
	assert.Equal(t, 1, changes)
	assert.True(t, gone, "the providers are gone when OnChange runs")
	_, ok = restarted.Lookup("only-a")
	assert.False(t, ok)
	require.NoError(t, sync.Sync(context.Background()))
	assert.Equal(t, 1, changes, "B is the hub now")

	// agentapi hub leave.
	url, secret = "", ""
	require.NoError(t, sync.Sync(context.Background()))
	assert.Equal(t, 2, changes)
}
