package codex

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/internal/protorecord/protoreplay"
	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/native"
)

// The fixtures in testdata/recorded are recordings of this adapter driving
// the real `codex app-server` (make record-fixtures). protoreplay checks
// that the adapter still writes what it wrote then; these tests check what
// it reported to its Sink.

func replayRecorded(t *testing.T, scenario string) *protoreplay.Result {
	t.Helper()
	return protoreplay.Run(t, "testdata/recorded/"+scenario+".ndjson", protoreplay.Options{
		Factory: func(env protoreplay.Env) (native.Factory, error) {
			return NewFactory(Config{Program: "codex", Args: env.Args, CWD: env.CWD, Env: []string{}, Logger: env.Logger, StartProcess: env.Start})
		},
	})
}

// configWarning is the warning the recording's config.toml gets.
const configWarning = "Codex is ignoring 1 unrecognized configuration setting. Check for typos or deprecated settings.\n" +
	"  user (/home/user/.codex/config.toml): `preferred_auth_method` is ignored."

// checkRecorded checks what every recording reports: the config warning
// once per process (app-server sends it twice), one thread, rate limits and
// token usage.
func checkRecorded(t *testing.T, r *protoreplay.Result) {
	t.Helper()
	state := r.Sink.State()
	want := make([]string, len(r.Commands))
	for i := range want {
		want[i] = string(conv.ErrorLevelWarning) + ": " + configWarning
	}
	assert.Equal(t, want, state.Errors)
	assert.Empty(t, state.Logins)
	require.NotEmpty(t, state.Refs)
	for _, ref := range state.Refs {
		assert.Equal(t, state.Refs[0], ref)
	}
	require.NotEmpty(t, state.Usage)
	last := state.Usage[len(state.Usage)-1]
	assert.NotEmpty(t, last.RateLimits)
	require.NotNil(t, last.Context)
	assert.Positive(t, last.Context.Used)
	for _, m := range r.Sink.Final() {
		if m.Role == "assistant" && m.Usage != nil {
			assert.Positive(t, m.Usage.OutputTokens, m.MessageID)
		}
	}
	assert.NotContains(t, r.StopReasons(), string(native.StopReasonLimited))
}

func TestRecordedPlain(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "plain")
	checkRecorded(t, r)
	assert.Equal(t, []string{"turn_started", "turn_completed:end_turn"}, r.Sink.TurnLog())
	assert.Equal(t, []string{"pong"}, r.Replies())
	assert.Equal(t, agentstate.Settings{PermissionMode: agentstate.PermissionModeBypass, Model: "gpt-5.6-luna", Effort: "low"}, r.Settings())
	assert.Equal(t, []string{"Reply with exactly one word: pong"}, r.Sink.State().Names)
}

func TestRecordedApproval(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "approval")
	checkRecorded(t, r)
	state := r.Sink.State()
	assert.Equal(t, agentstate.PermissionModeAsk, r.Settings().PermissionMode)
	require.Len(t, state.Requests, 1)
	req := state.Requests[0]
	assert.Equal(t, agentstate.RequestKindApproval, req.Kind)
	assert.Equal(t, "touch approved.txt", req.Title)
	assert.Equal(t, []string{"turn_started", "request_opened:" + req.ID, "turn_completed:end_turn"}, state.Log)

	uses, results := r.ToolCalls()
	require.Len(t, uses, 1)
	assert.Equal(t, "exec_command", uses[0].ToolName)
	assert.Equal(t, "completed", results[uses[0].ToolUseID].Status)
	assert.Equal(t, []string{"done"}, r.Replies())
}

func TestRecordedInterrupt(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "interrupt")
	checkRecorded(t, r)
	assert.Equal(t, []string{"turn_started", "turn_completed:interrupted"}, r.Sink.TurnLog())
	require.NotEmpty(t, r.Replies())
	assert.Regexp(t, `^one\ntwo\nthree`, r.Replies()[0])
}

func TestRecordedSettings(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "settings")
	checkRecorded(t, r)
	assert.Equal(t, []string{"one", "two"}, r.Replies())
	assert.Equal(t, "gpt-6-luna", r.Settings().Model)
}

func TestRecordedResume(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "resume")
	checkRecorded(t, r)
	assert.Len(t, r.Commands, 2)
	assert.Equal(t, []string{"ok", "kiwi"}, r.Replies())
}
