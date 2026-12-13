package hub

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Ten wrong tokens in ten minutes refuse the client until the oldest
// leaves the window, the right token too; the right token clears the
// count. Clients count apart, an IPv6 one by its /64.
func TestSignInLimiter(t *testing.T) {
	l := newSignInLimiter()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	a, b := netip.MustParsePrefix("192.0.2.1/32"), netip.MustParsePrefix("192.0.2.2/32")
	for i := range signInMaxFailures {
		assert.Zero(t, l.retryAfter(a, now), "failure %d", i)
		l.fail(a, now.Add(time.Duration(i)*time.Second))
	}
	at := now.Add(signInMaxFailures * time.Second)
	assert.Equal(t, signInWindow-signInMaxFailures*time.Second, l.retryAfter(a, at))
	assert.Zero(t, l.retryAfter(b, at), "another client")
	assert.Zero(t, l.retryAfter(a, now.Add(signInWindow)), "the oldest left the window")
	l.reset(a)
	assert.Zero(t, l.retryAfter(a, at))

	key := func(remote string) netip.Prefix {
		k, ok := clientKey(&http.Request{RemoteAddr: remote})
		require.True(t, ok, remote)
		return k
	}
	assert.Equal(t, key("[2001:db8:1:2::1]:5000"), key("[2001:db8:1:2:ffff::9]:6000"), "one /64")
	assert.NotEqual(t, key("[2001:db8:1:2::1]:5000"), key("[2001:db8:1:3::1]:5000"))
	assert.Equal(t, key("192.0.2.1:1"), key("[::ffff:192.0.2.1]:2"))
	_, ok := clientKey(&http.Request{RemoteAddr: "@"})
	assert.False(t, ok)
}

// The limiter counts at most signInMaxClients clients: the ones whose
// failures left the window go first, then the one that failed least
// recently.
func TestSignInLimiterIsBounded(t *testing.T) {
	l := newSignInLimiter()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	for i := range signInMaxClients + 100 {
		l.fail(netip.MustParsePrefix(fmt.Sprintf("10.%d.%d.%d/32", i>>16&255, i>>8&255, i&255)), now.Add(time.Duration(i)*time.Millisecond))
	}
	assert.LessOrEqual(t, len(l.failures), signInMaxClients)
	_, kept := l.failures[netip.MustParsePrefix("10.0.0.0/32")]
	assert.False(t, kept, "the least recent went")
	l.fail(netip.MustParsePrefix("192.0.2.9/32"), now.Add(time.Hour))
	assert.Len(t, l.failures, 1, "those out of the window went")
}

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
	for range signInMaxFailures / 2 {
		assert.Equal(t, http.StatusUnauthorized, signIn("wrong").StatusCode)
		assert.Equal(t, http.StatusUnauthorized, withCookie(t, srv, http.MethodGet, "/api/instances", nil, "wrong"))
	}
	refused := signIn("t")
	assert.Equal(t, http.StatusTooManyRequests, refused.StatusCode, "the right token too")
	assert.Equal(t, strconv.Itoa(int(signInWindow.Seconds())), refused.Header.Get("Retry-After"))
	assert.Equal(t, http.StatusTooManyRequests, withCookie(t, srv, http.MethodGet, "/api/session", nil, "guess"), "GET /api/session tells one from the other")
	assert.Equal(t, http.StatusOK, withCookie(t, srv, http.MethodGet, "/api/session", nil, ""), "without a token, nothing to refuse")

	clock.Advance(signInWindow)
	assert.Equal(t, http.StatusOK, signIn("t").StatusCode)
	for range signInMaxFailures - 1 {
		assert.Equal(t, http.StatusUnauthorized, signIn("wrong").StatusCode)
	}
	assert.Equal(t, http.StatusOK, signIn("t").StatusCode, "the sign-in cleared the count")
	assert.Equal(t, http.StatusUnauthorized, signIn("wrong").StatusCode)

	// With a session cookie, a bearer token (the framed chat's own, for
	// its instance) is no guess at the hub's.
	cookie := signInCookie(t, srv, "t")
	for range 2 * signInMaxFailures {
		assert.Equal(t, http.StatusOK, withCookie(t, srv, http.MethodGet, "/api/instances", cookie, "an-instance-token"))
	}
	assert.Equal(t, http.StatusOK, signIn("t").StatusCode)
}
