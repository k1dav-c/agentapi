package collector

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coder/quartz"
	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/httpmw"
	"github.com/coder/agentapi/lib/insights"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/orgstats"
	"github.com/coder/agentapi/lib/signinlimit"
)

const (
	// DefaultKeepDays is how long a day is kept.
	DefaultKeepDays = 400
	// MaxPeople is how many people the collector takes reports of.
	MaxPeople = 1000
	maxName   = 60
	chatPath  = "/chat"

	sessionCookie  = "tendyard_stats_session"
	sessionContext = "tendyard-stats-session-v1"
	sessionMaxAge  = 30 * 24 * time.Hour
	pruneInterval  = time.Hour
	// reportTimeout is how long a report may take to arrive.
	reportTimeout = time.Minute
)

// Config is how the collector runs.
type Config struct {
	// Organization is the name people see before they turn reporting on.
	Organization string
	// Token signs a browser in to see the figures.
	Token string
	// Path is the database.
	Path string
	// KeepDays is how long a day is kept; zero is DefaultKeepDays.
	KeepDays int
	// AllowedHosts are the names it answers to besides addresses and
	// localhost; empty is any.
	AllowedHosts []string
	Logger       *slog.Logger
	Clock        quartz.Clock
}

// Collector takes the hubs' reports and shows their figures.
type Collector struct {
	config  Config
	store   *store
	clock   quartz.Clock
	logger  *slog.Logger
	signIns *signinlimit.Limiter
}

// New opens the collector of config.
func New(config Config) (*Collector, error) {
	name, err := cleanName(config.Organization)
	if err != nil {
		return nil, fmt.Errorf("the organization's name (--organization) %w", err)
	}
	config.Organization = name
	if config.Token == "" {
		return nil, errors.New("the collector needs a token to sign in with (--token)")
	}
	if config.KeepDays == 0 {
		config.KeepDays = DefaultKeepDays
	}
	if config.KeepDays < Ranges["90d"] {
		return nil, fmt.Errorf("the collector keeps at least %d days", Ranges["90d"])
	}
	if config.Logger == nil {
		config.Logger = slog.New(slog.DiscardHandler)
	}
	if config.Clock == nil {
		config.Clock = quartz.NewReal()
	}
	s, err := openStore(config.Path)
	if err != nil {
		return nil, err
	}
	return &Collector{config: config, store: s, clock: config.Clock, logger: config.Logger, signIns: signinlimit.New()}, nil
}

// Close closes the database.
func (c *Collector) Close() error { return c.store.close() }

// Run forgets the days older than KeepDays until ctx ends.
func (c *Collector) Run(ctx context.Context) {
	ticker := c.clock.NewTicker(pruneInterval, "collector", "prune")
	defer ticker.Stop()
	for {
		if err := c.store.prune(insights.Day(c.clock.Now().AddDate(0, 0, -c.config.KeepDays))); err != nil {
			c.logger.Error("Failed to forget the old days", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Handler serves the hubs' reports, the page and its API.
func (c *Collector) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(httpmw.Compress())
	r.Group(func(r chi.Router) {
		r.Use(c.withPerson)
		r.Get(orgstats.Path, c.getIdentity)
		r.Put(orgstats.Path, c.putReport)
		r.Delete(orgstats.Path, c.eraseReports)
	})
	r.Group(func(r chi.Router) {
		if len(c.config.AllowedHosts) > 0 {
			r.Use(httpmw.HostAuthorization(c.config.AllowedHosts, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				jsonapi.WriteStatus(w, http.StatusMisdirectedRequest, "the collector doesn't answer to this name; add it to --allowed-hosts")
			})))
		}
		r.Use(httpmw.CrossOriginProtection(nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			jsonapi.WriteStatus(w, http.StatusForbidden, "a page of another origin sent this request")
		})))
		r.Get("/api/session", func(w http.ResponseWriter, r *http.Request) {
			jsonapi.Write(w, http.StatusOK, StatsSession{Authenticated: c.signedIn(r)})
		})
		r.Post("/api/session", c.signIn)
		r.Delete("/api/session", func(w http.ResponseWriter, r *http.Request) {
			c.setSession(w, r, "", -1)
			jsonapi.Write(w, http.StatusOK, StatsSession{})
		})
		r.Group(func(r chi.Router) {
			r.Use(c.requireSession)
			r.Get("/api/stats", c.getStats)
			r.Post("/api/people", c.addPerson)
			r.Patch("/api/people/{id}", c.renamePerson)
			r.Post("/api/people/{id}/key", c.rekeyPerson)
			r.Delete("/api/people/{id}", c.removePerson)
		})
		chat := http.StripPrefix(chatPath, httpmw.FileServerWithIndexFallback(chatPath, nil))
		r.Handle(chatPath+"/*", chat)
		r.Get(orgstats.JoinPath, c.explainLink)
		r.Get("/", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, chatPath+"/stats/", http.StatusTemporaryRedirect)
		})
	})
	return r
}

