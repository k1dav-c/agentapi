package agentio

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTurnGate(t *testing.T) {
	t.Parallel()
	var g TurnGate
	_, _, ok := g.Interrupt()
	assert.False(t, ok, "no turn runs")
	turn := g.Begin()
	assert.Equal(t, 1, turn)
	assert.True(t, g.Current(turn))

	_, first, ok := g.Interrupt()
	assert.True(t, ok)
	assert.True(t, first)
	_, again, _ := g.Interrupt()
	assert.False(t, again)
	g.Unmark(turn, again)
	assert.True(t, g.Interrupted(), "only the first mark is taken back")
	g.Unmark(turn, first)
	assert.False(t, g.Interrupted())

	g.Interrupt()
	ended, interrupted, ok := g.End()
	assert.Equal(t, turn, ended)
	assert.True(t, interrupted)
	assert.True(t, ok)
	assert.False(t, g.Current(turn))
	_, _, ok = g.End()
	assert.False(t, ok, "once")

	next := g.Begin()
	assert.False(t, g.Abandon(turn), "not the running turn")
	assert.True(t, g.Abandon(next))
	assert.False(t, g.Active())
	assert.False(t, g.Abandon(next), "once")
}
