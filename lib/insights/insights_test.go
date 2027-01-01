package insights_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/insights"
)

func ms(n int64) *int64 { return &n }

func TestVocabularyIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	var surfaces []insights.Surface
	for _, d := range insights.Vocabulary {
		assert.False(t, seen[d.Name], "%s twice", d.Name)
		seen[d.Name] = true
		assert.NotEmpty(t, d.Surfaces, d.Name)
		assert.NotEmpty(t, d.Doc, d.Name)
		surfaces = append(surfaces, d.Surfaces...)
		for _, v := range d.Variants {
			// Variants are short tokens, never free text.
			assert.Regexp(t, `^[a-z0-9_-]{1,32}$`, v, d.Name)
		}
	}
	for _, s := range []insights.Surface{insights.SurfaceChat, insights.SurfaceHub, insights.SurfaceInstance} {
		assert.Contains(t, surfaces, s)
	}
}

func TestEventValidate(t *testing.T) {
	framed := true
	ok := []struct {
		e       insights.Event
		surface insights.Surface
	}{
		{insights.Event{Name: "composer.send", Variant: "queued", Result: insights.ResultDone, Device: insights.DevicePhone, Framed: &framed}, insights.SurfaceChat},
		{insights.Event{Name: "dialog.end", Variant: "add_account", Result: insights.ResultCancel}, insights.SurfaceHub},
		{insights.Event{Name: "error.shown", Variant: "toast", Error: insights.ErrorNetwork}, insights.SurfaceChat},
		{insights.Event{Name: "request.wait", Variant: "plan", Result: insights.ResultApprove, DurationMS: ms(1200), Agent: "codex"}, insights.SurfaceInstance},
	}
	for _, c := range ok {
		assert.NoError(t, c.e.Validate(c.surface), c.e.Name)
	}
	bad := []struct {
		e       insights.Event
		surface insights.Surface
		why     string
	}{
		{insights.Event{Name: "prompt.text"}, insights.SurfaceChat, "unknown event"},
		{insights.Event{Name: "composer.send"}, insights.SurfaceHub, "isn't sent from"},
		{insights.Event{Name: "composer.send", Variant: "fix the login bug in src/auth.go"}, insights.SurfaceChat, "takes no variant"},
		{insights.Event{Name: "file.open", Variant: "/home/me/secret.txt"}, insights.SurfaceChat, "takes no variant"},
		{insights.Event{Name: "file.tab_pin", Result: insights.ResultDone}, insights.SurfaceChat, "takes no result"},
		{insights.Event{Name: "file.tab_pin", Error: insights.ErrorNetwork}, insights.SurfaceChat, "takes no error"},
		{insights.Event{Name: "error.shown", Error: "connection reset by peer"}, insights.SurfaceChat, "takes no error"},
		{insights.Event{Name: "composer.send", Device: "tablet"}, insights.SurfaceChat, "unknown device"},
		{insights.Event{Name: "hub.open_agent", Agent: "gpt"}, insights.SurfaceHub, "unknown agent"},
		{insights.Event{Name: "composer.send", DurationMS: ms(5)}, insights.SurfaceChat, "takes no duration"},
		{insights.Event{Name: "request.wait", DurationMS: ms(-1)}, insights.SurfaceInstance, "out of range"},
		{insights.Event{Name: "request.wait", DurationMS: ms(insights.MaxDuration.Milliseconds() + 1)}, insights.SurfaceInstance, "out of range"},
	}
	for _, c := range bad {
		err := c.e.Validate(c.surface)
		if assert.Error(t, err, "%+v", c.e) {
			assert.Contains(t, err.Error(), c.why)
		}
	}
	events := make([]insights.Event, insights.MaxEventsPerPost+1)
	for i := range events {
		events[i] = insights.Event{Name: "copy.markdown"}
	}
	assert.ErrorContains(t, insights.ValidateAll(events, insights.SurfaceChat), "at most")
	assert.NoError(t, insights.ValidateAll(events[1:], insights.SurfaceChat))
}

