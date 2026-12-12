package dispatch

import (
	"context"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// An answer counts for a while: a minute for one machine, ten seconds for
// two. Lookups of the same names at once share one.
func TestMachinesCache(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	m := newMachines(func() time.Time { return now })
	var lookups atomic.Int32
	addrs := map[string][]netip.Addr{
		"launcher.lan": {netip.MustParseAddr("192.0.2.1")},
		"other.lan":    {netip.MustParseAddr("192.0.2.9")},
	}
	release := make(chan struct{})
	m.lookup = func(_ context.Context, host string) []netip.Addr {
		if ip, err := netip.ParseAddr(host); err == nil {
			return []netip.Addr{ip}
		}
		lookups.Add(1)
		<-release
		return addrs[host]
	}
	ctx := t.Context()

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { assert.True(t, m.same(ctx, "http://launcher.lan:3291", "http://192.0.2.1:4100")) })
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	assert.EqualValues(t, 1, lookups.Load(), "one lookup for all")

	now = now.Add(sameMachineTTL - time.Second)
	assert.True(t, m.same(ctx, "http://launcher.lan:3291", "http://192.0.2.1:4100"))
	assert.EqualValues(t, 1, lookups.Load(), "kept")
	now = now.Add(time.Second)
	assert.True(t, m.same(ctx, "http://LAUNCHER.lan:3291", "http://192.0.2.1:4200"))
	assert.EqualValues(t, 2, lookups.Load(), "expired; the port and case don't matter")

	assert.False(t, m.same(ctx, "http://other.lan:3291", "http://192.0.2.1:4100"))
	now = now.Add(otherMachineTTL - time.Second)
	assert.False(t, m.same(ctx, "http://other.lan:3291", "http://192.0.2.1:4100"))
	assert.EqualValues(t, 3, lookups.Load())
	addrs["other.lan"] = []netip.Addr{netip.MustParseAddr("192.0.2.1")}
	now = now.Add(time.Second)
	assert.True(t, m.same(ctx, "http://other.lan:3291", "http://192.0.2.1:4100"), "two machines are looked up again sooner")
	assert.EqualValues(t, 4, lookups.Load())

	assert.True(t, m.same(ctx, "http://192.0.2.1:1", "http://192.0.2.1:2"), "the same host")
	assert.False(t, m.same(ctx, "http://192.0.2.1:1", "http://192.0.2.2:2"), "two addresses")
	assert.EqualValues(t, 4, lookups.Load(), "neither looks anything up")
}
