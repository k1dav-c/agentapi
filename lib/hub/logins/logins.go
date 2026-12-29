package logins

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coder/quartz"
	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// The limits of what the hub keeps.
const (
	// MaxLogins is how many login tokens the hub keeps.
	MaxLogins = 50
	// MaxName is the longest name of one, in characters.
	MaxName = 60
	// maxToken is the longest token, in bytes.
	maxToken = 16 << 10
)

// DocLogins is the document of the hub's database the tokens are in, and
// version the one this hub writes.
const (
	DocLogins = "logins"
	version   = 1
)

// WireTypes are the bodies of the logins' routes, for the hub's schema.
var WireTypes = []reflect.Type{
	reflect.TypeFor[LoginsBody](),
	reflect.TypeFor[loginChange](),
	reflect.TypeFor[LoginsState](),
}

// LoginMachine is a machine that gets a login token.
type LoginMachine struct {
	Name string `json:"name"`
	// TakenAt is when an instance on it last got the token, since the hub
	// started.
	TakenAt *time.Time `json:"taken_at,omitempty" doc:"When a Tendyard on the machine last got the token, since the hub started; missing until one did."`
}

// LoginView is a login token as the hub's page sees it: without the token.
type LoginView struct {
	ID        string         `json:"id"`
	Name      string         `json:"name" doc:"What the user calls it, such as the account it is of."`
	Agent     string         `json:"agent" enum:"claude,codex" doc:"The agent it logs in."`
	ExpiresOn string         `json:"expires_on,omitempty" doc:"The last day the token works (YYYY-MM-DD, UTC), as the user entered it; the hub gives it to no machine after that."`
	Machines  []LoginMachine `json:"machines" nullable:"false" doc:"The machines that get it, by name."`
	UpdatedAt time.Time      `json:"updated_at"`
}

// LoginsBody is GET /api/logins.
type LoginsBody struct {
	Logins []LoginView `json:"logins" nullable:"false"`
}

// LoginExpiry is a login token in the browsers' stream.
type LoginExpiry struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Agent     string `json:"agent" enum:"claude,codex"`
	ExpiresOn string `json:"expires_on"`
}

// LoginsState is the logins event of the browsers' stream: the tokens with
// a last day, which the page reminds of before it comes.
type LoginsState struct {
	Expiring []LoginExpiry `json:"expiring" nullable:"false"`
}

// loginChange is POST /api/logins and PUT /api/logins/{id}.
type loginChange struct {
	Name  string `json:"name"`
	Agent string `json:"agent" enum:"claude,codex" doc:"The agent it logs in; PUT can't change it."`
	// Token nil keeps the token.
	Token     *string  `json:"token,omitempty" doc:"The token, which no answer returns; with PUT, missing keeps the one the hub has. White space in it, as a terminal's line breaks, is dropped."`
	ExpiresOn string   `json:"expires_on,omitempty" doc:"The last day the token works (YYYY-MM-DD); missing for unknown."`
	Machines  []string `json:"machines" nullable:"false" doc:"The machines that get it, which must have a key of their own."`
}

