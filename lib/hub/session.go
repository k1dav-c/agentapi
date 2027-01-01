package hub

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/signinlimit"
)

// The browser's session: a cookie with the time it was issued, signed with
// the hub token and the sessions' epoch (session_epoch.go), which a
// changed token or "Sign out everywhere" invalidates. The hub refuses one
// older than sessionMaxAge itself, whatever the browser keeps.
// SameSite=Lax keeps other sites from sending it with a POST.
const (
	sessionCookie  = "agentapi_hub_session"
	sessionContext = "agentapi-hub-session-v2"
	sessionMaxAge  = 30 * 24 * time.Hour
	// sessionSkew is how far in the future an issue time may be, for a
	// clock that was set back.
	sessionSkew = 5 * time.Minute
)

// sessionValue is the cookie's value for a session issued at issued in
// epoch: "<unix seconds>.<hex(HMAC-SHA256(key=token, msg=sessionContext
// \n [epoch \n] unix seconds))>", the epoch left out while it is 0, as
// every cookie before 5.18 has it.
func (h *Hub) sessionValue(issued time.Time, epoch int64) string {
	unix := strconv.FormatInt(issued.Unix(), 10)
	return unix + "." + h.sessionMAC(unix, epoch)
}

func (h *Hub) sessionMAC(unix string, epoch int64) string {
	mac := hmac.New(sha256.New, []byte(h.config.Token))
	if epoch == 0 {
		mac.Write([]byte(sessionContext + "\n" + unix))
	} else {
		mac.Write([]byte(sessionContext + "\n" + strconv.FormatInt(epoch, 10) + "\n" + unix))
	}
	return hex.EncodeToString(mac.Sum(nil))
}

// validSession reports whether value is a session cookie the hub signed in
// the last sessionMaxAge, in the sessions' epoch now, and returns the
// context that ends when the epoch moves on. An older hub's cookie,
// without an issue time, isn't: its browser signs in again.
func (h *Hub) validSession(value string) (context.Context, bool) {
	unix, mac, ok := strings.Cut(value, ".")
	if !ok {
		return nil, false
	}
	epoch, ended := h.sessions.current()
	seconds, err := strconv.ParseInt(unix, 10, 64)
	if err != nil || !hmac.Equal([]byte(mac), []byte(h.sessionMAC(unix, epoch))) {
		return nil, false
	}
	age := h.clock.Now().Sub(time.Unix(seconds, 0))
	return ended, age < sessionMaxAge && age > -sessionSkew
}

// sessionIssued is when the session cookie r carries was issued, if it
// carries a valid one.
func (h *Hub) sessionIssued(r *http.Request) (time.Time, bool) {
	if h.config.NoToken {
		return time.Time{}, false
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return time.Time{}, false
	}
	if _, ok := h.validSession(c.Value); !ok {
		return time.Time{}, false
	}
	unix, _, _ := strings.Cut(c.Value, ".")
	seconds, _ := strconv.ParseInt(unix, 10, 64)
	return time.Unix(seconds, 0), true
}

// signedIn reports whether r carries the session cookie or the hub token;
// everyone is, on a hub without a token. It counts nothing: only
// DELETE /api/session asks it, which answers the same either way.
func (h *Hub) signedIn(r *http.Request) bool {
	return h.config.NoToken || h.cookieSession(r) != nil || h.bearerSignedIn(r)
}

// cookieSession is the context that ends with the epoch of the valid
// session cookie r carries; nil without one.
func (h *Hub) cookieSession(r *http.Request) context.Context {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	ended, ok := h.validSession(c.Value)
	if !ok {
		return nil
	}
	return ended
}

// authorize authenticates r for a route that takes a bearer token, which
// every such route does through it, so none forgets the limit on wrong
// tokens (lib/signinlimit). ok is whether r is signed in: on a hub without
// a token, with a valid session cookie (ended, the context that ends with
// its epoch; nil otherwise, as the hub token and a hub without one outlast
// it), or with the hub token as its bearer token.
//
// A bearer token counts only where it decides: with a session cookie the
// framed chat's own (an instance's token, which the proxy drops) is no
// guess at the hub's, and a hub without a token counts nothing. Otherwise
// a client over the limit gets 429 with Retry-After whatever it sends,
// and answered says authorize answered so; a bearer token that is neither
// the hub's nor one alsoRight takes (nil: none; POST /api/dispatch takes
// the dispatch token) counts toward the limit. A right one doesn't clear
// the count: only a sign-in does. A request without one isn't counted.
func (h *Hub) authorize(w http.ResponseWriter, r *http.Request, alsoRight func(*http.Request) bool) (ok bool, ended context.Context, answered bool) {
	if h.config.NoToken {
		return true, nil, false
	}
	if ended := h.cookieSession(r); ended != nil {
		return true, ended, false
	}
	if _, has := bearerToken(r); !has {
		return false, nil, false
	}
	ok = h.bearerSignedIn(r)
	client, limited := signinlimit.Client(r)
	if !limited {
		return ok, nil, false
	}
	now := h.clock.Now()
	if wait := h.signIns.RetryAfter(client, now); wait > 0 {
		signinlimit.Refuse(w, wait)
		return false, nil, true
	}
	if !ok && (alsoRight == nil || !alsoRight(r)) {
		h.signIns.Fail(client, now)
	}
	return ok, nil, false
}

