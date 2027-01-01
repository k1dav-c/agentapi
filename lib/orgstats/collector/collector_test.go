package collector

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/orgstats"
	"github.com/coder/agentapi/lib/signinlimit"
)

type server struct {
	t     *testing.T
	c     *Collector
	srv   *httptest.Server
	clock *quartz.Mock
}

func newServer(t *testing.T) *server {
	clock := quartz.NewMock(t)
	clock.Set(time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC))
	c, err := New(Config{Organization: "Acme", Token: "t", Path: filepath.Join(t.TempDir(), "stats.db"), Clock: clock})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, c.Close()) })
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return &server{t: t, c: c, srv: srv, clock: clock}
}

func (s *server) do(method, path, body string, header ...string) (int, string, *http.Response) {
	s.t.Helper()
	req, err := http.NewRequest(method, s.srv.URL+path, strings.NewReader(body))
	require.NoError(s.t, err)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(s.t, err)
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	require.NoError(s.t, err)
	return resp.StatusCode, string(data), resp
}

func (s *server) signIn() string {
	code, _, resp := s.do("POST", "/api/session", `{"token":"t"}`)
	require.Equal(s.t, 200, code)
	return resp.Cookies()[0].String()
}

func (s *server) add(cookie, name string) StatsPersonKey {
	code, body, _ := s.do("POST", "/api/people", `{"name":"`+name+`"}`, "Cookie", cookie)
	require.Equal(s.t, 200, code, body)
	var key StatsPersonKey
	require.NoError(s.t, json.Unmarshal([]byte(body), &key))
	return key
}

func (s *server) stats(cookie string) StatsBody {
	code, body, _ := s.do("GET", "/api/stats?range=7d", "", "Cookie", cookie)
	require.Equal(s.t, 200, code, body)
	var stats StatsBody
	require.NoError(s.t, json.Unmarshal([]byte(body), &stats))
	return stats
}

const day = `{"version":1,"days":[{"day":"2027-01-04",
"usage":[{"agent":"claude","model":"claude-opus-5-6","usd":1.5,"input":1,"output":2,"cache_write":3,"cache_read":4},{"agent":"codex","model":"","usd":0.5,"input":0,"output":0,"cache_write":0,"cache_read":0}],
"work":[{"agent":"claude","seconds":60}],
"tasks":[{"agent":"claude","completed":2,"failed":1,"limited":0,"handed_out":1}],
"features":[{"name":"hub.inbox_open","surface":"hub","device":"phone","count":3}]}]}`

func TestReportsAndFigures(t *testing.T) {
	s := newServer(t)
	cookie := s.signIn()
	ann, bob := s.add(cookie, "Ann"), s.add(cookie, "Bob")
	bearer := "Bearer " + ann.Key

	code, body, _ := s.do("GET", orgstats.Path, "", "Authorization", bearer)
	assert.Equal(t, 200, code)
	assert.JSONEq(t, `{"organization":"Acme","person":"Ann"}`, body)

	// The same day again replaces it.
	for range 2 {
		code, body, _ = s.do("PUT", orgstats.Path, day, "Authorization", bearer)
		require.Equal(t, 204, code, body)
	}
	stats := s.stats(cookie)
	assert.InDelta(t, 2.0, stats.USD, 1e-9)
	assert.Equal(t, int64(10), stats.Tokens)
	assert.Equal(t, 1, stats.Active)
	require.Len(t, stats.Days, 7)
	assert.Equal(t, 1, stats.Days[5].Active, "2027-01-04")
	require.Len(t, stats.People, 2)
	assert.Equal(t, "Ann", stats.People[0].Name)
	assert.Equal(t, 1, stats.People[0].ActiveDays)
	assert.Equal(t, int64(3), stats.People[0].Phone)
	assert.Equal(t, []StatsFeature{{Name: "hub.inbox_open", Surface: "hub", Count: 3, People: 1}}, stats.People[0].Features)
	assert.Nil(t, stats.People[1].ReportedAt)
	assert.Equal(t, "claude-opus-5-6", stats.Models[0].Key)
	assert.Equal(t, "unknown", stats.Models[1].Key)
	assert.NotEmpty(t, stats.Unused)

	code, body, _ = s.do("GET", "/api/stats?range=7d&format=csv", "", "Cookie", cookie)
	assert.Equal(t, 200, code)
	assert.Equal(t, 6, strings.Count(body, "\n"), "the head and five rows")

	// Ann erases hers; a new key refuses the one before; gone is gone.
	code, _, _ = s.do("DELETE", orgstats.Path, "", "Authorization", bearer)
	assert.Equal(t, 204, code)
	assert.Zero(t, s.stats(cookie).USD)
	code, _, _ = s.do("POST", "/api/people/"+ann.ID+"/key", "", "Cookie", cookie)
	assert.Equal(t, 200, code)
	code, _, _ = s.do("PUT", orgstats.Path, day, "Authorization", bearer)
	assert.Equal(t, 401, code)
	code, _, _ = s.do("DELETE", "/api/people/"+bob.ID, "", "Cookie", cookie)
	assert.Equal(t, 204, code)
	assert.Len(t, s.stats(cookie).People, 1)
}

