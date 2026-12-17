package agy

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/internal/protorecord/protoreplay"
	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
)

// The fixtures in testdata/recorded are recordings of this adapter driving
// the real `agy acp` (make record-fixtures). protoreplay checks that the
// adapter still writes what it wrote then; these tests check what it
// reported to its Sink. The usage limits come from `agy -p /quota`, another
// command, which the replay leaves out.

func replayRecorded(t *testing.T, scenario string) *protoreplay.Result {
	t.Helper()
	return protoreplay.Run(t, "testdata/recorded/"+scenario+".ndjson", protoreplay.Options{
		Factory: func(env protoreplay.Env) (native.Factory, error) {
			return NewFactory(Config{
				Program: "agy", Args: env.Args, CWD: env.CWD, Env: []string{}, Logger: env.Logger,
				StartProcess: env.Start, Quota: noQuota,
			})
		},
	})
}

// noQuota is a Quota that reports nothing.
func noQuota(context.Context) (string, error) { return "", errors.New("no quota in a replay") }

// checkRecorded checks what every recording reports: no errors, one
// session, the context usage and token usage on the replies.
func checkRecorded(t *testing.T, r *protoreplay.Result) {
	t.Helper()
	state := r.Sink.State()
	assert.Empty(t, state.Errors)
	assert.Empty(t, state.Logins)
	require.NotEmpty(t, state.Refs)
	for _, ref := range state.Refs {
		assert.Equal(t, state.Refs[0], ref)
	}
	require.NotEmpty(t, state.Usage)
	last := state.Usage[len(state.Usage)-1]
	require.NotNil(t, last.Context)
	assert.Positive(t, last.Context.Used)
	assert.NotContains(t, r.StopReasons(), string(native.StopReasonLimited))
}

func TestRecordedPlain(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "plain")
	checkRecorded(t, r)
	assert.Equal(t, []string{"turn_started", "turn_completed:end_turn"}, r.Sink.TurnLog())
	assert.Equal(t, []string{"pong"}, r.Replies())
	assert.Equal(t, agentstate.Settings{PermissionMode: agentstate.PermissionModeBypass, Model: "gemini-4-hydrogen", Effort: "low"}, r.Settings())
	assert.Len(t, r.Sink.State().Names, 1)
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

	uses, results := r.ToolCalls()
	require.Len(t, uses, 1)
	assert.Equal(t, "execute", uses[0].ToolName)
	result := results[uses[0].ToolUseID]
	assert.Equal(t, "completed", result.Status)
	assert.Contains(t, result.Text, "exited with code 0")
	assert.Equal(t, []string{"done"}, r.Replies())
}

func TestRecordedInterrupt(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "interrupt")
	checkRecorded(t, r)
	assert.Equal(t, []string{"turn_started", "turn_completed:interrupted"}, r.Sink.TurnLog())
	require.Len(t, r.Replies(), 1)
	assert.Regexp(t, `^one\ntwo\nthree\n`, r.Replies()[0])
}

func TestRecordedSettings(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "settings")
	checkRecorded(t, r)
	assert.Equal(t, []string{"one", "two"}, r.Replies())
	assert.Equal(t, "gemini-4-carbon", r.Settings().Model)
}

func TestRecordedResume(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "resume")
	checkRecorded(t, r)
	assert.Len(t, r.Commands, 2)
	assert.Equal(t, []string{"ok", "kiwi"}, r.Replies())
}
