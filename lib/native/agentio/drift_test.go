package agentio_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/drift"
	"github.com/coder/agentapi/lib/native/agentio"
)

func TestDecode(t *testing.T) {
	t.Parallel()
	var v struct {
		Type  string `json:"type"`
		Count int    `json:"count"`
		Inner struct {
			Done bool `json:"done"`
			Name string
		} `json:"inner"`
	}
	changed, err := agentio.Decode([]byte(`{"type":"turn","count":"3","inner":{"done":"yes","name":"n"}}`), &v)
	require.NoError(t, err, "a field of another type doesn't lose the record")
	require.NotNil(t, changed)
	assert.Equal(t, "count", changed.Field, "the first mismatch is reported")
	assert.Equal(t, "turn", v.Type)
	assert.Equal(t, "n", v.Inner.Name)

	_, err = agentio.Decode([]byte(`[1,2]`), &v)
	assert.Error(t, err, "a value that doesn't fit at all")
	_, err = agentio.Decode([]byte(`{"type":`), &v)
	assert.Error(t, err)
	changed, err = agentio.Decode([]byte(`{"type":"turn"}`), &v)
	assert.NoError(t, err)
	assert.Nil(t, changed)
}

func TestDrift(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	d := agentio.NewDrift("Codex", "codex", slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})), nil)
	d.SetVersion("0.160.0")
	var v struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
		At int64 `json:"at"`
	}
	for range 3 {
		require.NoError(t, d.Decode("turn/completed", []byte(`{"turn":{"id":"t1"},"at":"soon"}`), &v))
		assert.Equal(t, "t1", v.Turn.ID)
	}
	d.Unknown("turn/paused")
	d.Unknown("turn/paused")
	require.Error(t, d.Decode("turn/started", []byte(`"turn"`), &v))

	assert.Equal(t, map[string]int{
		"changed turn/completed at": 3,
		"unknown turn/paused":       2,
		"undecodable turn/started":  1,
	}, d.Counts())
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 3, "each kind warns once: %s", buf.String())
	assert.Contains(t, lines[0], `field=at value=string`)
	assert.Contains(t, lines[0], `version=0.160.0`)
	assert.Contains(t, lines[1], `type=turn/paused`)
	assert.Contains(t, lines[2], `type=turn/started`)

	var none *agentio.Drift
	none.Unknown("x")
	require.NoError(t, none.Decode("x", []byte(`{"at":"soon"}`), &v), "a nil Drift decodes and counts nothing")
	assert.Empty(t, none.Counts())
}

// With a collector, what each process sees goes to it, and the server's
// first sighting of a key warns: a restarted agent's doesn't again.
func TestDriftCollects(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	c := drift.New(quartz.NewMock(t))
	for range 2 {
		d := agentio.NewDrift("Claude Code", "claude", logger, c)
		d.SetVersion("2.1.300")
		d.Unknown("summary_v2")
		var v struct {
			Usage int `json:"usage"`
		}
		require.NoError(t, d.Decode("assistant message", []byte(`{"usage":"lots"}`), &v))
	}
	entries := c.Entries()
	require.Len(t, entries, 2)
	assert.Equal(t, agentstate.DriftChanged, entries[0].Kind)
	assert.Equal(t, "assistant message.usage", entries[0].Key)
	assert.Equal(t, agentstate.DriftUnknown, entries[1].Kind)
	assert.Equal(t, "summary_v2", entries[1].Key)
	for _, e := range entries {
		assert.Equal(t, "claude", e.Agent)
		assert.Equal(t, "2.1.300", e.Version)
		assert.Equal(t, 2, e.Count)
	}
	assert.Equal(t, 2, strings.Count(buf.String(), "level=WARN"), "once per key: %s", buf.String())
}
