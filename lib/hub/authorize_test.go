package hub

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/provider"
	"github.com/coder/agentapi/lib/signinlimit"
)

// authorize's rules: cookie first, a wrong bearer token counted, a right
// one (the hub's, or one alsoRight takes) not counted and not clearing the
// count, no bearer token nothing to count, a hub without a token counting
// nothing, and a client over the limit refused whatever it sends.
func TestAuthorizeRules(t *testing.T) {
	clock := quartz.NewMock(t)
	clock.Set(time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC))
	h, err := New(Config{Token: "t", Secret: "s", Clock: clock})
	require.NoError(t, err)
	const remote = "192.0.2.1:4000"
	client := netip.MustParsePrefix("192.0.2.1/32")
	epoch, _ := h.sessions.current()
	cookie := &http.Cookie{Name: sessionCookie, Value: h.sessionValue(clock.Now(), epoch)}
	other := func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer other" }
	type result struct {
		ok, session, answered bool
		status                int
	}
	call := func(h *Hub, bearer string, cookie *http.Cookie) result {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = remote
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		ok, ended, answered := h.authorize(rec, req, other)
		return result{ok: ok, session: ended != nil, answered: answered, status: rec.Code}
	}
	failures := func() int { return h.signIns.Failures(client) }

	assert.Equal(t, result{status: http.StatusOK}, call(h, "", nil), "no bearer token")
	assert.Equal(t, result{ok: true, session: true, status: http.StatusOK}, call(h, "wrong", cookie), "the cookie decides")
	assert.Equal(t, 0, failures())
	assert.Equal(t, result{status: http.StatusOK}, call(h, "wrong", nil))
	assert.Equal(t, 1, failures(), "a wrong bearer token counts")
	assert.Equal(t, result{status: http.StatusOK}, call(h, "other", nil), "alsoRight's token doesn't sign in")
	assert.Equal(t, result{ok: true, status: http.StatusOK}, call(h, "t", nil))
	assert.Equal(t, 1, failures(), "right ones neither count nor clear")
	for range signinlimit.MaxFailures - 1 {
		call(h, "wrong", nil)
	}
	refused := call(h, "t", nil)
	assert.Equal(t, result{answered: true, status: http.StatusTooManyRequests}, refused, "over the limit, the right token too")
	assert.Equal(t, result{ok: true, session: true, status: http.StatusOK}, call(h, "wrong", cookie), "a session cookie isn't refused")

	open, err := New(Config{NoToken: true, Secret: "s", Clock: clock})
	require.NoError(t, err)
	for range 2 * signinlimit.MaxFailures {
		assert.Equal(t, result{ok: true, status: http.StatusOK}, call(open, "wrong", nil))
	}
	assert.Zero(t, open.signIns.Failures(client), "a hub without a token counts nothing")
}

// notBearerRoutes are the routes that don't take a bearer token: signed
// with the hub's secret, sign-in (which counts its own token), sign-out
// (which answers the same either way) and the page.
func notBearerRoutes(chatBasePath string) map[string]bool {
	return map[string]bool{
		"POST /hooks":                        true,
		"POST " + provider.SyncPath:          true,
		"POST " + hublogin.SyncPath:          true,
		"POST " + hostapi.HubTokenPath:       true,
		"POST " + hostapi.UsageReportPath:    true,
		"POST " + instanceapi.EnrollPath:     true,
		"POST " + instanceapi.RotatePath:     true,
		"POST " + instanceapi.AgentQueryPath: true,
		"POST /api/session":                  true,
		"DELETE /api/session":                true,
		"GET /":                              true,
		chatBasePath:                         true,
		chatBasePath + "/*":                  true,
	}
}

// Every route that takes a bearer token counts a wrong one toward its
// client's limit and refuses a client over it with 429, the same limit as
// sign-in's: a new route the hub mounts is checked here unless it is
// listed in notBearerRoutes.
func TestEveryBearerRouteCountsWrongTokens(t *testing.T) {
	clock := quartz.NewMock(t)
	clock.Set(time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC))
	d, err := dispatch.New(dispatch.Config{Secret: "s", DispatchToken: "dispatch-token"})
	require.NoError(t, err)
	t.Cleanup(d.Close)
	h, err := New(Config{Token: "t", Secret: "s", Clock: clock, Dispatch: d})
	require.NoError(t, err)
	handler := h.Handler()
	skip := notBearerRoutes(h.config.ChatBasePath)
	params := regexp.MustCompile(`\{[^}]*\}|\*`)

	var checked []string
	require.NoError(t, chi.Walk(handler.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if skip[method+" "+route] || skip[route] {
			return nil
		}
		checked = append(checked, method+" "+route)
		remote := fmt.Sprintf("10.0.%d.%d:4000", len(checked)/256, len(checked)%256)
		send := func(method, path, bearer string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
			req.RemoteAddr = remote
			req.Header.Set("Content-Type", "application/json")
			if bearer != "" {
				req.Header.Set("Authorization", "Bearer "+bearer)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			return rec
		}
		path := params.ReplaceAllString(route, "x")
		for i := range signinlimit.MaxFailures {
			// 401, or GET /api/session's {"authenticated": false}.
			assert.NotEqual(t, http.StatusTooManyRequests, send(method, path, "wrong").Code, "%s %s: wrong token %d", method, route, i)
		}
		refused := send(method, path, "wrong")
		assert.Equal(t, http.StatusTooManyRequests, refused.Code, "%s %s: over the limit", method, route)
		assert.Equal(t, strconv.Itoa(int(signinlimit.Window.Seconds())), refused.Header().Get("Retry-After"), "%s %s", method, route)
		assert.Equal(t, http.StatusTooManyRequests, send(http.MethodGet, "/api/session", "t").Code, "%s %s: the same limit as GET /api/session's", method, route)
		return nil
	}))
	assert.Contains(t, checked, "GET /api/session")
	assert.Contains(t, checked, "POST /api/dispatch")
	assert.Contains(t, checked, "GET /api/events")
	assert.Contains(t, checked, "GET /i/{id}/*")
}
