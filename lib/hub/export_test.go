package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"time"

	"github.com/coder/quartz"
	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/hub/activity"
	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// Flush writes what the database is behind on now, for a test that starts
// another hub on it while the hub runs.
func (h *Hub) Flush() error {
	if h.ownStorage == nil {
		return nil
	}
	return h.ownStorage.db.Flush()
}

// Kill closes the hub's database as a hub that is killed leaves it: what
// it didn't write yet is lost.
func (h *Hub) Kill() error {
	if h.ownStorage == nil {
		return nil
	}
	return h.ownStorage.db.Kill()
}

// trackedStore is a store with the usage history following it and the
// activity reading it, as New wires them, on the database next to path
// (none for an empty path: then nothing is recorded), for the tests of the
// store and the activity.
type trackedStore struct {
	*store
	usage    *usage.Usage
	activity *activity.Activity
	storage  *Storage
}

func newTrackedStore(path string, logger *slog.Logger, clock quartz.Clock) (*trackedStore, error) {
	var (
		storage *Storage
		db      *hubdb.DB
	)
	if path != "" {
		var err error
		if storage, err = OpenStorage(path, StorageOptions{Logger: logger}); err != nil {
			return nil, err
		}
		db = storage.db
	}
	fail := func(err error) (*trackedStore, error) {
		if storage != nil {
			_ = storage.Close()
		}
		return nil, err
	}
	s, err := newStore(db, logger, clock)
	if err != nil {
		return fail(err)
	}
	u, err := usage.New(db, logger, clock.Now())
	if err != nil {
		return fail(err)
	}
	a, err := activity.New(db, u)
	if err != nil {
		return fail(err)
	}
	followUsage(u, s)
	return &trackedStore{store: s, usage: u, activity: a, storage: storage}, nil
}

// activityDays is GET /api/activity, as the activity answers it.
type activityDays struct {
	Days  []activityDay `json:"days"`
	Since string        `json:"since"`
}

type activityDay struct {
	Date        string                    `json:"date"`
	WorkSeconds int64                     `json:"work_seconds"`
	USD         float64                   `json:"usd"`
	Tokens      instanceapi.SummaryTokens `json:"tokens"`
}

// activityGet is the activity's answer to GET path, through its routes.
func (s *trackedStore) activityGet(path string, out any) {
	router := chi.NewRouter()
	s.activity.Mount(router, s.workingNow)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), out) != nil {
		panic("GET " + path + ": " + rec.Body.String())
	}
}

// activityDays is the activity's days in loc: days of them to now.
func (s *trackedStore) activityDays(loc *time.Location, days int) activityDays {
	var body activityDays
	s.activityGet(fmt.Sprintf("/api/activity?days=%d&tz=%s", days, url.QueryEscape(loc.String())), &body)
	return body
}

// wrappedYear is what the tests read of GET /api/wrapped.
type wrappedYear struct {
	BreakdownSince string `json:"breakdown_since"`
	Agents         []struct {
		Agent       string `json:"agent"`
		WorkSeconds int64  `json:"work_seconds"`
	} `json:"agents"`
	Projects []struct {
		Name        string `json:"name"`
		WorkSeconds int64  `json:"work_seconds"`
	} `json:"projects"`
}

func (y wrappedYear) agents() map[string]int64 {
	out := map[string]int64{}
	for _, a := range y.Agents {
		out[a.Agent] = a.WorkSeconds
	}
	return out
}

func (y wrappedYear) projects() map[string]int64 {
	out := map[string]int64{}
	for _, p := range y.Projects {
		out[p.Name] = p.WorkSeconds
	}
	return out
}

// wrapped is the year in review of year, in UTC.
func (s *trackedStore) wrapped(year int) wrappedYear {
	var body wrappedYear
	s.activityGet(fmt.Sprintf("/api/wrapped?year=%d", year), &body)
	return body
}

// close closes the store and the activity, as the hub does, and their
// database.
func (s *trackedStore) close() error {
	err := errors.Join(s.store.close(), s.activity.Close(), s.usage.Close())
	if s.storage != nil {
		err = errors.Join(err, s.storage.Close())
	}
	return err
}

func (s *trackedStore) flush() error {
	if s.storage == nil {
		return nil
	}
	return s.storage.db.Flush()
}

// kill closes the database as a hub that is killed leaves it.
func (s *trackedStore) kill() error {
	if s.storage == nil {
		return nil
	}
	return s.storage.db.Kill()
}

// storeOf is a store, or a trackedStore, for the tests' helpers.
type storeOf interface{ base() *store }

func (s *store) base() *store { return s }