// explainLink is what a person's link shows in a browser, which keeps the
// key in it to itself.
func (c *Collector) explainLink(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_, _ = fmt.Fprintf(w, "This link connects your Tendyard hub to the statistics of %s.\n\n"+
		"Copy it whole, then paste it in your hub: Hub settings > Organization.\n"+
		"Your hub shows what it would send before it sends anything.\n", c.config.Organization)
}

type personKey struct{}

// withPerson lets through the holder of a person's key.
func (c *Collector) withPerson(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client, limited := signinlimit.Client(r)
		now := c.clock.Now()
		if limited {
			if wait := c.signIns.RetryAfter(client, now); wait > 0 {
				signinlimit.Refuse(w, wait)
				return
			}
		}
		key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		p, err := c.store.personOfKey(key)
		switch {
		case errors.Is(err, errNoPerson):
			if limited {
				c.signIns.Fail(client, now)
			}
			jsonapi.WriteStatus(w, http.StatusUnauthorized, "this link doesn't work any more: ask your organization for a new one")
			return
		case err != nil:
			c.fail(w, "Failed to look a key up", err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), personKey{}, p)))
	})
}

func personOf(r *http.Request) person { return r.Context().Value(personKey{}).(person) }

func (c *Collector) getIdentity(w http.ResponseWriter, r *http.Request) {
	jsonapi.Write(w, http.StatusOK, orgstats.Identity{Organization: c.config.Organization, Person: personOf(r).name})
}

