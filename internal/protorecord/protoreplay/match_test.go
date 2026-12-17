package protoreplay

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func matchLines(t *testing.T, b *bindings, rec, got string) string {
	t.Helper()
	rv, err := decode(rec)
	require.NoError(t, err)
	gv, err := decode(got)
	require.NoError(t, err)
	return match(rv, gv, "", "$", b)
}

func TestMatchBindsIDs(t *testing.T) {
	t.Parallel()
	b := newBindings()
	// Request IDs, numbers and UUIDs bind the first time.
	assert.Empty(t, matchLines(t, b, `{"id":1,"request_id":"req_1","session":"x 00000000-0000-4000-8000-000000000001"}`,
		`{"id":7,"request_id":"req_9","session":"x 3f1d2c4b-5a69-4788-9a0b-1c2d3e4f5a6b"}`))
	// And must map the same way after, both ways.
	assert.Contains(t, matchLines(t, b, `{"id":1}`, `{"id":8}`), "bound to another")
	assert.Contains(t, matchLines(t, b, `{"id":2}`, `{"id":7}`), "bound to another")
	assert.Contains(t, matchLines(t, b, `{"s":"00000000-0000-4000-8000-000000000001"}`, `{"s":"5a5a5a5a-5a69-4788-9a0b-1c2d3e4f5a6b"}`), "bound to another")
	// Times aren't compared; other values are, and so are the fields.
	assert.Empty(t, matchLines(t, b, `{"timestamp":"2026-01-01","created_at":1}`, `{"timestamp":"2027-01-01","created_at":2}`))
	assert.Contains(t, matchLines(t, b, `{"text":"a"}`, `{"text":"b"}`), `$.text: recorded "a", got "b"`)
	assert.Contains(t, matchLines(t, b, `{"a":1}`, `{"a":1,"b":2}`), "$.b: not recorded")
	assert.Contains(t, matchLines(t, b, `{"a":1,"b":2}`, `{"a":1}`), "$.b: missing")
	assert.Contains(t, matchLines(t, b, `{"a":[1,2]}`, `{"a":[1]}`), "$.a: recorded [1,2], got [1]")
}

func TestBindingsPerProcess(t *testing.T) {
	t.Parallel()
	b := newBindings()
	p1, p2 := b.forProcess(), b.forProcess()
	assert.True(t, p1.bind("req_1", "req_5"))
	// Another process counts its requests again.
	assert.True(t, p2.bind("req_1", "req_1"))
	// UUIDs are the recording's.
	assert.True(t, p1.bind("00000000-0000-4000-8000-000000000001", "3f1d2c4b-5a69-4788-9a0b-1c2d3e4f5a6b"))
	assert.False(t, p2.bind("00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000001"))
}

func TestRewrite(t *testing.T) {
	t.Parallel()
	b := newBindings()
	require.True(t, b.bind("req_1", "req_5"))
	require.True(t, b.bind("#3", "#4"))
	require.True(t, b.bind("00000000-0000-4000-8000-000000000001", "3f1d2c4b-5a69-4788-9a0b-1c2d3e4f5a6b"))
	assert.JSONEq(t, `{"id":4,"response":{"request_id":"req_5"},"path":"/s/3f1d2c4b-5a69-4788-9a0b-1c2d3e4f5a6b.jsonl","n":3,"text":"req_1"}`,
		rewrite(`{"id":3,"response":{"request_id":"req_1"},"path":"/s/00000000-0000-4000-8000-000000000001.jsonl","n":3,"text":"req_1"}`, b))
	// A line without a bound ID is passed on as it is.
	assert.Equal(t, `{"a": 1}`, rewrite(`{"a": 1}`, b))
}