// A person's key opens its own reports only, and the collector's token no
// report; nobody else gets in.
func TestTheTwoDoorsAreApart(t *testing.T) {
	s := newServer(t)
	cookie := s.signIn()
	key := s.add(cookie, "Ann").Key
	for _, route := range [][2]string{{"GET", "/api/stats"}, {"POST", "/api/people"}, {"DELETE", "/api/people/x"}, {"PATCH", "/api/people/x"}, {"POST", "/api/people/x/key"}} {
		for _, header := range [][]string{nil, {"Authorization", "Bearer " + key}, {"Authorization", "Bearer t"}, {"Cookie", sessionCookie + "=1." + key}} {
			code, _, _ := s.do(route[0], route[1], "", header...)
			assert.Equal(t, 401, code, "%v %v", route, header)
		}
	}
	for _, header := range [][]string{nil, {"Cookie", cookie}, {"Authorization", "Bearer t"}} {
		code, _, _ := s.do("GET", orgstats.Path, "", header...)
		assert.Equal(t, 401, code, "%v", header)
	}
	s.clock.Set(s.clock.Now().Add(sessionMaxAge))
	code, _, _ := s.do("GET", "/api/stats", "", "Cookie", cookie)
	assert.Equal(t, 401, code, "the session ended")
}

func TestWrongTokensAreLimited(t *testing.T) {
	s := newServer(t)
	for range signinlimit.MaxFailures {
		code, _, _ := s.do("POST", "/api/session", `{"token":"x"}`)
		assert.Equal(t, 401, code)
	}
	code, _, _ := s.do("POST", "/api/session", `{"token":"t"}`)
	assert.Equal(t, 429, code)
	code, _, _ = s.do("GET", orgstats.Path, "", "Authorization", "Bearer x")
	assert.Equal(t, 429, code)
}

func TestNamesAndPruning(t *testing.T) {
	s := newServer(t)
	cookie := s.signIn()
	ann := s.add(cookie, "Ann")
	for body, want := range map[string]int{`{"name":" ann "}`: 409, `{"name":" "}`: 400, `{"name":"` + strings.Repeat("x", 61) + `"}`: 400} {
		code, _, _ := s.do("POST", "/api/people", body, "Cookie", cookie)
		assert.Equal(t, want, code, body)
	}
	code, _, _ := s.do("PATCH", "/api/people/"+ann.ID, `{"name":"=Anna"}`, "Cookie", cookie)
	assert.Equal(t, 204, code)
	assert.Equal(t, "'=Anna", safeCell("=Anna"))
	code, _, _ = s.do("PUT", orgstats.Path, day, "Authorization", "Bearer "+ann.Key)
	require.Equal(t, 204, code)
	require.NoError(t, s.c.store.prune("2027-01-05"))
	assert.Zero(t, s.stats(cookie).USD)
}

func TestTheLinkInABrowser(t *testing.T) {
	s := newServer(t)
	code, body, resp := s.do("GET", orgstats.JoinPath, "")
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "Hub settings > Organization")
	assert.Equal(t, "no-referrer", resp.Header.Get("Referrer-Policy"))
}
