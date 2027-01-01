package orgreport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/coder/quartz"
	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/insights"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/orgstats"
)

const (
	// Interval is how often the hub looks whether a day is over, and tries
	// a report that failed again.
	Interval = 30 * time.Minute
	// again is how many days before the new ones go with them.
	again = 2

	document        = "org_report"
	documentVersion = 1
	callTimeout     = 30 * time.Second
	maxLink         = 2048
)

// WireTypes are the routes' bodies, for the hub's schema.
var WireTypes = []reflect.Type{
	reflect.TypeFor[OrgReport](),
	reflect.TypeFor[OrgReportLink](),
	reflect.TypeFor[OrgReportOffer](),
	reflect.TypeFor[orgstats.Day](),
}

// OrgReport is GET /api/org-report: whether the hub reports, and how that
// goes.
type OrgReport struct {
	Enabled      bool       `json:"enabled"`
	Organization string     `json:"organization,omitempty"`
	Person       string     `json:"person,omitempty" doc:"What the organization calls this hub's person."`
	Address      string     `json:"address,omitempty" doc:"The collector's address."`
	Since        string     `json:"since,omitempty" doc:"The first UTC day it reports, the one it was turned on."`
	SentThrough  string     `json:"sent_through,omitempty" doc:"The last UTC day it reported; missing before the first."`
	SentAt       *time.Time `json:"sent_at,omitempty"`
	Error        string     `json:"error,omitempty" doc:"Why the last report failed; the hub tries again every half hour."`
}

// OrgReportLink is the link the organization gave the person.
type OrgReportLink struct {
	Link string `json:"link" doc:"<collector>/join#<key>"`
}

// OrgReportOffer is where a link leads, and what the hub would report
// there.
type OrgReportOffer struct {
	Organization string       `json:"organization"`
	Person       string       `json:"person"`
	Address      string       `json:"address"`
	Example      orgstats.Day `json:"example" doc:"Yesterday as the hub would report it. It isn't: reporting starts with the day it is turned on."`
}

// kept is the document of the hub's database.
type kept struct {
	Address      string    `json:"address"`
	Key          string    `json:"key"`
	Organization string    `json:"organization"`
	Person       string    `json:"person"`
	Since        string    `json:"since"`
	SentThrough  string    `json:"sent_through,omitempty"`
	SentAt       time.Time `json:"sent_at,omitzero"`
}

// Config is what the reports work with.
type Config struct {
	// DB is the hub's database; nil keeps nothing across restarts.
	DB *hubdb.DB
	// Day is a UTC day's figures (YYYY-MM-DD) as of now.
	Day func(day string, now time.Time) (orgstats.Day, error)
	// Client reaches the collector, and follows no redirect.
	Client *http.Client
	Logger *slog.Logger
	Clock  quartz.Clock
}

// Service reports to the organization.
type Service struct {
	config Config
	// wake has Run look at once.
	wake chan struct{}
	// calls is held over a report, and over turning reporting off, so no
	// report arrives after the reports were erased.
	calls sync.Mutex

	mu sync.Mutex
	// to is where it reports; nil while it is off.
	to  *kept
	err string
}

// New returns the service as the database has it.
func New(config Config) (*Service, error) {
	s := &Service{config: config, wake: make(chan struct{}, 1)}
	var to kept
	ok, err := hubdb.LoadDocument(config.DB, document, documentVersion, &to, false)
	if err != nil {
		return nil, err
	}
	if ok {
		s.to = &to
	}
	return s, nil
}

// set keeps to, in the database first.
func (s *Service) set(to *kept) error {
	var data []byte
	if to != nil {
		var err error
		if data, err = json.Marshal(to); err != nil {
			return err
		}
	}
	if err := hubdb.SaveDocument(s.config.DB, document, documentVersion, data); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.to, s.err = to, ""
	return nil
}

func (s *Service) current() *kept {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.to == nil {
		return nil
	}
	to := *s.to
	return &to
}

func (s *Service) state() OrgReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.to == nil {
		return OrgReport{}
	}
	report := OrgReport{
		Enabled: true, Organization: s.to.Organization, Person: s.to.Person, Address: s.to.Address,
		Since: s.to.Since, SentThrough: s.to.SentThrough, Error: s.err,
	}
	if !s.to.SentAt.IsZero() {
		at := s.to.SentAt
		report.SentAt = &at
	}
	return report
}

