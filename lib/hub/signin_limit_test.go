package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/signinlimit"
)

// Over HTTP: sign-ins and bearer tokens count toward one limit, answered
// 429 with Retry-After, whatever token comes; a sign-in clears it.
func TestHubLimitsWrongTokens(t *testing.T) {
	clock := quartz.NewMock(t)
	clock.Set(time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC))
	h, err := New(Config{Token: "t", Secret: "s", Clock: clock})
	require.NoError(t, err)
	srv := httptest.NewServer(h.Handler())
	defer srv.Close()
	signIn := func(token string) *http.Response {
		resp, err := http.Post(srv.URL+"/api/session", "application/json", jsonBody(t, signInBody{Token: token}))
		require.NoError(t, err)
		_ = resp.Body.Close()
		return resp
	}
	for range signinlimit.MaxFailures / 2 {
		assert.Equal(t, http.StatusUnauthorized, signIn("wrong").StatusCode)
		assert.Equal(t, http.StatusUnauthorized, withCookie(t, srv, http.MethodGet, "/api/instances", nil, "wrong"))
	}
	refused := signIn("t")
	assert.Equal(t, http.StatusTooManyRequests, refused.StatusCode, "the right token too")
	assert.Equal(t, strconv.Itoa(int(signinlimit.Window.Seconds())), refused.Header.Get("Retry-After"))
	assert.Equal(t, http.StatusTooManyRequests, withCookie(t, srv, http.MethodGet, "/api/session", nil, "guess"), "GET /api/session tells one from the other")
	assert.Equal(t, http.StatusOK, withCookie(t, srv, http.MethodGet, "/api/session", nil, ""), "without a token, nothing to refuse")

	clock.Advance(signinlimit.Window)
	assert.Equal(t, http.StatusOK, signIn("t").StatusCode)
	for range signinlimit.MaxFailures - 1 {
		assert.Equal(t, http.StatusUnauthorized, signIn("wrong").StatusCode)
	}
	assert.Equal(t, http.StatusOK, signIn("t").StatusCode, "the sign-in cleared the count")
	assert.Equal(t, http.StatusUnauthorized, signIn("wrong").StatusCode)

	// With a session cookie, a bearer token (the framed chat's own, for
	// its instance) is no guess at the hub's.
	cookie := signInCookie(t, srv, "t")
	for range 2 * signinlimit.MaxFailures {
		assert.Equal(t, http.StatusOK, withCookie(t, srv, http.MethodGet, "/api/instances", cookie, "an-instance-token"))
	}
	assert.Equal(t, http.StatusOK, signIn("t").StatusCode)
}

// POST /api/dispatch counts wrong bearer tokens toward the same limit:
// the dispatch token and the hub token are right ones. A client over the
// limit gets 429 with Retry-After whichever it sends, as at sign-in; the
// dispatch token still works from another address, and only a sign-in
// clears the count.
func TestHubLimitsWrongDispatchTokens(t *testing.T) {
	clock := quartz.NewMock(t)
	clock.Set(time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC))
	d, err := dispatch.New(dispatch.Config{Secret: "s", DispatchToken: "dispatch-token"})
	require.NoError(t, err)
	t.Cleanup(d.Close)
	h, err := New(Config{Token: "t", Secret: "s", Clock: clock, Dispatch: d})
	require.NoError(t, err)
	handler := h.Handler()
	send := func(remote, bearer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/dispatch", strings.NewReader(`{}`))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	const attacker, runner = "192.0.2.1:4000", "192.0.2.2:4000"
	// A right token gets past the check, to the request's own 400.
	assert.Equal(t, http.StatusBadRequest, send(attacker, "dispatch-token").Code)
	assert.Equal(t, http.StatusBadRequest, send(attacker, "t").Code, "the hub token")
	for i := range signinlimit.MaxFailures {
		assert.Equal(t, http.StatusUnauthorized, send(attacker, "wrong").Code, "wrong token %d", i)
	}
	refused := send(attacker, "wrong")
	assert.Equal(t, http.StatusTooManyRequests, refused.Code)
	assert.Equal(t, strconv.Itoa(int(signinlimit.Window.Seconds())), refused.Header().Get("Retry-After"))
	var body jsonapi.ErrorBody
	require.NoError(t, json.Unmarshal(refused.Body.Bytes(), &body))
	assert.Equal(t, "too_many_requests", body.Code)
	assert.Contains(t, body.Message, "too many wrong tokens")
	assert.Equal(t, http.StatusTooManyRequests, send(attacker, "dispatch-token").Code, "the right token too")
	assert.Equal(t, http.StatusBadRequest, send(runner, "dispatch-token").Code, "another address")
	// The same limit as sign-in's.
	signInReq := httptest.NewRequest(http.MethodPost, "/api/session", strings.NewReader(`{"token":"t"}`))
	signInReq.RemoteAddr = attacker
	signInRec := httptest.NewRecorder()
	handler.ServeHTTP(signInRec, signInReq)
	assert.Equal(t, http.StatusTooManyRequests, signInRec.Code)

	clock.Advance(signinlimit.Window)
	for range signinlimit.MaxFailures - 1 {
		assert.Equal(t, http.StatusUnauthorized, send(attacker, "wrong").Code)
	}
	assert.Equal(t, http.StatusBadRequest, send(attacker, "dispatch-token").Code)
	assert.Equal(t, http.StatusUnauthorized, send(attacker, "wrong").Code)
	assert.Equal(t, http.StatusTooManyRequests, send(attacker, "wrong").Code, "the right dispatch token didn't clear the count")
	assert.Equal(t, http.StatusUnauthorized, send("192.0.2.3:1", "").Code, "no token: nothing to count")
}
