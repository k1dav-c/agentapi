package tasks

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
)

// Each instance's most similar task is found by its words, in Chinese too;
// one that shares a single word, or that was deleted, isn't.
func TestSimilar(t *testing.T) {
	tasks, _ := newTasks(t)
	from := func(id string, cards ...instanceapi.TaskCard) {
		on := instance
		on.ID = id
		_, err := tasks.Take(on, "dev-a", cards)
		require.NoError(t, err)
	}
	from(
		"a",
		card(1, "Fix the checkout timeout when the payment gateway is slow", "Done"),
		card(2, "Raise the checkout timeout", "Done"),
		card(3, "Write the release notes", "Done"),
	)
	from("b", card(1, "修正金流逾時的問題", "好了"))
	from("c", card(1, "Rename the payment table", "Done"))

	similar := func(text string) [][2]string {
		found, err := tasks.Similar(text)
		require.NoError(t, err)
		out := [][2]string{}
		for _, s := range found {
			assert.Greater(t, s.Score, 0.0)
			assert.LessOrEqual(t, s.Score, 1.0001)
			out = append(out, [2]string{s.Instance, s.Prompt})
		}
		return out
	}
	assert.Equal(t, [][2]string{{"a", "Fix the checkout timeout when the payment gateway is slow"}}, similar("checkout timeout of the payment gateway"))
	assert.Equal(t, [][2]string{{"b", "修正金流逾時的問題"}}, similar("金流逾時又發生了"))
	assert.Empty(t, similar("payment"), "one word says too little")
	assert.Empty(t, similar("draw a logo for the landing page"))
	assert.Empty(t, similar(""))

	found, err := tasks.Similar("checkout timeout of the payment gateway")
	require.NoError(t, err)
	err = tasks.Delete(found[0].ID, start)
	require.NoError(t, err)
	assert.Equal(t, [][2]string{{"a", "Raise the checkout timeout"}}, similar("raise the checkout timeout again"))
}