// An event's JSON has only its fields: anything else is refused by the
// servers' strict decoders, and huma's schema.
func TestEventJSON(t *testing.T) {
	data, err := json.Marshal(insights.Event{Name: "file.open", Variant: "markdown"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":"file.open","variant":"markdown"}`, string(data))
}

func TestPercentile(t *testing.T) {
	buckets := make([]int64, insights.Buckets)
	assert.Zero(t, insights.Percentile(buckets, 0.5))
	// 10 durations under a second, 10 from 1 to 5 s.
	buckets[0], buckets[1] = 10, 10
	assert.Equal(t, int64(1_000), insights.Percentile(buckets, 0.5))
	assert.Equal(t, int64(1_000+4_000*8/10), insights.Percentile(buckets, 0.9))
	assert.Equal(t, int64(500), insights.Percentile(buckets, 0.25))
	// The last bucket gives its lower bound.
	long := make([]int64, insights.Buckets)
	long[insights.Buckets-1] = 3
	assert.Equal(t, insights.BucketBounds[len(insights.BucketBounds)-1], insights.Percentile(long, 0.9))
}

func TestAggregator(t *testing.T) {
	a := insights.NewAggregator(2)
	day := insights.Day(time.Date(2026, 12, 21, 23, 0, 0, 0, time.FixedZone("x", -3600)))
	assert.Equal(t, "2026-12-22", day, "UTC")
	a.Add(insights.Event{Name: "request.wait", Variant: "approval", Result: insights.ResultApprove, DurationMS: ms(500)}, insights.SurfaceInstance, day)
	a.Add(insights.Event{Name: "request.wait", Variant: "approval", Result: insights.ResultApprove, DurationMS: ms(20_000)}, insights.SurfaceInstance, day)
	a.Add(insights.Event{Name: "copy.markdown"}, insights.SurfaceChat, day)
	a.Add(insights.Event{Name: "terminal.open"}, insights.SurfaceChat, day)
	assert.Equal(t, 1, a.Dropped, "past the keys kept")
	rows := a.Drain()
	require.Len(t, rows, 2)
	assert.Zero(t, a.Len())
	assert.Equal(t, insights.EventName("copy.markdown"), rows[0].Name)
	wait := rows[1]
	assert.Equal(t, int64(2), wait.Count)
	assert.Equal(t, int64(20_500), wait.SumMS)
	assert.Equal(t, int64(1), wait.Buckets[0])
	assert.Equal(t, int64(1), wait.Buckets[3])
	require.NoError(t, insights.ValidateRows(rows, 10, insights.SurfaceChat, insights.SurfaceInstance))
	a.Merge(rows)
	a.Merge(rows)
	again := a.Drain()
	assert.Equal(t, int64(4), again[1].Count, "merged back")
	assert.Equal(t, int64(41_000), again[1].SumMS)
}

func TestRowValidate(t *testing.T) {
	good := insights.Row{Day: "2026-12-21", Name: "copy.markdown", Surface: insights.SurfaceChat, Count: 3}
	require.NoError(t, good.Validate(insights.SurfaceChat))
	cases := map[string]func(r *insights.Row){
		"not taken from":      func(r *insights.Row) { r.Surface = insights.SurfaceHub },
		"bad day":             func(r *insights.Row) { r.Day = "yesterday" },
		"bad framed":          func(r *insights.Row) { r.Framed = "maybe" },
		"count out of range":  func(r *insights.Row) { r.Count = 0 },
		"takes no variant":    func(r *insights.Row) { r.Variant = "my-repo" },
		"takes no duration":   func(r *insights.Row) { r.SumMS = 10 },
		"unknown event":       func(r *insights.Row) { r.Name = "user.email" },
		"count out of range ": func(r *insights.Row) { r.Count = insights.MaxRowCount + 1 },
	}
	for why, change := range cases {
		r := good
		change(&r)
		err := r.Validate(insights.SurfaceChat)
		if assert.Error(t, err, why) {
			assert.Contains(t, err.Error(), strings.TrimSpace(why))
		}
	}
	wait := insights.Row{Day: "2026-12-21", Name: "request.wait", Surface: insights.SurfaceInstance, Variant: "approval", Count: 2, SumMS: 10, Buckets: make([]int64, insights.Buckets)}
	assert.ErrorContains(t, wait.Validate(insights.SurfaceInstance), "the buckets hold 0")
	wait.Buckets[0] = 2
	assert.NoError(t, wait.Validate(insights.SurfaceInstance))
	wait.Buckets = wait.Buckets[:3]
	assert.ErrorContains(t, wait.Validate(insights.SurfaceInstance), "buckets, not")
}
