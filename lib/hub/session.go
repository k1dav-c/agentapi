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

	"github.com/coder/agentapi/lib/hub/internal/hubkit"
	"github.com/coder/agentapi/lib/jsonapi"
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
// everyone is, on a hub without a token.
func (h *Hub) signedIn(r *http.Request) bool {
	ok, _ := h.authenticate(r)
	return ok
}

// authenticate reports whether r is signed in, and for a session cookie
// the context that ends with the session's epoch (nil otherwise: the hub
// token and a hub without one outlast it).
func (h *Hub) authenticate(r *http.Request) (bool, context.Context) {
	if h.config.NoToken {
		return true, nil
	}
	if c, err := r.Cookie(sessionCookie); err == nil {
		if ended, ok := h.validSession(c.Value); ok {
			return true, ended
		}
	}
	return h.bearerSignedIn(r), nil
}

// bearerSignedIn reports whether r sends the hub token as a bearer token.
func (h *Hub) bearerSignedIn(r *http.Request) bool {
	bearer, ok := bearerToken(r)
	return ok && !h.config.NoToken && hmac.Equal([]byte(bearer), []byte(h.config.Token))
}

func bearerToken(r *http.Request) (string, bool) {
	return strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// checkBearer counts a wrong bearer token toward its client's limit
// (signin_limit.go), and answers 429 for a client over it that sends one;
// it reports whether it answered. A request without a bearer token isn't
// counted or refused.
func (h *Hub) checkBearer(w http.ResponseWriter, r *http.Request) bool {
	return h.limitBearer(w, r, h.bearerSignedIn)
}

// limitBearer is checkBearer with right deciding which bearer tokens are
// right: POST /api/dispatch takes the dispatch token as well as the hub's.
func (h *Hub) limitBearer(w http.ResponseWriter, r *http.Request, right func(*http.Request) bool) bool {
	if _, ok := bearerToken(r); !ok || h.config.NoToken {
		return false
	}
	client, ok := clientKey(r)
	if !ok {
		return false
	}
	now := h.clock.Now()
	if wait := h.signIns.retryAfter(client, now); wait > 0 {
		refuseLimited(w, wait)
		return true
	}
	if !right(r) {
		h.signIns.fail(client, now)
	}
	return false
}

// limitDispatch counts a wrong bearer token on POST /api/dispatch, which
// takes the dispatch token or the hub's, toward its client's limit, as
// checkBearer does: a client over it gets 429 whichever it sends, and a
// right one doesn't clear the count (only a sign-in does). With a session
// cookie the bearer token decides nothing there either, so it isn't
// counted.
func (h *Hub) limitDispatch(next http.Handler) http.Handler {
	right := func(r *http.Request) bool {
		return h.config.Dispatch.HasDispatchToken(r) || h.bearerSignedIn(r)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ended := h.authenticate(r); ended == nil && h.limitBearer(w, r, right) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireSession lets through a request signed in; one with a session
// cookie ends when every browser is signed out (its event stream, a chat
// or terminal through the proxy).
func (h *Hub) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, ended := h.authenticate(r)
		// A bearer token counts only where it decides: with a session
		// cookie, the framed chat's own (an instance's token, which the
		// proxy drops) is no guess at the hub's.
		if ended == nil && h.checkBearer(w, r) {
			return
		}
		if !ok {
			hubkit.WriteError(w, http.StatusUnauthorized, "sign in to the hub")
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
	ok, ended := h.authenticate(r)
	// It would tell a guessed bearer token from a wrong one.
	if ended == nil && h.checkBearer(w, r) {
		return
	}
	jsonapi.Write(w, http.StatusOK, sessionBody{Authenticated: ok})
}

func (h *Hub) createSession(w http.ResponseWriter, r *http.Request) {
	var body signInBody
	if err := jsonapi.ReadLimit(w, r, &body, 4<<10); err != nil {
		hubkit.WriteError(w, http.StatusBadRequest, "send {\"token\": ...}")
		return
	}
	if h.config.NoToken {
		jsonapi.Write(w, http.StatusOK, sessionBody{Authenticated: true})
		return
	}
	client, limited := clientKey(r)
	now := h.clock.Now()
	if limited {
		if wait := h.signIns.retryAfter(client, now); wait > 0 {
			refuseLimited(w, wait)
			return
		}
	}
	if !hmac.Equal([]byte(body.Token), []byte(h.config.Token)) {
		if limited {
			h.signIns.fail(client, now)
		}
		hubkit.WriteError(w, http.StatusUnauthorized, "wrong token")
		return
	}
	if limited {
		h.signIns.reset(client)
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