// Run reports each day once it is over, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	ticker := s.config.Clock.NewTicker(Interval, "orgreport")
	defer ticker.Stop()
	for {
		s.report(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

// due are the days to report as of now: those over since the last report,
// with the ones before them again. None while nothing is new.
func (to kept) due(now time.Time) []string {
	yesterday := now.UTC().AddDate(0, 0, -1)
	if last := insights.Day(yesterday); last < to.Since || last <= to.SentThrough {
		return nil
	}
	first, err := time.Parse(time.DateOnly, to.Since)
	if err != nil {
		return nil
	}
	if through, err := time.Parse(time.DateOnly, to.SentThrough); err == nil {
		if from := through.AddDate(0, 0, 1-again); from.After(first) {
			first = from
		}
	}
	if oldest := yesterday.AddDate(0, 0, 1-orgstats.MaxDays); oldest.After(first) {
		first = oldest
	}
	var days []string
	for day := first; insights.Day(day) <= insights.Day(yesterday); day = day.AddDate(0, 0, 1) {
		days = append(days, insights.Day(day))
	}
	return days
}

func (s *Service) report(ctx context.Context) {
	s.calls.Lock()
	defer s.calls.Unlock()
	to := s.current()
	if to == nil {
		return
	}
	now := s.config.Clock.Now()
	days := to.due(now)
	if len(days) == 0 {
		return
	}
	err := s.send(ctx, *to, days, now)
	if err == nil {
		to.SentThrough, to.SentAt = days[len(days)-1], now
		err = s.set(to)
	}
	if err != nil && ctx.Err() == nil {
		s.config.Logger.Warn("Couldn't report to the organization; trying again later", "error", err)
		s.mu.Lock()
		s.err = err.Error()
		s.mu.Unlock()
	}
}

func (s *Service) send(ctx context.Context, to kept, days []string, now time.Time) error {
	report := orgstats.Report{Version: orgstats.Version}
	for _, name := range days {
		day, err := s.config.Day(name, now)
		if err != nil {
			return fmt.Errorf("put %s together: %w", name, err)
		}
		report.Days = append(report.Days, day)
	}
	return s.call(ctx, http.MethodPut, to, report, nil)
}

// call calls the collector with the person's key.
func (s *Service) call(ctx context.Context, method string, to kept, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, to.Address+orgstats.Path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+to.Key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.config.Client.Do(req)
	if err != nil {
		// Without the address, which the page shows already.
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return fmt.Errorf("can't reach the organization's collector: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return fmt.Errorf("read the collector's answer: %w", err)
	}
	switch code := resp.StatusCode; {
	case code >= 300 && code < 400:
		return errors.New("the address sends the hub to another page, such as a sign-in page: the collector must be reachable without one")
	case code >= 400:
		if _, message := jsonapi.ReadError(data); message != "" {
			return fmt.Errorf("the collector answered %d: %s", code, message)
		}
		return fmt.Errorf("the collector answered %d", code)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return errors.New("no collector answers at this address")
	}
	return nil
}

var errLink = errors.New("this isn't a link from your organization: it looks like https://stats.example.com/join#" + orgstats.KeyPrefix + "…")

// parseLink reads the collector's address and the key of a link.
func parseLink(link string) (kept, error) {
	link = strings.TrimSpace(link)
	u, err := url.Parse(link)
	if err != nil || len(link) > maxLink || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" {
		return kept{}, errLink
	}
	base, ok := strings.CutSuffix(u.Path, orgstats.JoinPath)
	if !ok || !strings.HasPrefix(u.Fragment, orgstats.KeyPrefix) || strings.ContainsFunc(u.Fragment, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return kept{}, errLink
	}
	return kept{Address: u.Scheme + "://" + u.Host + base, Key: u.Fragment}, nil
}

// lookUp asks the collector of link whose the link is.
func (s *Service) lookUp(ctx context.Context, link string) (kept, error) {
	to, err := parseLink(link)
	if err != nil {
		return to, err
	}
	var who orgstats.Identity
	if err := s.call(ctx, http.MethodGet, to, nil, &who); err != nil {
		return to, err
	}
	if who.Organization == "" || who.Person == "" {
		return to, errors.New("no collector answers at this address")
	}
	to.Organization, to.Person = who.Organization, who.Person
	return to, nil
}

// Mount adds the routes for signed-in browsers.
func (s *Service) Mount(r chi.Router) {
	r.Get("/api/org-report", func(w http.ResponseWriter, _ *http.Request) {
		jsonapi.Write(w, http.StatusOK, s.state())
	})
	r.Get("/api/org-report/day", s.getDay)
	r.Post("/api/org-report/look-up", s.postLookUp)
	r.Put("/api/org-report", s.turnOn)
	r.Delete("/api/org-report", s.turnOff)
}

func (s *Service) fail(w http.ResponseWriter, what string, err error) {
	s.config.Logger.Error(what, "error", err)
	jsonapi.WriteStatus(w, http.StatusInternalServerError, "the hub couldn't read or write its database")
}

// readLink reads the request's link and where it leads, or answers why not.
func (s *Service) readLink(w http.ResponseWriter, r *http.Request) (kept, bool) {
	var body OrgReportLink
	if err := jsonapi.ReadLimit(w, r, &body, 2*maxLink); err != nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "send {\"link\": ...}")
		return kept{}, false
	}
	to, err := s.lookUp(r.Context(), body.Link)
	switch {
	case errors.Is(err, errLink):
		jsonapi.WriteStatus(w, http.StatusBadRequest, err.Error())
	case err != nil:
		jsonapi.WriteStatus(w, http.StatusBadGateway, err.Error())
	}
	return to, err == nil
}