func (c *Collector) putReport(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(reportTimeout))
	now := c.clock.Now()
	report, err := orgstats.Decode(http.MaxBytesReader(w, r.Body, orgstats.MaxBody), now)
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "read the report: "+err.Error())
		return
	}
	if err := c.store.take(personOf(r).id, report.Days, now); err != nil {
		c.fail(w, "Failed to keep a report", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Collector) eraseReports(w http.ResponseWriter, r *http.Request) {
	if err := c.store.erase(personOf(r).id); err != nil {
		c.fail(w, "Failed to erase a person's reports", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Collector) fail(w http.ResponseWriter, what string, err error) {
	c.logger.Error(what, "error", err)
	jsonapi.WriteStatus(w, http.StatusInternalServerError, "the collector couldn't read or write its database")
}

// StatsSignIn is POST /api/session.
type StatsSignIn struct {
	Token string `json:"token"`
}

// StatsSession says whether the browser is signed in.
type StatsSession struct {
	Authenticated bool `json:"authenticated"`
}

func (c *Collector) sessionMAC(unix string) string {
	mac := hmac.New(sha256.New, []byte(c.config.Token))
	mac.Write([]byte(sessionContext + "\n" + unix))
	return hex.EncodeToString(mac.Sum(nil))
}

func (c *Collector) signedIn(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	unix, mac, _ := strings.Cut(cookie.Value, ".")
	seconds, err := strconv.ParseInt(unix, 10, 64)
	if err != nil || !hmac.Equal([]byte(mac), []byte(c.sessionMAC(unix))) {
		return false
	}
	age := c.clock.Now().Sub(time.Unix(seconds, 0))
	return age < sessionMaxAge && age > -5*time.Minute
}

func (c *Collector) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !c.signedIn(r) {
			jsonapi.WriteStatus(w, http.StatusUnauthorized, "sign in to the collector")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (c *Collector) setSession(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

func (c *Collector) signIn(w http.ResponseWriter, r *http.Request) {
	var body StatsSignIn
	if err := jsonapi.ReadLimit(w, r, &body, 4<<10); err != nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "send {\"token\": ...}")
		return
	}
	client, limited := signinlimit.Client(r)
	now := c.clock.Now()
	if limited {
		if wait := c.signIns.RetryAfter(client, now); wait > 0 {
			signinlimit.Refuse(w, wait)
			return
		}
	}
	if !hmac.Equal([]byte(body.Token), []byte(c.config.Token)) {
		if limited {
			c.signIns.Fail(client, now)
		}
		jsonapi.WriteStatus(w, http.StatusUnauthorized, "wrong token")
		return
	}
	if limited {
		c.signIns.Reset(client)
	}
	unix := strconv.FormatInt(now.Unix(), 10)
	c.setSession(w, r, unix+"."+c.sessionMAC(unix), int(sessionMaxAge.Seconds()))
	jsonapi.Write(w, http.StatusOK, StatsSession{Authenticated: true})
}

func (c *Collector) getStats(w http.ResponseWriter, r *http.Request) {
	rangeName := r.URL.Query().Get("range")
	if rangeName == "" {
		rangeName = "30d"
	}
	if Ranges[rangeName] == 0 {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "range must be 7d, 30d or 90d")
		return
	}
	now := c.clock.Now()
	switch r.URL.Query().Get("format") {
	case "", "json":
		body, err := c.stats(rangeName, now)
		if err != nil {
			c.fail(w, "Failed to read the figures", err)
			return
		}
		jsonapi.Write(w, http.StatusOK, body)
	case "csv":
		from, to := insights.Day(now.UTC().AddDate(0, 0, 1-Ranges[rangeName])), insights.Day(now)
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="tendyard-stats-%s-%s.csv"`, from, to))
		if err := c.writeCSV(w, from, to); err != nil {
			c.logger.Error("Failed to write the figures", "error", err)
		}
	default:
		jsonapi.WriteStatus(w, http.StatusBadRequest, "format must be json or csv")
	}
}

// StatsPersonChange is POST /api/people and PATCH /api/people/{id}.
type StatsPersonChange struct {
	Name string `json:"name" maxLength:"60" doc:"What the figures call the person; they see it before they turn reporting on."`
}

// StatsPersonKey is a person's new key, which the collector says once.
type StatsPersonKey struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Key  string `json:"key" doc:"Goes in the person's link, <collector>/join#<key>. The collector keeps only its hash."`
}

func cleanName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || utf8.RuneCountInString(name) > maxName || strings.ContainsFunc(name, unicode.IsControl) {
		return "", fmt.Errorf("must be 1 to %d characters", maxName)
	}
	return name, nil
}

func readName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body StatsPersonChange
	if !jsonapi.Read(w, r, &body) {
		return "", false
	}
	name, err := cleanName(body.Name)
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "the name "+err.Error())
		return "", false
	}
	return name, true
}

// answer writes what a change of a person came to.
func (c *Collector) answer(w http.ResponseWriter, err error, body any) {
	switch {
	case errors.Is(err, errNoPerson):
		jsonapi.WriteStatus(w, http.StatusNotFound, errNoPerson.Error())
	case errors.Is(err, errNameTaken):
		jsonapi.WriteStatus(w, http.StatusConflict, errNameTaken.Error())
	case err != nil:
		c.fail(w, "Failed to change a person", err)
	case body == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		jsonapi.Write(w, http.StatusOK, body)
	}
}

func (c *Collector) addPerson(w http.ResponseWriter, r *http.Request) {
	name, ok := readName(w, r)
	if !ok {
		return
	}
	people, err := c.store.people()
	if err == nil && len(people) >= MaxPeople {
		jsonapi.WriteStatus(w, http.StatusConflict, fmt.Sprintf("the collector takes at most %d people", MaxPeople))
		return
	}
	var p person
	var key string
	if err == nil {
		p, key, err = c.store.addPerson(name, c.clock.Now())
	}
	c.answer(w, err, StatsPersonKey{ID: p.id, Name: p.name, Key: key})
}

func (c *Collector) renamePerson(w http.ResponseWriter, r *http.Request) {
	if name, ok := readName(w, r); ok {
		c.answer(w, c.store.rename(chi.URLParam(r, "id"), name), nil)
	}
}

func (c *Collector) rekeyPerson(w http.ResponseWriter, r *http.Request) {
	p, key, err := c.store.rekey(chi.URLParam(r, "id"))
	c.answer(w, err, StatsPersonKey{ID: p.id, Name: p.name, Key: key})
}

func (c *Collector) removePerson(w http.ResponseWriter, r *http.Request) {
	c.answer(w, c.store.removePerson(chi.URLParam(r, "id")), nil)
}
