package hub

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"sync"

	"github.com/coder/agentapi/lib/hub/internal/hubkit"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/jsonapi"
)

// A session cookie can't be taken back one by one: the hub keeps no list
// of them. "Sign out everywhere" (POST /api/session/revoke-all) moves the
// sessions' epoch on instead, which every cookie's signature covers, so
// every cookie issued before stops working at once, the caller's too,
// without a new --token: the hub token, which bearer requests and the
// push devices' token_id use, stays. It also ends what those cookies
// keep open (the browsers' event streams, the proxied chats and
// terminals) and the push devices their sessions renewed, which would go
// on getting notifications. The epoch is kept in the hub's database, so a
// restart doesn't bring the old cookies back.

// metaSessionEpoch is the meta key of the sessions' epoch; none is 0, the
// epoch of every cookie before 5.18.
const metaSessionEpoch = "session_epoch"

// sessionEpoch is the sessions' epoch, and a context that ends when it
// moves on.
type sessionEpoch struct {
	db *hubdb.DB

	mu     sync.Mutex
	epoch  int64
	ctx    context.Context
	cancel context.CancelFunc
}

// newSessionEpoch reads the epoch db keeps (nil keeps it in memory).
func newSessionEpoch(db *hubdb.DB) (*sessionEpoch, error) {
	s := &sessionEpoch{db: db}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	if db == nil {
		return s, nil
	}
	value, err := hubdb.GetMeta(db.SQL(), metaSessionEpoch)
	if err != nil {
		return nil, fmt.Errorf("the hub's database %s: read the sessions' epoch: %w", db.Path(), err)
	}
	if value != "" {
		if s.epoch, err = strconv.ParseInt(value, 10, 64); err != nil {
			return nil, fmt.Errorf("the hub's database %s: the sessions' epoch %q: %w", db.Path(), value, err)
		}
	}
	return s, nil
}

// current is the epoch, and the context that ends when it moves on.
func (s *sessionEpoch) current() (int64, context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch, s.ctx
}

// advance moves the epoch on, kept in the database first; the requests
// of the sessions before end.
func (s *sessionEpoch) advance() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.epoch + 1
	if s.db != nil {
		err := s.db.Update(func(tx *sql.Tx) error {
			return hubdb.PutMeta(tx, metaSessionEpoch, strconv.FormatInt(next, 10))
		})
		if err != nil {
			return err
		}
	}
	s.epoch = next
	s.cancel()
	s.ctx, s.cancel = context.WithCancel(context.Background())
	return nil
}

// revokeSessionsBody is the answer of POST /api/session/revoke-all.
type revokeSessionsBody struct {
	// Authenticated is false: the caller's session ended too, unless it
	// sent the hub token as a bearer token, which still works.
	Authenticated bool `json:"authenticated"`
	// EndedDevices is how many push devices stopped with their sessions.
	EndedDevices int `json:"ended_devices" doc:"How many push devices whose sessions ended the hub stopped pushing to."`
}

// revokeSessions signs every browser out (POST /api/session/revoke-all):
// the sessions' epoch moves on, so no cookie issued before works, and the
// push devices their sessions renewed stop. The hub token, and bearer
// requests with it, are unaffected.
func (h *Hub) revokeSessions(w http.ResponseWriter, r *http.Request) {
	if h.config.NoToken {
		hubkit.WriteError(w, http.StatusConflict, "this hub has no token (--no-token), so no sessions to end")
		return
	}
	if err := h.sessions.advance(); err != nil {
		h.logger.Error("Failed to keep the sessions' new epoch; every session stays", "error", err)
		hubkit.WriteError(w, http.StatusInternalServerError, "the hub couldn't keep the change: "+err.Error())
		return
	}
	ended := h.push.devices.endSessions()
	h.logger.Warn("Signed every browser out", "from", r.RemoteAddr, "push_devices_ended", ended)
	clearSessionCookie(w)
	jsonapi.Write(w, http.StatusOK, revokeSessionsBody{Authenticated: h.bearerSignedIn(r), EndedDevices: ended})
}