// getDay is GET /api/org-report/day: a day's figures as the hub reports
// them, yesterday's without ?day=.
func (s *Service) getDay(w http.ResponseWriter, r *http.Request) {
	now := s.config.Clock.Now()
	name := r.URL.Query().Get("day")
	if name == "" {
		name = insights.Day(now.AddDate(0, 0, -1))
	}
	if _, err := time.Parse(time.DateOnly, name); err != nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "day must be YYYY-MM-DD")
		return
	}
	day, err := s.config.Day(name, now)
	if err != nil {
		s.fail(w, "Failed to put a day's figures together", err)
		return
	}
	jsonapi.Write(w, http.StatusOK, day)
}

// postLookUp is POST /api/org-report/look-up: where a link leads, and what
// would go there. It turns nothing on.
func (s *Service) postLookUp(w http.ResponseWriter, r *http.Request) {
	to, ok := s.readLink(w, r)
	if !ok {
		return
	}
	now := s.config.Clock.Now()
	day, err := s.config.Day(insights.Day(now.AddDate(0, 0, -1)), now)
	if err != nil {
		s.fail(w, "Failed to put a day's figures together", err)
		return
	}
	jsonapi.Write(w, http.StatusOK, OrgReportOffer{Organization: to.Organization, Person: to.Person, Address: to.Address, Example: day})
}

// turnOn is PUT /api/org-report: report to where the link leads from today
// on. Another link of the same collector (a new key) goes on where the one
// before was.
func (s *Service) turnOn(w http.ResponseWriter, r *http.Request) {
	to, ok := s.readLink(w, r)
	if !ok {
		return
	}
	s.calls.Lock()
	defer s.calls.Unlock()
	to.Since = insights.Day(s.config.Clock.Now())
	if before := s.current(); before != nil && before.Address == to.Address && before.Person == to.Person {
		to.Since, to.SentThrough, to.SentAt = before.Since, before.SentThrough, before.SentAt
	}
	if err := s.set(&to); err != nil {
		s.fail(w, "Failed to keep where to report", err)
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	jsonapi.Write(w, http.StatusOK, s.state())
}

// turnOff is DELETE /api/org-report: report no more. With ?erase=true the
// collector first erases what the hub reported; when it doesn't, reporting
// stays as it is, and the page can turn it off without.
func (s *Service) turnOff(w http.ResponseWriter, r *http.Request) {
	s.calls.Lock()
	defer s.calls.Unlock()
	to := s.current()
	if to != nil && r.URL.Query().Get("erase") == "true" {
		if err := s.call(r.Context(), http.MethodDelete, *to, nil, nil); err != nil {
			jsonapi.WriteStatus(w, http.StatusBadGateway, "nothing was erased: "+err.Error())
			return
		}
	}
	if err := s.set(nil); err != nil {
		s.fail(w, "Failed to stop reporting", err)
		return
	}
	jsonapi.Write(w, http.StatusOK, s.state())
}