// bearerSignedIn reports whether r sends the hub token as a bearer token.
func (h *Hub) bearerSignedIn(r *http.Request) bool {
	bearer, ok := bearerToken(r)
	return ok && !h.config.NoToken && hmac.Equal([]byte(bearer), []byte(h.config.Token))
}

func bearerToken(r *http.Request) (string, bool) {
	return strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// authorizeDispatch is authorize for POST /api/dispatch, which takes the
// dispatch token as well as the hub's: signedIn is whether r is signed in
// to the hub, the dispatch token aside (dispatch.Service.MountDispatch
// checks it).
func (h *Hub) authorizeDispatch(w http.ResponseWriter, r *http.Request) (signedIn, answered bool) {
	ok, _, answered := h.authorize(w, r, h.config.Dispatch.HasDispatchToken)
	return ok, answered
}

// requireSession lets through a request signed in; one with a session
// cookie ends when every browser is signed out (its event stream, a chat
// or terminal through the proxy).
func (h *Hub) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, ended, answered := h.authorize(w, r, nil)
		if answered {
			return
		}
		if !ok {
			jsonapi.WriteStatus(w, http.StatusUnauthorized, "sign in to the hub")
			return
		}
		if ended != nil {
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			stop := context.AfterFunc(ended, cancel)
			defer stop()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

// sessionBody is GET, POST and DELETE /api/session: whether the browser is
// signed in.
type sessionBody struct {
	Authenticated bool `json:"authenticated"`
}

// signInBody is POST /api/session.
type signInBody struct {
	Token string `json:"token"`
}

func (h *Hub) getSession(w http.ResponseWriter, r *http.Request) {
	// It would tell a guessed bearer token from a wrong one: authorize
	// counts it.
	ok, _, answered := h.authorize(w, r, nil)
	if answered {
		return
	}
	jsonapi.Write(w, http.StatusOK, sessionBody{Authenticated: ok})
}

func (h *Hub) createSession(w http.ResponseWriter, r *http.Request) {
	var body signInBody
	if err := jsonapi.ReadLimit(w, r, &body, 4<<10); err != nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "send {\"token\": ...}")
		return
	}
	if h.config.NoToken {
		jsonapi.Write(w, http.StatusOK, sessionBody{Authenticated: true})
		return
	}
	client, limited := signinlimit.Client(r)
	now := h.clock.Now()
	if limited {
		if wait := h.signIns.RetryAfter(client, now); wait > 0 {
			signinlimit.Refuse(w, wait)
			return
		}
	}
	if !hmac.Equal([]byte(body.Token), []byte(h.config.Token)) {
		if limited {
			h.signIns.Fail(client, now)
		}
		jsonapi.WriteStatus(w, http.StatusUnauthorized, "wrong token")
		return
	}
	if limited {
		h.signIns.Reset(client)
	}
	epoch, _ := h.sessions.current()
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: h.sessionValue(now, epoch), Path: "/", MaxAge: int(sessionMaxAge.Seconds()),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
	jsonapi.Write(w, http.StatusOK, sessionBody{Authenticated: true})
}

// signOutBody is DELETE /api/session, optionally: the browser's push
// subscription, which the hub stops pushing to with the sign-out.
type signOutBody struct {
	Endpoint string `json:"endpoint,omitempty" doc:"This browser's push endpoint: the hub stops pushing to it."`
}

// deleteSession signs the browser out; with {"endpoint"}, the hub stops
// pushing to it too, whether or not the browser's own unsubscribe gets
// through.
func (h *Hub) deleteSession(w http.ResponseWriter, r *http.Request) {
	var body signOutBody
	if r.ContentLength != 0 && jsonapi.ReadLimit(w, r, &body, 8<<10) == nil && body.Endpoint != "" && h.signedIn(r) {
		h.push.devices.remove(body.Endpoint)
	}
	clearSessionCookie(w)
	jsonapi.Write(w, http.StatusOK, sessionBody{Authenticated: false})
}

// clearSessionCookie has the browser forget its session cookie.
func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}
