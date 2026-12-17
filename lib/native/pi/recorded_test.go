package pi

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/internal/protorecord/protoreplay"
	"github.com/coder/agentapi/lib/native"
)

// The fixtures in testdata/recorded are recordings of this adapter driving
// the real `pi --mode rpc` (make record-fixtures). protoreplay checks that
// the adapter still writes what it wrote then; these tests check what it
// reported to its Sink. Pi has no ask mode, so there is no approval
// recording.

func replayRecorded(t *testing.T, scenario string) *protoreplay.Result {
	t.Helper()
	return protoreplay.Run(t, "testdata/recorded/"+scenario+".ndjson", protoreplay.Options{
		Factory: func(env protoreplay.Env) (native.Factory, error) {
			return NewFactory(Config{Program: "pi", Args: env.Args, CWD: env.CWD, Env: []string{}, Logger: env.Logger, StartProcess: env.Start})
		},
	})
}

// checkRecorded checks what every recording reports: no errors, one
// session, token usage.
func checkRecorded(t *testing.T, r *protoreplay.Result) {
	t.Helper()
	state := r.Sink.State()
	assert.Empty(t, state.Errors)
	assert.Empty(t, state.Logins)
	require.NotEmpty(t, state.Refs)
	for _, ref := range state.Refs {
		assert.Equal(t, state.Refs[0], ref)
	}
	assert.NotEmpty(t, state.Usage)
	assert.NotContains(t, r.StopReasons(), string(native.StopReasonLimited))
}

func TestRecordedPlain(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "plain")
	checkRecorded(t, r)
	assert.Equal(t, []string{"turn_started", "turn_completed:end_turn"}, r.Sink.TurnLog())
	assert.Equal(t, []string{"pong"}, r.Replies())
	final := r.Sink.Final()
	last := final[len(final)-1]
	require.NotNil(t, last.Usage)
	assert.Positive(t, last.Usage.OutputTokens)
	assert.Equal(t, "openai-codex/gpt-5.6-luna", r.Settings().Model)
	assert.Equal(t, "low", r.Settings().Effort)
}

func TestRecordedInterrupt(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "interrupt")
	checkRecorded(t, r)
	assert.Equal(t, []string{"turn_started", "turn_completed:interrupted"}, r.Sink.TurnLog())
	// The model wrote the numbers with a shell command.
	uses, results := r.ToolCalls()
	require.Len(t, uses, 1)
	assert.Equal(t, "bash", uses[0].ToolName)
	assert.Regexp(t, `^one\ntwo\nthree\n`, results[uses[0].ToolUseID].Text)
}

func TestRecordedSettings(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "settings")
	checkRecorded(t, r)
	assert.Equal(t, []string{"one", "two"}, r.Replies())
	assert.Equal(t, "openai-codex/gpt-6-luna", r.Settings().Model)
	var models []string
	for _, m := range r.Sink.Final() {
		if m.Role == "assistant" {
			models = append(models, m.Model)
		}
	}
	assert.Equal(t, []string{"gpt-5.6-luna", "gpt-6-luna"}, models)
}

func TestRecordedResume(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "resume")
	checkRecorded(t, r)
	require.Len(t, r.Commands, 2)
	assert.Contains(t, r.Commands[1].Args, r.Sink.State().Refs[0])
	assert.Equal(t, []string{"ok", "kiwi"}, r.Replies())
}
