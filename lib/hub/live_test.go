package hub

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// received says whether ch has a value now, and takes it.
func received(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// A topic tells of its first change at once, then of the changes meanwhile
// as one, at most once per interval.
func TestTopicCoalesces(t *testing.T) {
	clock := quartz.NewMock(t)
	topic := newTopic("test", 10*time.Second, nil)
	follower, cancel := liveTopics{topic}.follow()
	defer cancel()
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	var wg sync.WaitGroup
	defer func() {
		stop()
		wg.Wait()
	}()
	trap := clock.Trap().NewTimer("hub", "live")
	defer trap.Close()
	wg.Go(func() { topic.run(ctx, clock) })

	topic.changed()
	call := trap.MustWait(ctx)
	call.Release()
	require.True(t, received(follower.wake), "the first at once")

	for range 5 {
		topic.changed()
	}
	clock.Advance(9 * time.Second).MustWait(ctx)
	assert.False(t, received(follower.wake), "not within the interval")
	clock.Advance(time.Second).MustWait(ctx)
	trap.MustWait(ctx).Release()
	assert.True(t, received(follower.wake), "the five as one, once the interval passed")
	assert.False(t, received(follower.wake))

	// Quiet: nothing more, and the next change goes at once.
	clock.Advance(10 * time.Second).MustWait(ctx)
	assert.False(t, received(follower.wake))
	topic.changed()
	trap.MustWait(ctx).Release()
	assert.True(t, received(follower.wake))
}

// The schema, which the page's types come from, has every topic's event.
func TestTopicsAreInTheSchema(t *testing.T) {
	h, err := New(Config{NoToken: true, Secret: "s"})
	require.NoError(t, err)
	events := map[string]bool{}
	for field := range reflect.TypeFor[hubEvents]().Fields() {
		events[field.Tag.Get("json")] = true
	}
	require.NotEmpty(t, h.live)
	for _, topic := range h.live {
		assert.True(t, events[topic.name], "hubEvents has no %s", topic.name)
	}
}

// A browser's stream says at first that the usage, the limits and the
// activity may have changed, and has the drift; then a change of the usage
// comes as a usage event, at once, and the changes after it as one, once
// the interval passed.
func TestStreamTellsOfUsageChanges(t *testing.T) {
	clock := quartz.NewMock(t)
	h, err := New(Config{NoToken: true, Secret: "s", Clock: clock})
	require.NoError(t, err)
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	var wg sync.WaitGroup
	defer func() {
		stop()
		wg.Wait()
	}()
	trap := clock.Trap().NewTimer("hub", "live", "usage")
	defer trap.Close()
	h.live.run(ctx, &wg, clock)
	srv := httptest.NewServer(http.HandlerFunc(h.streamEvents))
	defer srv.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw := make(chan string, 100)
	go func() {
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			if name, ok := strings.CutPrefix(scanner.Text(), "event: "); ok && name != "heartbeat" {
				raw <- name
			}
		}
		close(raw)
	}()
	events := raw
	nextEvent := func() string {
		select {
		case e := <-events:
			return e
		case <-ctx.Done():
			t.Fatal("no event")
			return ""
		}
	}
	for _, want := range []string{"instances", "favorites", "limits", "usage", "activity", "drift", "insights", "tasks", "logins"} {
		assert.Equal(t, want, nextEvent())
	}
	// The Activity card reads the usage history, so a change of it is an
	// activity event too, on its own interval; this test follows the usage.
	usageEvents := make(chan string, 100)
	go func() {
		for e := range raw {
			if e == "activity" {
				continue
			}
			usageEvents <- e
		}
		close(usageEvents)
	}()
	events = usageEvents

	report := func() { h.usage.Report("dev-a", nil, func(string) bool { return false }, clock.Now()) }
	report()
	trap.MustWait(ctx).Release()
	assert.Equal(t, "usage", nextEvent(), "at once")
	report()
	report()
	report()
	select {
	case e := <-events:
		t.Fatalf("%s within the interval", e)
	case <-time.After(100 * time.Millisecond):
	}
	// The heartbeats come every 15 s meanwhile.
	for range 30 * time.Second / hubHeartbeat {
		clock.Advance(hubHeartbeat).MustWait(ctx)
	}
	trap.MustWait(ctx).Release()
	assert.Equal(t, "usage", nextEvent(), "the three as one")
	select {
	case e := <-events:
		t.Fatalf("another %s", e)
	case <-time.After(100 * time.Millisecond):
	}
}
