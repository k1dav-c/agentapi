package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub/orgreport"
	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/insights"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/orgstats"
	"github.com/coder/agentapi/lib/orgstats/collector"
)

// orgFixture is a hub with a day's work full of names that mustn't leave
// it, and the organization's collector.
type orgFixture struct {
	t     *testing.T
	h     *Hub
	hub   *httptest.Server
	stats *httptest.Server
	clock *quartz.Mock
	link  string
	// reports counts those that came; away has the collector answer none.
	reports atomic.Int32
	away    atomic.Bool
}

var orgStart = time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)

func newOrgFixture(t *testing.T) *orgFixture {
	f := &orgFixture{t: t, clock: quartz.NewMock(t)}
	f.clock.Set(orgStart)
	c, err := collector.New(collector.Config{Organization: "Acme", Token: "viewer", Path: filepath.Join(t.TempDir(), "stats.db"), Clock: f.clock})
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	handler := c.Handler()
	f.stats = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == orgstats.Path {
			if f.away.Load() {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			f.reports.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(f.stats.Close)
	f.h, err = New(Config{Token: "t", Secret: "s", Clock: f.clock, StatePath: filepath.Join(t.TempDir(), "hub.json")})
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.h.Close() })
	f.hub = httptest.NewServer(f.h.Handler())
	t.Cleanup(f.hub.Close)

	signIn, err := http.Post(f.stats.URL+"/api/session", "application/json", strings.NewReader(`{"token":"viewer"}`))
	require.NoError(t, err)
	_ = signIn.Body.Close()
	req, _ := http.NewRequest("POST", f.stats.URL+"/api/people", strings.NewReader(`{"name":"Ann"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(signIn.Cookies()[0])
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	var key collector.StatsPersonKey
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&key))
	_ = resp.Body.Close()
	f.link = f.stats.URL + "/join#" + key.Key
	return f
}

func (f *orgFixture) call(method, path string, body, out any) int {
	f.t.Helper()
	code, data := pushRequest(f.t, f.hub, method, path, body)
	if out != nil {
		require.NoError(f.t, json.Unmarshal(data, out), string(data))
	}
	return code
}

// work fills the day of the fixture's clock.
func (f *orgFixture) work() {
	now := f.clock.Now()
	s := usage.Subject{ID: "secret-machine:1", Name: "secret project", Machine: "secret-machine", Group: "secret group", Agent: "claude"}
	f.h.usage.SetSpend("secret-scope", s, []instanceapi.SummaryHour{{
		Hour: now.Truncate(time.Hour), USD: 3, Tokens: instanceapi.SummaryTokens{Input: 30},
		Models: []instanceapi.SummaryModelSpend{
			{Provider: "default", Model: "claude-opus-5-6", USD: 1, Tokens: instanceapi.SummaryTokens{Input: 10}},
			{Provider: "secret-provider", Model: "claude-secret", USD: 1, Tokens: instanceapi.SummaryTokens{Input: 10}},
			{Provider: "default", Model: "secret-model", USD: 1, Tokens: instanceapi.SummaryTokens{Input: 10}},
		},
	}}, now)
	f.h.usage.AddWork(s, now.Add(-time.Hour), now, now)
	ended := now
	_, err := f.h.tasks.Take(instanceapi.WebhookInstance{ID: "secret-machine:1", Name: "secret project", AgentType: "claude", CWD: "/secret/dir"}, "secret-machine", []instanceapi.TaskCard{{
		ID: 1, SessionName: "secret session", Status: instanceapi.TaskStatusCompleted,
		StartedAt: now.Add(-time.Hour), EndedAt: &ended, Prompt: "secret question", Reply: "secret answer",
	}})
	require.NoError(f.t, err)
	f.h.insights.Record([]insights.Event{{Name: "hub.inbox_open", Device: insights.DevicePhone}}, now)
}

// What the hub reports has the day's numbers, and none of the names.
func TestOrgDayHasNoNames(t *testing.T) {
	f := newOrgFixture(t)
	f.work()
	var day orgstats.Day
	require.Equal(t, 200, f.call("GET", "/api/org-report/day?day=2027-01-04", nil, &day))
	assert.Equal(t, orgstats.Day{
		Day: "2027-01-04",
		Usage: []orgstats.Usage{
			{Agent: "claude", Model: "claude-opus-5-6", USD: 1, Input: 10},
			{Agent: "claude", Model: "other", USD: 2, Input: 20},
		},
		Work:     []orgstats.Work{{Agent: "claude", Seconds: 3600}},
		Tasks:    []orgstats.Tasks{{Agent: "claude", Completed: 1}},
		Features: []orgstats.Feature{{Name: "hub.inbox_open", Surface: "hub", Device: "phone", Count: 1}},
	}, day)
	data, err := json.Marshal(day)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "secret")
}

func TestOrgReport(t *testing.T) {
	f := newOrgFixture(t)
	f.work()
	ctx := t.Context()
	trap := f.clock.Trap().NewTicker("orgreport")
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.h.orgReport.Run(ctx)
	}()
	trap.MustWait(ctx).Release()
	trap.Close()
	tick := func() {
		t.Helper()
		f.clock.Advance(orgreport.Interval).MustWait(ctx)
	}
	until := func(day int) {
		t.Helper()
		for f.clock.Now().Before(time.Date(2027, 1, day, 0, 30, 0, 0, time.UTC)) {
			tick()
		}
	}
	state := func() (s orgreport.OrgReport) {
		f.call("GET", "/api/org-report", nil, &s)
		return s
	}

	// Looking a link up turns nothing on, and sends no figures.
	var offer orgreport.OrgReportOffer
	require.Equal(t, 200, f.call("POST", "/api/org-report/look-up", orgreport.OrgReportLink{Link: " " + f.link + "\n"}, &offer))
	assert.Equal(t, "Acme", offer.Organization)
	assert.Equal(t, "Ann", offer.Person)
	assert.Equal(t, "2027-01-03", offer.Example.Day)
	assert.False(t, state().Enabled)

	var on orgreport.OrgReport
	require.Equal(t, 200, f.call("PUT", "/api/org-report", orgreport.OrgReportLink{Link: f.link}, &on))
	assert.Equal(t, orgreport.OrgReport{Enabled: true, Organization: "Acme", Person: "Ann", Address: f.stats.URL, Since: "2027-01-04"}, on)
	tick()
	assert.Zero(t, f.reports.Load(), "the day isn't over")

	until(5)
	require.Eventually(t, func() bool { return state().SentThrough == "2027-01-04" }, 5*time.Second, 5*time.Millisecond)
	tick()
	assert.Equal(t, int32(1), f.reports.Load(), "once a day")

	// The collector away: an error, then the days it missed.
	f.away.Store(true)
	until(6)
	require.Eventually(t, func() bool { return state().Error != "" }, 5*time.Second, 5*time.Millisecond)
	f.away.Store(false)
	until(8)
	require.Eventually(t, func() bool { return state().SentThrough == "2027-01-07" }, 5*time.Second, 5*time.Millisecond)
	assert.Empty(t, state().Error)

	// Off, with what it reported erased: nothing more goes.
	require.Equal(t, 200, f.call("DELETE", "/api/org-report?erase=true", nil, nil))
	assert.Equal(t, orgreport.OrgReport{}, state())
	before := f.reports.Load()
	until(9)
	assert.Equal(t, before, f.reports.Load())
}

func TestOrgReportLinks(t *testing.T) {
	f := newOrgFixture(t)
	for link, want := range map[string]int{
		"":                                   400,
		"https://stats.example.com/":         400,
		"https://stats.example.com/join#x":   400,
		"ftp://stats.example.com/join#tds_x": 400,
		"https://a:b@stats.example.com/join#tds_x": 400,
		"http://169.254.169.254/join#tds_x":        502,
		f.stats.URL + "/join#tds_WRONG":            502,
	} {
		assert.Equal(t, want, f.call("PUT", "/api/org-report", orgreport.OrgReportLink{Link: link}, nil), link)
	}
	var s orgreport.OrgReport
	f.call("GET", "/api/org-report", nil, &s)
	assert.False(t, s.Enabled)
}
