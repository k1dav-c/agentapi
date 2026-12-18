package drift_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/drift"
)

func TestCollectorCounts(t *testing.T) {
	t.Parallel()
	clock := quartz.NewMock(t)
	start := clock.Now()
	c := drift.New(clock)
	assert.Nil(t, c.Entries())

	assert.True(t, c.Record(agentstate.DriftUnknown, "codex", "0.177.4", "turn/paused", 1), "the first sighting warns")
	clock.Advance(time.Minute)
	assert.False(t, c.Record(agentstate.DriftUnknown, "codex", "0.177.4", "turn/paused", 2), "the next within the hour doesn't")
	assert.True(t, c.Record(agentstate.DriftUnknown, "codex", "0.178.0", "turn/paused", 1), "another version is another key")
	assert.True(t, c.Record(agentstate.DriftLogUnknown, "claude", "2.1.300", "summary_v2", 3))
	assert.False(t, c.Record(agentstate.DriftLogUnknown, "claude", "2.1.300", "summary_v2", 0), "nothing to count")

	assert.Equal(t, []agentstate.DriftEntry{
		{Kind: agentstate.DriftLogUnknown, Agent: "claude", Version: "2.1.300", Key: "summary_v2", Count: 3, FirstSeen: start.Add(time.Minute), LastSeen: start.Add(time.Minute)},
		{Kind: agentstate.DriftUnknown, Agent: "codex", Version: "0.177.4", Key: "turn/paused", Count: 3, FirstSeen: start, LastSeen: start.Add(time.Minute)},
		{Kind: agentstate.DriftUnknown, Agent: "codex", Version: "0.178.0", Key: "turn/paused", Count: 1, FirstSeen: start.Add(time.Minute), LastSeen: start.Add(time.Minute)},
	}, c.Entries(), "by agent, version, kind and key")
}

// A key is logged at Warn once an hour at most.
func TestCollectorRateLimitsWarnings(t *testing.T) {
	t.Parallel()
	clock := quartz.NewMock(t)
	c := drift.New(clock)
	record := func() bool {
		return c.Record(agentstate.DriftChanged, "claude", "2.1.300", "assistant message.usage", 1)
	}
	require.True(t, record())
	warned := 0
	for range 59 {
		clock.Advance(time.Minute)
		if record() {
			warned++
		}
	}
	assert.Zero(t, warned)
	clock.Advance(time.Minute)
	assert.True(t, record(), "an hour after the last warning")
	assert.False(t, record())
	assert.Equal(t, 62, c.Entries()[0].Count, "every sighting counts")
}

// The collector keeps 64 keys, forgetting the one seen longest ago, and
// cuts long keys.
func TestCollectorBounds(t *testing.T) {
	t.Parallel()
	clock := quartz.NewMock(t)
	c := drift.New(clock)
	for i := range 64 {
		c.Record(agentstate.DriftUnknown, "pi", "1.0", fmt.Sprintf("type-%02d", i), 1)
		clock.Advance(time.Second)
	}
	// type-00 is seen again: type-01 is now the oldest.
	c.Record(agentstate.DriftUnknown, "pi", "1.0", "type-00", 1)
	assert.Len(t, c.Entries(), 64)
	c.Record(agentstate.DriftUnknown, "pi", "1.0", strings.Repeat("é", 100), 1)
	entries := c.Entries()
	require.Len(t, entries, 64)
	var keys []string
	for _, e := range entries {
		keys = append(keys, e.Key)
	}
	assert.Contains(t, keys, "type-00")
	assert.NotContains(t, keys, "type-01")
	long := keys[len(keys)-1]
	assert.LessOrEqual(t, len(long), 120+len("…"))
	assert.True(t, strings.HasSuffix(long, "é…"), "cut on a rune boundary: %q", long)
}

func TestCollectorChanged(t *testing.T) {
	t.Parallel()
	c := drift.New(nil)
	select {
	case <-c.Changed():
		t.Fatal("no change yet")
	default:
	}
	c.Record(agentstate.DriftUnknown, "agy", "", "session/new_update", 1)
	c.Record(agentstate.DriftUnknown, "agy", "", "session/new_update", 1)
	<-c.Changed()
	select {
	case <-c.Changed():
		t.Fatal("one signal stands for both")
	default:
	}
}

func TestNilCollector(t *testing.T) {
	t.Parallel()
	var c *drift.Collector
	assert.True(t, c.Record(agentstate.DriftUnknown, "pi", "", "x", 1), "without a collector, the caller decides")
	assert.Nil(t, c.Entries())
	assert.Nil(t, c.Changed())
}
