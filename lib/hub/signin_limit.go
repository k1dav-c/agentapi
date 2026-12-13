package hub

import (
	"math"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/hub/internal/hubkit"
)

// Signing in takes the hub token, and so does a request with it as a
// bearer token, and POST /api/dispatch takes the dispatch token too:
// someone who reaches the hub could guess them at the network's speed. The hub counts each client's wrong tokens, and refuses
// a client with signInMaxFailures of them in signInWindow (429, with
// Retry-After) until the oldest leaves the window, whatever it sends: a
// right token doesn't get it through while it is refused. A sign-in with
// the right token clears its count. The client is the address the
// connection comes from (the hub trusts no X-Forwarded-For), an IPv6
// address with its /64, which one machine usually has whole; behind a
// reverse proxy every browser shares the proxy's.
const (
	signInMaxFailures = 10
	signInWindow      = 10 * time.Minute
	// signInMaxClients bounds the clients the hub counts: past it, those
	// whose failures left the window go, then the one that failed least
	// recently.
	signInMaxClients = 4096
)

// signInLimiter counts the clients' wrong tokens.
type signInLimiter struct {
	mu sync.Mutex
	// failures are each client's wrong tokens in the window, oldest first.
	failures map[netip.Prefix][]time.Time
}

func newSignInLimiter() *signInLimiter {
	return &signInLimiter{failures: map[netip.Prefix][]time.Time{}}
}

// clientKey is who r comes from, for the limiter: its connection's
// address, an IPv6 one's /64. ok is false for an address that doesn't
// parse (a test's, or a unix socket's), which is never limited.
func clientKey(r *http.Request) (netip.Prefix, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Prefix{}, false
	}
	addr = addr.Unmap().WithZone("")
	bits := 32
	if addr.Is6() {
		bits = 64
	}
	prefix, err := addr.Prefix(bits)
	return prefix, err == nil
}

// retryAfter is how long the client must wait before it may try a token
// again at now; zero when it may now.
func (l *signInLimiter) retryAfter(client netip.Prefix, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	failures := l.recentLocked(client, now)
	if len(failures) < signInMaxFailures {
		return 0
	}
	return failures[len(failures)-signInMaxFailures].Add(signInWindow).Sub(now)
}

// fail counts a wrong token of the client at now.
func (l *signInLimiter) fail(client netip.Prefix, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	failures := l.recentLocked(client, now)
	if failures == nil && len(l.failures) >= signInMaxClients {
		l.makeRoomLocked(now)
	}
	failures = append(failures, now)
	if len(failures) > signInMaxFailures {
		failures = slices.Delete(failures, 0, len(failures)-signInMaxFailures)
	}
	l.failures[client] = failures
}

// reset clears the client's count, after it signed in.
func (l *signInLimiter) reset(client netip.Prefix) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, client)
}

// recentLocked is the client's failures still in the window at now,
// forgetting the others. Caller holds l.mu.
func (l *signInLimiter) recentLocked(client netip.Prefix, now time.Time) []time.Time {
	failures := l.failures[client]
	i := 0
	for i < len(failures) && !now.Before(failures[i].Add(signInWindow)) {
		i++
	}
	if i == len(failures) {
		delete(l.failures, client)
		return nil
	}
	failures = failures[i:]
	l.failures[client] = failures
	return failures
}

// makeRoomLocked forgets the clients whose failures all left the window,
// or else the one that failed least recently. Caller holds l.mu.
func (l *signInLimiter) makeRoomLocked(now time.Time) {
	var oldest netip.Prefix
	oldestAt := time.Time{}
	for client, failures := range l.failures {
		last := failures[len(failures)-1]
		if !now.Before(last.Add(signInWindow)) {
			delete(l.failures, client)
			continue
		}
		if oldestAt.IsZero() || last.Before(oldestAt) {
			oldest, oldestAt = client, last
		}
	}
	if len(l.failures) >= signInMaxClients {
		delete(l.failures, oldest)
	}
}

// refuseLimited answers 429 for a client that must wait wait, with
// Retry-After in whole seconds, rounded up.
func refuseLimited(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	hubkit.WriteError(w, http.StatusTooManyRequests, "too many wrong tokens from this address: try again in "+wait.Round(time.Second).String())
}
