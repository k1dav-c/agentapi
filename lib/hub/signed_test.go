package hub

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/hub/machinekeys"
	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/hubsync"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/provider"
)

// signedRoute is a route whose requests machines sign: body is a request
// of machine's (n tells one from another), own the answer to one signed
// with the machine's own key, and shared the answer to one signed with the
// shared secret by a machine without a key.
type signedRoute struct {
	body        func(machine string, n int) any
	own, shared int
	// ownSays is part of own's answer, for one that a refused signature
	// has the status of too.
	ownSays string
}

func signedRoutes(publicKey string) map[string]signedRoute {
	return map[string]signedRoute{
		"/hooks": {body: func(machine string, n int) any {
			return map[string]any{
				"id": machine + "-" + time.Duration(n).String(), "type": instanceapi.EventInstanceStarted, "created_at": time.Now(),
				"instance": map[string]any{"id": machine + ":1", "hostname": machine, "server_id": "run", "url": "http://127.0.0.1:1", "agent_type": "claude"},
			}
		}, own: http.StatusNoContent, shared: http.StatusNoContent},
		provider.SyncPath: {body: func(machine string, _ int) any {
			return provider.SyncRequest{Nonce: "n", Machine: machine}
		}, own: http.StatusOK, shared: http.StatusOK},
		// An empty list for the shared secret (TestHubLoginSync).
		hublogin.SyncPath: {body: func(machine string, _ int) any {
			return hubsync.Request{Nonce: "n", Machine: machine}
		}, own: http.StatusOK, shared: http.StatusOK},
		instanceapi.AgentQueryPath: {body: func(machine string, _ int) any {
			return instanceapi.AgentQuery{Machine: machine, Tool: instanceapi.ToolListAgents}
		}, own: http.StatusOK, shared: http.StatusForbidden},
		hostapi.UsageReportPath: {body: func(machine string, _ int) any {
			return hostapi.UsageReport{Machine: machine}
		}, own: http.StatusOK, shared: http.StatusForbidden},
		// The launcher's token, which the hub has from its events, is asked
		// for besides.
		hostapi.HubTokenPath: {body: func(machine string, _ int) any {
			return hostapi.HubTokenRequest{Hostname: machine, Job: "acme/widget#3"}
		}, own: http.StatusUnauthorized, ownSays: "send the launcher's token", shared: http.StatusUnauthorized},
		// It gives dev-a another key: called last.
		instanceapi.RotatePath: {body: func(machine string, _ int) any {
			return instanceapi.RotateRequest{Machine: machine, PublicKey: publicKey}
		}, own: http.StatusOK, shared: http.StatusUnauthorized},
	}
}

// Every route whose requests machines sign refuses a request signed with a
// wrong key, another machine's, the shared secret for a machine with a key
// of its own, or none, and a revoked machine's; what only a machine with a
// key of its own may ask, it refuses the shared secret too. A new route
// the hub mounts without a session is checked here unless it is listed
// below.
func TestSignedRoutes(t *testing.T) {
	const secret = "shared-secret"
	keys, err := machinekeys.Open(machinekeys.Config{Shared: secret})
	require.NoError(t, err)
	d, err := dispatch.New(dispatch.Config{Secret: secret, DispatchToken: "dispatch-token", Machines: keys})
	require.NoError(t, err)
	t.Cleanup(d.Close)
	h, err := New(Config{Token: "t", Secret: secret, Machines: keys, Dispatch: d, StatePath: filepath.Join(t.TempDir(), "hub.json")})
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Close() })
	require.NoError(t, h.tasks.SetAgents(true))
	handler := h.Handler()

	own, err := ecdh.X25519().GenerateKey(rand.Reader)
	require.NoError(t, err)
	publicKey := instanceapi.EncodePublicKey(own.PublicKey())
	join := func(machine string) string {
		t.Helper()
		code, _, err := keys.NewCode(machine)
		require.NoError(t, err)
		resp, err := keys.Enroll(instanceapi.EnrollRequest{Code: code, Machine: machine, PublicKey: publicKey})
		require.NoError(t, err)
		hubKey, err := instanceapi.DecodePublicKey(resp.PublicKey)
		require.NoError(t, err)
		key, err := instanceapi.DeriveMachineKey(own, hubKey, machine, own.PublicKey(), hubKey)
		require.NoError(t, err)
		return key
	}
	keyA, keyB, keyRevoked := join("dev-a"), join("dev-b"), join("dev-revoked")
	require.NoError(t, keys.Revoke("dev-revoked"))

	routes := signedRoutes(publicKey)
	// What the hub serves without a session, but not for a signature.
	unsigned := map[string]bool{
		"POST " + instanceapi.EnrollPath: true, // a join code
		"POST /api/session":              true, // the hub's token
		"DELETE /api/session":            true,
		"GET /":                          true,
	}
	noSession := notBearerRoutes(h.config.ChatBasePath)
	var signed []string
	require.NoError(t, chi.Walk(handler.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if noSession[method+" "+route] && !unsigned[method+" "+route] {
			signed = append(signed, route)
		}
		return nil
	}))
	var listed []string
	for route := range routes {
		listed = append(listed, route)
	}
	require.ElementsMatch(t, listed, signed, "the routes checked here are those the hub mounts")

	n := 0
	send := func(route, machine, key string) *httptest.ResponseRecorder {
		t.Helper()
		n++
		body, err := json.Marshal(routes[route].body(machine, n))
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, route, bytes.NewReader(body))
		instanceapi.SignRequest(req, key, body)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		// A handler that goes on after its refusal answers twice, under the
		// first one's status.
		if route != "/hooks" {
			assert.True(t, json.Valid(rec.Body.Bytes()), "%s: one answer: %s", route, rec.Body)
		}
		return rec
	}
	for route, want := range routes {
		for name, by := range map[string]struct{ machine, key string }{
			"a wrong key":                              {"dev-a", "wrong"},
			"no signature":                             {"dev-a", ""},
			"another machine's key":                    {"dev-a", keyB},
			"the shared secret for a machine with one": {"dev-a", secret},
			"a revoked machine's key":                  {"dev-revoked", keyRevoked},
			"the shared secret for a revoked machine":  {"dev-revoked", secret},
			"a wrong key for a machine without one":    {"dev-c", "wrong"},
		} {
			refused := send(route, by.machine, by.key)
			assert.Equal(t, http.StatusUnauthorized, refused.Code, "%s: %s", route, name)
			if want.ownSays != "" {
				assert.NotContains(t, refused.Body.String(), want.ownSays, "%s: %s", route, name)
			}
		}
		assert.Equal(t, want.shared, send(route, "dev-c", secret).Code, "%s: the shared secret for a machine without a key", route)
	}
	for route, want := range routes {
		if route == instanceapi.RotatePath {
			continue
		}
		got := send(route, "dev-a", keyA)
		assert.Equal(t, want.own, got.Code, "%s: its own key: %s", route, got.Body)
		assert.Contains(t, got.Body.String(), want.ownSays, route)
	}
	assert.Equal(t, routes[instanceapi.RotatePath].own, send(instanceapi.RotatePath, "dev-a", keyA).Code)
	assert.Equal(t, http.StatusUnauthorized, send("/hooks", "dev-a", keyA).Code, "the key it had before the rotation")
}
