package hub

import (
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
)

// A subscriber gets the store's changes once the store unlocked: it may
// read and change the store itself, and the changes it makes come after
// the one it got, in order.
func TestSubscriberCallsBackIntoTheStore(t *testing.T) {
	clock := workClock(t)
	s, err := newStore(nil, slog.New(slog.DiscardHandler), clock)
	require.NoError(t, err)
	var got []string
	s.onChange(func(c change) {
		if c.kind != changeInstance {
			return
		}
		// The lock is free: a read and a change of the store don't wait.
		current, ok := s.get(c.instance.ID)
		require.True(t, ok)
		got = append(got, c.instance.ID+"="+current.Group)
		if c.instance.ID == "dev:1" && c.instance.Group == "" {
			_, _ = s.update("dev:1", false, func(i *Instance) { i.Group = "seen" })
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s.update("dev:1", true, func(i *Instance) { i.URL = "http://dev:1" })
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a subscriber that changes the store deadlocked")
	}
	// The subscriber's own change comes after the one it got.
	assert.Equal(t, []string{"dev:1=", "dev:1=seen"}, got)
}

// Changes of many goroutines reach every subscriber once each, in the
// order of their seq.
func TestChangesInOrder(t *testing.T) {
	s, err := newStore(nil, slog.New(slog.DiscardHandler), workClock(t))
	require.NoError(t, err)
	var mu sync.Mutex
	var seqs []uint64
	s.onChange(func(c change) {
		mu.Lock()
		seqs = append(seqs, c.seq)
		mu.Unlock()
	})
	var wg sync.WaitGroup
	for n := range 8 {
		wg.Go(func() {
			for range 50 {
				_, _ = s.update("dev:"+string(rune('a'+n)), true, func(i *Instance) { i.LastSeen = time.Now() })
			}
		})
	}
	wg.Wait()
	require.Len(t, seqs, 400)
	for n, seq := range seqs {
		assert.Equal(t, uint64(n+1), seq)
	}
}

// The browsers hear of a change they see, not of one they don't (a
// heartbeat), worked out after the store unlocks; a browser that subscribes
// gets none of the changes the instances it got at first have.
func TestChannelSubscribersGetVisibleChanges(t *testing.T) {
	clock := workClock(t)
	s, err := newStore(nil, slog.New(slog.DiscardHandler), clock)
	require.NoError(t, err)
	_, _ = s.update("dev:1", true, func(i *Instance) { i.URL = "http://dev:1" })
	instances, _, events := s.subscribe()
	t.Cleanup(func() { s.unsubscribe(events) })
	require.Len(t, instances, 1)
	assert.Empty(t, events, "the change it had at first")

	_, _ = s.update("dev:1", false, func(i *Instance) { i.LastSeen = clock.Now() })
	assert.Empty(t, events, "a heartbeat")
	summarize(t, s, "dev:1", idleSummary)
	require.Len(t, events, 1)
	event := <-events
	assert.Equal(t, eventInstance, event.Kind)
	assert.Contains(t, string(event.Data), `"id":"dev:1"`, "marshalled once for the browsers")
	assert.NotContains(t, string(event.Data), `"token"`)
}

// A summary the hub read is a sighting for the dispatch; the newest of an
// instance's replaces one the dispatch hasn't taken yet.
func TestSightings(t *testing.T) {
	clock := workClock(t)
	s, err := newStore(nil, slog.New(slog.DiscardHandler), clock)
	require.NoError(t, err)
	q := newSightings()
	s.onChange(q.see)
	_, _ = s.update("dev:1", true, func(i *Instance) { i.URL = "http://dev:1" })
	_, ok := q.next()
	assert.False(t, ok, "a change that read no summary")
	for _, usd := range []float64{1, 2} {
		summary := idleSummary
		summary.Spend = &instanceapi.SummarySpend{Scope: "s", Hours: []instanceapi.SummaryHour{{Hour: clock.Now(), USD: usd}}}
		_, _ = s.update("dev:1", false, func(i *Instance) {
			i.Connection = instanceapi.ConnectionConnected
			i.Summary = &summary
			i.readAt = "http://dev:1"
		})
	}
	seen, ok := q.next()
	require.True(t, ok)
	assert.Equal(t, "http://dev:1", seen.URL)
	assert.InDelta(t, 2.0, seen.Spend.Hours[0].USD, 0)
	_, ok = q.next()
	assert.False(t, ok, "the newest only")
	current, _ := s.get("dev:1")
	assert.Empty(t, current.readAt, "not kept")
}
