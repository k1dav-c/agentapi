package hublogin

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/hubsync"
	"github.com/coder/agentapi/lib/instanceapi"
)

// SyncPath is the hub's route where a Tendyard gets its machine's login
// tokens: a request signed with the machine's key.
const SyncPath = "/api/logins/sync"

var route = hubsync.Route{Path: SyncPath, Event: "logins.sync", Info: "agentapi logins sync", What: "login tokens"}

// variables are the environment variables that log an agent in with a
// token, by agent type: the agents a login can be for.
var variables = map[instanceapi.AgentType]string{ //nolint:exhaustive // The others have no such token.
	instanceapi.AgentTypeClaude: "CLAUDE_CODE_OAUTH_TOKEN",
	instanceapi.AgentTypeCodex:  "CODEX_ACCESS_TOKEN",
}

// Supports reports whether a login token can log agent in.
func Supports(agent instanceapi.AgentType) bool { return variables[agent] != "" }

// Login is a login token of the hub's.
type Login struct {
	ID    string                `json:"id"`
	Name  string                `json:"name"`
	Agent instanceapi.AgentType `json:"agent"`
	Token string                `json:"token"`
	// ExpiresOn is the last day the token works (2006-01-02); empty when
	// the user didn't say.
	ExpiresOn string `json:"expires_on,omitempty"`
}

// Env is the variable that starts the agent on the token; none for nil.
func (l *Login) Env() []string {
	if l == nil {
		return nil
	}
	return []string{variables[l.Agent] + "=" + l.Token}
}

// Expired reports whether expiresOn, the last day a token works, is over
// at now; never for "" or what isn't a day.
func Expired(expiresOn string, now time.Time) bool {
	day, err := time.Parse(time.DateOnly, expiresOn)
	return err == nil && !now.Before(day.AddDate(0, 0, 1))
}

// AnswerSync is the hub's answer to a sync request with nonce, signed with
// secret.
func AnswerSync(secret, nonce string, logins []Login) (hubsync.Response, error) {
	if logins == nil {
		logins = []Login{}
	}
	plain, err := json.Marshal(logins)
	if err != nil {
		return hubsync.Response{}, err
	}
	return hubsync.Answer(secret, route.Info, nonce, plain)
}

// Open reads what AnswerSync sealed with secret.
func Open(secret, sealed string) ([]Login, error) {
	plain, err := hubsync.Open(secret, route.Info, sealed)
	if err != nil {
		return nil, err
	}
	var logins []Login
	return logins, json.Unmarshal(plain, &logins)
}

// refusedWait is how long a token its service refused isn't tried again.
const refusedWait = 5 * time.Minute

// Source is the hub's login token for one agent type. A nil Source has
// none. It is safe for concurrent use.
type Source struct {
	agent instanceapi.AgentType
	now   func() time.Time

	mu    sync.Mutex
	login *Login
	// using is the token the agent runs on, nil on a login of its own.
	using *Login
	// refused is the token the agent's service refused last, at
	// refusedAt.
	refused   string
	refusedAt time.Time
}

// NewSource returns the source of agent's token; nil for an agent without
// such tokens. now is the time; nil is time.Now.
func NewSource(agent instanceapi.AgentType, now func() time.Time) *Source {
	if !Supports(agent) {
		return nil
	}
	if now == nil {
		now = time.Now
	}
	return &Source{agent: agent, now: now}
}

// CachePath is where the hub's answer is kept for the next start:
// hub-logins.json beside the config file; empty without one.
func CachePath(configPath string) string {
	if configPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(configPath), "hub-logins.json")
}

// Sync keeps s the tokens of the hub hub names (provider.JoinedHub.Hub),
// kept at cachePath.
func (s *Source) Sync(hub func() (url, secret string), cachePath string, logger *slog.Logger) *hubsync.Sync {
	return &hubsync.Sync{
		Route: route, Hub: hub, Logger: logger, CachePath: cachePath,
		Set: func(answer []byte, _ bool) error {
			var logins []Login
			if answer != nil {
				if err := json.Unmarshal(answer, &logins); err != nil {
					return err
				}
			}
			s.Set(logins)
			return nil
		},
	}
}

// Set takes the hub's tokens for the machine: the agent's is the first of
// its type.
func (s *Source) Set(logins []Login) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.login = nil
	if i := slices.IndexFunc(logins, func(l Login) bool { return l.Agent == s.agent && l.Token != "" }); i >= 0 {
		login := logins[i]
		s.login = &login
	}
}

// Take returns the token to start the agent on, once its CLI said it isn't
// logged in: nil without one that works. refused is then the one its
// service refused, if that is why.
func (s *Source) Take() (login, refused *Login) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.login == nil || Expired(s.login.ExpiresOn, s.now()):
		return nil, nil
	case s.login.Token == s.refused && s.now().Sub(s.refusedAt) < refusedWait:
		return nil, s.login
	}
	return s.login, nil
}

// Using records what the agent starts on: a token of Take's, or nil, a
// login of its own.
func (s *Source) Using(login *Login) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.using = login
}

// Refused records that the agent's service refused login.
func (s *Source) Refused(login *Login) {
	if s == nil || login == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refused, s.refusedAt = login.Token, s.now()
}

// Env is the variable of the token the agent runs on, for another run of
// its CLI (lib/gitdraft); none on a login of its own.
func (s *Source) Env() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.using.Env()
}