// kept is a login token as the document keeps it.
type kept struct {
	hublogin.Login
	Machines  []string  `json:"machines"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Config is what the logins work with.
type Config struct {
	// DB is the hub's database; nil keeps the tokens in memory.
	DB *hubdb.DB
	// HasKey says whether a machine signs with a key of its own.
	HasKey func(machine string) bool
	Logger *slog.Logger
	Clock  quartz.Clock
}

// Service is the hub's login tokens.
type Service struct {
	config Config

	mu   sync.Mutex
	list []kept
	// taken is when each machine last got a token, by the token's ID and
	// the machine.
	taken  map[string]map[string]time.Time
	notify func()
}

// New returns the login tokens config.DB keeps.
func New(config Config) (*Service, error) {
	s := &Service{config: config, taken: map[string]map[string]time.Time{}, notify: func() {}}
	var stored struct {
		Logins []kept `json:"logins"`
	}
	if _, err := hubdb.LoadDocument(config.DB, DocLogins, version, &stored, false); err != nil {
		return nil, err
	}
	s.list = stored.Logins
	return s, nil
}

// Notify has the service call notify after each change; it must not block.
// Called before the service is used.
func (s *Service) Notify(notify func()) { s.notify = notify }

// Mount adds the logins' routes for signed-in browsers.
func (s *Service) Mount(r chi.Router) {
	r.Get("/api/logins", s.get)
	r.Post("/api/logins", s.create)
	r.Put("/api/logins/{id}", s.update)
	r.Delete("/api/logins/{id}", s.remove)
}

// For is what machine gets, which the caller checked signed with a key of
// its own: the tokens it was picked for that still work.
func (s *Service) For(machine string) []hublogin.Login {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.config.Clock.Now()
	var out []hublogin.Login
	for _, l := range s.list {
		if !slices.Contains(l.Machines, machine) || hublogin.Expired(l.ExpiresOn, now) {
			continue
		}
		out = append(out, l.Login)
		if s.taken[l.ID] == nil {
			s.taken[l.ID] = map[string]time.Time{}
		}
		s.taken[l.ID][machine] = now
	}
	return out
}

// Forget takes every token from machine, whose key was revoked.
func (s *Service) Forget(machine string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := slices.Clone(s.list)
	changed := false
	for i, l := range list {
		if slices.Contains(l.Machines, machine) {
			list[i].Machines = slices.DeleteFunc(slices.Clone(l.Machines), func(name string) bool { return name == machine })
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.saveLocked(list)
}

// State is the logins event.
func (s *Service) State() LoginsState {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := LoginsState{Expiring: []LoginExpiry{}}
	for _, l := range s.list {
		if l.ExpiresOn != "" {
			state.Expiring = append(state.Expiring, LoginExpiry{ID: l.ID, Name: l.Name, Agent: string(l.Agent), ExpiresOn: l.ExpiresOn})
		}
	}
	return state
}

// saveLocked keeps list at once, and then takes it over.
func (s *Service) saveLocked(list []kept) error {
	data, err := json.Marshal(map[string]any{"logins": list})
	if err != nil {
		return err
	}
	if err := hubdb.SaveDocument(s.config.DB, DocLogins, version, data); err != nil {
		return err
	}
	s.list = list
	s.notify()
	return nil
}

func (s *Service) viewLocked(l kept) LoginView {
	view := LoginView{ID: l.ID, Name: l.Name, Agent: string(l.Agent), ExpiresOn: l.ExpiresOn, Machines: []LoginMachine{}, UpdatedAt: l.UpdatedAt}
	for _, name := range l.Machines {
		machine := LoginMachine{Name: name}
		if at, ok := s.taken[l.ID][name]; ok {
			machine.TakenAt = &at
		}
		view.Machines = append(view.Machines, machine)
	}
	return view
}

// refusal is a change the hub refuses, with its status.
type refusal struct {
	status int
	reason string
}

func (r *refusal) Error() string { return r.reason }

func refuse(status int, format string, args ...any) error {
	return &refusal{status: status, reason: fmt.Sprintf(format, args...)}
}

// apply returns l with change, checked against the other tokens.
func (s *Service) apply(l kept, change loginChange, others []kept) (kept, error) {
	l.Name = strings.TrimSpace(change.Name)
	if l.Name == "" || utf8.RuneCountInString(l.Name) > MaxName {
		return l, refuse(http.StatusBadRequest, "the name must have 1 to %d characters", MaxName)
	}
	if change.Token != nil {
		token, err := cleanToken(l.Agent, *change.Token)
		if err != nil {
			return l, err
		}
		l.Token = token
	}
	if l.Token == "" {
		return l, refuse(http.StatusBadRequest, "send the token")
	}
	if change.ExpiresOn != "" {
		if _, err := time.Parse(time.DateOnly, change.ExpiresOn); err != nil {
			return l, refuse(http.StatusBadRequest, "expires_on must be a day, as 2027-12-29")
		}
		if change.ExpiresOn != l.ExpiresOn && hublogin.Expired(change.ExpiresOn, s.config.Clock.Now()) {
			return l, refuse(http.StatusBadRequest, "%s is over: the token wouldn't work any more", change.ExpiresOn)
		}
	}
	l.ExpiresOn = change.ExpiresOn
	machines := slices.Compact(slices.Sorted(slices.Values(change.Machines)))
	for _, name := range machines {
		if !s.config.HasKey(name) {
			return l, refuse(http.StatusBadRequest, "%s has no key of its own; join it again with a join code first", name)
		}
		if i := slices.IndexFunc(others, func(o kept) bool { return o.Agent == l.Agent && slices.Contains(o.Machines, name) }); i >= 0 {
			return l, refuse(http.StatusConflict, "%s already gets %q; a machine takes one token per agent", name, others[i].Name)
		}
	}
	l.Machines = machines
	l.UpdatedAt = s.config.Clock.Now()
	return l, nil
}

// cleanToken returns token without white space, which a terminal's line
// breaks leave in a copied one, or why it can't be a login token of
// agent's: an API key and an auth file are common mistakes.
func cleanToken(agent instanceapi.AgentType, token string) (string, error) {
	if strings.HasPrefix(strings.TrimSpace(token), "{") {
		return "", refuse(http.StatusBadRequest, "that is a login file; machines can't share one. Enter a token instead")
	}
	token = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, token)
	switch {
	case token == "":
		return "", refuse(http.StatusBadRequest, "send the token")
	case len(token) > maxToken:
		return "", refuse(http.StatusBadRequest, "the token is too long")
	case strings.ContainsFunc(token, func(r rune) bool { return r < '!' || r > '~' }):
		return "", refuse(http.StatusBadRequest, "the token has characters no token has")
	case agent == instanceapi.AgentTypeClaude && strings.HasPrefix(token, "sk-ant-api"),
		agent == instanceapi.AgentTypeCodex && strings.HasPrefix(token, "sk-"):
		return "", refuse(http.StatusBadRequest, "that is an API key, not a login token")
	}
	return token, nil
}

func (s *Service) get(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	body := LoginsBody{Logins: []LoginView{}}
	for _, l := range s.list {
		body.Logins = append(body.Logins, s.viewLocked(l))
	}
	s.mu.Unlock()
	jsonapi.Write(w, http.StatusOK, body)
}

// create keeps a new token (POST /api/logins), which its machines get
// within a minute.
func (s *Service) create(w http.ResponseWriter, r *http.Request) {
	change, ok := s.read(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	agent := instanceapi.AgentType(change.Agent)
	if !hublogin.Supports(agent) {
		s.answer(w, refuse(http.StatusBadRequest, "agent must be claude or codex"))
		return
	}
	if len(s.list) >= MaxLogins {
		s.answer(w, refuse(http.StatusBadRequest, "the hub keeps at most %d login tokens", MaxLogins))
		return
	}
	login, err := s.apply(kept{Login: hublogin.Login{ID: rand.Text(), Agent: agent}}, change, s.list)
	if err == nil {
		err = s.saveLocked(append(slices.Clone(s.list), login))
	}
	if err != nil {
		s.answer(w, err)
		return
	}
	s.config.Logger.Info("Keeping a login token", "name", login.Name, "agent", login.Agent, "machines", login.Machines)
	jsonapi.Write(w, http.StatusCreated, s.viewLocked(login))
}

// update changes a token's name, last day and machines, and the token
// itself when it sends one (PUT /api/logins/{id}).
func (s *Service) update(w http.ResponseWriter, r *http.Request) {
	change, ok := s.read(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexLocked(r)
	if i < 0 {
		s.answer(w, refuse(http.StatusNotFound, "the hub has no such login token"))
		return
	}
	if change.Agent != "" && change.Agent != string(s.list[i].Agent) {
		s.answer(w, refuse(http.StatusBadRequest, "a token's agent can't change; add another token"))
		return
	}
	login, err := s.apply(s.list[i], change, slices.Delete(slices.Clone(s.list), i, i+1))
	if err == nil {
		list := slices.Clone(s.list)
		list[i] = login
		err = s.saveLocked(list)
	}
	if err != nil {
		s.answer(w, err)
		return
	}
	if change.Token != nil {
		// Nobody took the new one yet.
		delete(s.taken, login.ID)
	} else {
		maps.DeleteFunc(s.taken[login.ID], func(name string, _ time.Time) bool { return !slices.Contains(login.Machines, name) })
	}
	s.config.Logger.Info("Changed a login token", "name", login.Name, "agent", login.Agent, "machines", login.Machines, "replaced", change.Token != nil)
	jsonapi.Write(w, http.StatusOK, s.viewLocked(login))
}

// remove drops a token (DELETE /api/logins/{id}). Its service still takes
// it, and agents that run on it keep it until they start again.
func (s *Service) remove(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexLocked(r)
	if i < 0 {
		s.answer(w, refuse(http.StatusNotFound, "the hub has no such login token"))
		return
	}
	login := s.list[i]
	if err := s.saveLocked(slices.Delete(slices.Clone(s.list), i, i+1)); err != nil {
		s.answer(w, err)
		return
	}
	delete(s.taken, login.ID)
	s.config.Logger.Info("Removed a login token", "name", login.Name, "agent", login.Agent)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) indexLocked(r *http.Request) int {
	id := chi.URLParam(r, "id")
	return slices.IndexFunc(s.list, func(l kept) bool { return l.ID == id })
}

func (s *Service) read(w http.ResponseWriter, r *http.Request) (loginChange, bool) {
	var change loginChange
	if err := jsonapi.ReadLimit(w, r, &change, 64<<10); err != nil || change.Machines == nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, `send {"name": ..., "agent": "claude" or "codex", "token": ..., "expires_on": ..., "machines": [...]}`)
		return change, false
	}
	return change, true
}

// answer writes why a change failed.
func (s *Service) answer(w http.ResponseWriter, err error) {
	var refused *refusal
	if errors.As(err, &refused) {
		jsonapi.WriteStatus(w, refused.status, refused.reason)
		return
	}
	s.config.Logger.Error("Failed to keep the login tokens", "error", err)
	jsonapi.WriteStatus(w, http.StatusInternalServerError, "failed to keep the login tokens")
}
