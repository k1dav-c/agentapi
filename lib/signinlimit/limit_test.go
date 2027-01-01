package signinlimit

import (
	"fmt"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Ten wrong tokens in ten minutes refuse the client until the oldest
// leaves the window, the right token too; the right token clears the
// count. Clients count apart, an IPv6 one by its /64.
func TestSignInLimiter(t *testing.T) {
	l := New()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	a, b := netip.MustParsePrefix("192.0.2.1/32"), netip.MustParsePrefix("192.0.2.2/32")
	for i := range MaxFailures {
		assert.Zero(t, l.RetryAfter(a, now), "failure %d", i)
		l.Fail(a, now.Add(time.Duration(i)*time.Second))
	}
	at := now.Add(MaxFailures * time.Second)
	assert.Equal(t, Window-MaxFailures*time.Second, l.RetryAfter(a, at))
	assert.Zero(t, l.RetryAfter(b, at), "another client")
	assert.Zero(t, l.RetryAfter(a, now.Add(Window)), "the oldest left the window")
	l.Reset(a)
	assert.Zero(t, l.RetryAfter(a, at))

	key := func(remote string) netip.Prefix {
		k, ok := Client(&http.Request{RemoteAddr: remote})
		require.True(t, ok, remote)
		return k
	}
	assert.Equal(t, key("[2001:db8:1:2::1]:5000"), key("[2001:db8:1:2:ffff::9]:6000"), "one /64")
	assert.NotEqual(t, key("[2001:db8:1:2::1]:5000"), key("[2001:db8:1:3::1]:5000"))
	assert.Equal(t, key("192.0.2.1:1"), key("[::ffff:192.0.2.1]:2"))
	_, ok := Client(&http.Request{RemoteAddr: "@"})
	assert.False(t, ok)
}

// The limiter counts at most maxClients clients: the ones whose
// failures left the window go first, then the one that failed least
// recently.
func TestSignInLimiterIsBounded(t *testing.T) {
	l := New()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	for i := range maxClients + 100 {
		l.Fail(netip.MustParsePrefix(fmt.Sprintf("10.%d.%d.%d/32", i>>16&255, i>>8&255, i&255)), now.Add(time.Duration(i)*time.Millisecond))
	}
	assert.LessOrEqual(t, len(l.failures), maxClients)
	_, kept := l.failures[netip.MustParsePrefix("10.0.0.0/32")]
	assert.False(t, kept, "the least recent went")
	l.Fail(netip.MustParsePrefix("192.0.2.9/32"), now.Add(time.Hour))
	assert.Len(t, l.failures, 1, "those out of the window went")
}
