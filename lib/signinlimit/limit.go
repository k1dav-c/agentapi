package signinlimit

import (
	"math"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/jsonapi"
)

// Someone who reaches a server could guess its token at the network's
// speed. It counts each client's wrong tokens, and refuses
// a client with MaxFailures of them in Window (429, with
// Retry-After) until the oldest leaves the window, whatever it sends: a
// right token doesn't get it through while it is refused. A sign-in with
// the right token clears its count. The client is the address the
// connection comes from (it trusts no X-Forwarded-For), an IPv6
// address with its /64, which one machine usually has whole; behind a
// reverse proxy every browser shares the proxy's.
const (
	MaxFailures = 10
	Window      = 10 * time.Minute
	// maxClients bounds the clients it counts: past it, those
	// whose failures left the window go, then the one that failed least
	// recently.
	maxClients = 4096
)

// Limiter counts the clients' wrong tokens.
type Limiter struct {
	mu sync.Mutex
	// failures are each client's wrong tokens in the window, oldest first.
	failures map[netip.Prefix][]time.Time
}

// New returns a limiter that counted nothing.
func New() *Limiter {
	return &Limiter{failures: map[netip.Prefix][]time.Time{}}
}

// Client is who r comes from, for the limiter: its connection's
// address, an IPv6 one's /64. ok is false for an address that doesn't
// parse (a test's, or a unix socket's), which is never limited.
func Client(r *http.Request) (netip.Prefix, bool) {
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

// RetryAfter is how long the client must wait before it may try a token
// again at now; zero when it may now.
func (l *Limiter) RetryAfter(client netip.Prefix, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	failures := l.recentLocked(client, now)
	if len(failures) < MaxFailures {
		return 0
	}
	return failures[len(failures)-MaxFailures].Add(Window).Sub(now)
}

// Failures is how many wrong tokens of the client it counts.
func (l *Limiter) Failures(client netip.Prefix) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.failures[client])
}

// Fail counts a wrong token of the client at now.
func (l *Limiter) Fail(client netip.Prefix, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	failures := l.recentLocked(client, now)
	if failures == nil && len(l.failures) >= maxClients {
		l.makeRoomLocked(now)
	}
	failures = append(failures, now)
	if len(failures) > MaxFailures {
		failures = slices.Delete(failures, 0, len(failures)-MaxFailures)
	}
	l.failures[client] = failures
}

// Reset clears the client's count, after it signed in.
func (l *Limiter) Reset(client netip.Prefix) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, client)
}

// recentLocked is the client's failures still in the window at now,
// forgetting the others. Caller holds l.mu.
func (l *Limiter) recentLocked(client netip.Prefix, now time.Time) []time.Time {
	failures := l.failures[client]
	i := 0
	for i < len(failures) && !now.Before(failures[i].Add(Window)) {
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
func (l *Limiter) makeRoomLocked(now time.Time) {
	var oldest netip.Prefix
	oldestAt := time.Time{}
	for client, failures := range l.failures {
		last := failures[len(failures)-1]
		if !now.Before(last.Add(Window)) {
			delete(l.failures, client)
			continue
		}
		if oldestAt.IsZero() || last.Before(oldestAt) {
			oldest, oldestAt = client, last
		}
	}
	if len(l.failures) >= maxClients {
		delete(l.failures, oldest)
	}
}

// Refuse answers 429 for a client that must wait wait, with
// Retry-After in whole seconds, rounded up.
func Refuse(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	jsonapi.WriteStatus(w, http.StatusTooManyRequests, "too many wrong tokens from this address: try again in "+wait.Round(time.Second).String())
}
