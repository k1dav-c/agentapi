package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// signInCookie signs in to the hub at srv with token, and returns the
// session cookie.
func signInCookie(t *testing.T, srv *httptest.Server, token string) *http.Cookie {
	t.Helper()
	resp, err := http.Post(srv.URL+"/api/session", "application/json", jsonBody(t, signInBody{Token: token}))
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Len(t, resp.Cookies(), 1)
	return resp.Cookies()[0]
}

// jsonDecode reads resp's JSON body into v, and closes it.
func jsonDecode(resp *http.Response, v any) error {
	defer func() { _ = resp.Body.Close() }()
	return json.NewDecoder(resp.Body).Decode(v)
}

// withCookie sends method path to srv with cookie (nil: none) or the
// bearer token, and returns the status.
func withCookie(t *testing.T, srv *httptest.Server, method, path string, cookie *http.Cookie, bearer string) int {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, nil)
	require.NoError(t, err)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// Sign out everywhere ends every session, the caller's too, and what they
// keep open, after a restart as well; the hub token still works, as a
// bearer token and to sign in again. The push devices those sessions
// renewed stop; those the hub token renewed stay.
func TestRevokeAllSessions(t *testing.T) {
	b := newBrowser(t)
	state := filepath.Join(t.TempDir(), "instances.json")
	h, err := New(Config{Token: "t", Secret: "s", StatePath: state, PushClient: b.server.Client()})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		h.Run(ctx)
		close(done)
	}()
	srv := httptest.NewServer(h.Handler())

	phone, laptop := signInCookie(t, srv, "t"), signInCookie(t, srv, "t")
	for _, endpoint := range []string{"/phone", "/laptop"} {
		req, err := http.NewRequest(http.MethodPut, srv.URL+"/api/push/subscription", jsonBody(t, pushSubscribeBody{Subscription: b.subscription(endpoint)}))
		require.NoError(t, err)
		req.AddCookie(phone)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
	}
	code, _ := pushRequest(t, srv, http.MethodPut, "/api/push/subscription", pushSubscribeBody{Subscription: b.subscription("/script")})
	require.Equal(t, http.StatusOK, code)
	require.Len(t, listed(t, h), 3)

	// The phone's event stream, open.
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/events", nil)
	require.NoError(t, err)
	req.AddCookie(phone)
	stream, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = stream.Body.Close() }()
	require.Equal(t, http.StatusOK, stream.StatusCode)
	ended := make(chan struct{})
	go func() {
		scanner := bufio.NewScanner(stream.Body)
		for scanner.Scan() {
		}
		close(ended)
	}()

	// A page of another site can't.
	cross, err := http.NewRequest(http.MethodPost, srv.URL+"/api/session/revoke-all", nil)
	require.NoError(t, err)
	cross.AddCookie(laptop)
	cross.Header.Set("Origin", "https://evil.example")
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := http.DefaultClient.Do(cross)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Equal(t, http.StatusUnauthorized, withCookie(t, srv, http.MethodPost, "/api/session/revoke-all", nil, ""), "signed in only")

	req, err = http.NewRequest(http.MethodPost, srv.URL+"/api/session/revoke-all", nil)
	require.NoError(t, err)
	req.AddCookie(laptop)
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	var revoked revokeSessionsBody
	require.NoError(t, jsonDecode(resp, &revoked))
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.False(t, revoked.Authenticated)
	assert.Equal(t, 2, revoked.EndedDevices)
	require.Len(t, resp.Cookies(), 1)
	assert.Equal(t, -1, resp.Cookies()[0].MaxAge, "the caller's cookie is cleared")

	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the phone's event stream stayed open")
	}
	for _, cookie := range []*http.Cookie{phone, laptop} {
		assert.Equal(t, http.StatusUnauthorized, withCookie(t, srv, http.MethodGet, "/api/instances", cookie, ""))
	}
	assert.Equal(t, http.StatusOK, withCookie(t, srv, http.MethodGet, "/api/instances", nil, "t"), "the hub token is unaffected")
	devices := listed(t, h)
	require.Len(t, devices, 1)
	assert.Equal(t, b.server.URL+"/script", devices[0].Endpoint)
	again := signInCookie(t, srv, "t")
	assert.Equal(t, http.StatusOK, withCookie(t, srv, http.MethodGet, "/api/instances", again, ""))

	// After a restart too.
	srv.Close()
	cancel()
	<-done
	require.NoError(t, h.Close())
	restarted, err := New(Config{Token: "t", Secret: "s", StatePath: state})
	require.NoError(t, err)
	defer func() { _ = restarted.Close() }()
	srv = httptest.NewServer(restarted.Handler())
	defer srv.Close()
	assert.Equal(t, http.StatusUnauthorized, withCookie(t, srv, http.MethodGet, "/api/instances", phone, ""))
	assert.Equal(t, http.StatusOK, withCookie(t, srv, http.MethodGet, "/api/instances", again, ""))
}

// A cookie of the first epoch, every hub's before 5.18, still works.
func TestSessionCookieOfTheFirstEpoch(t *testing.T) {
	h, err := New(Config{Token: "t", Secret: "s"})
	require.NoError(t, err)
	unix := "1796000000"
	assert.Equal(t, unix+"."+h.sessionMAC(unix, 0), h.sessionValue(time.Unix(1796000000, 0), 0))
	assert.NotEqual(t, h.sessionValue(time.Unix(1796000000, 0), 0), h.sessionValue(time.Unix(1796000000, 0), 1))
}

// A hub without a token has no sessions to end.
func TestRevokeAllWithoutAToken(t *testing.T) {
	h, err := New(Config{NoToken: true, Secret: "s"})
	require.NoError(t, err)
	srv := httptest.NewServer(h.Handler())
	defer srv.Close()
	assert.Equal(t, http.StatusConflict, withCookie(t, srv, http.MethodPost, "/api/session/revoke-all", nil, ""))
}
