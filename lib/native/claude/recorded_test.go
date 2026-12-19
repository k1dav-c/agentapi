package claude

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/internal/protorecord"
	"github.com/coder/agentapi/internal/protorecord/protoreplay"
	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/drift"
	"github.com/coder/agentapi/lib/native"
)

// The fixtures in testdata/recorded are recordings of this adapter driving
// the real Claude Code (make record-fixtures). protoreplay checks that the
// adapter still writes what it wrote then; these tests check what it
// reported to its Sink.

func replayRecorded(t *testing.T, scenario string) *protoreplay.Result {
	t.Helper()
	return protoreplay.Run(t, "testdata/recorded/"+scenario+".ndjson", protoreplay.Options{
		Factory: func(env protoreplay.Env) (native.Factory, error) {
			return NewFactory(Config{
				Program: "claude", Args: env.Args, CWD: env.CWD, Env: []string{}, Logger: env.Logger,
				StartProcess: env.Start, AuthStatus: loggedIn,
			})
		},
	})
}

// checkRecorded checks what every recording reports: no errors, one
// session, rate limits from get_usage and token usage on the replies.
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
	assert.NotEmpty(t, last.RateLimits)
	// The initialize answer's account, scrubbed; without a .claude.json
	// its ID is that of the email address and organization.
	assert.Equal(t, &agentstate.AccountIdentity{
		ID: agentstate.AccountID("claude", "email", "redacted", protorecord.Redacted), Agent: "claude",
		Label: protorecord.Redacted, Email: protorecord.Redacted, Organization: protorecord.Redacted, Plan: protorecord.Redacted,
	}, last.Account)
	for _, m := range r.Sink.Final() {
		if m.Role == "assistant" {
			require.NotNil(t, m.Usage, m.MessageID)
			assert.Positive(t, m.Usage.OutputTokens+m.Usage.CacheReadInputTokens+m.Usage.CacheCreationInputTokens, m.MessageID)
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
	final := r.Sink.Final()
	assert.Equal(t, "claude-haiku-5-5", final[len(final)-1].Model)
	assert.Equal(t, agentstate.Settings{PermissionMode: agentstate.PermissionModeBypass, Model: "haiku", Effort: "low"}, r.Settings())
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
	assert.Equal(t, "Bash", req.ToolName)
	assert.Equal(t, "Bash: touch approved.txt", req.Title)
	assert.Equal(t, []string{"turn_started", "request_opened:" + req.ID, "turn_completed:end_turn"}, state.Log)

	uses, results := r.ToolCalls()
	require.Len(t, uses, 1)
	assert.Equal(t, "Bash", uses[0].ToolName)
	assert.Equal(t, req.ToolUseID, uses[0].ToolUseID)
	assert.Equal(t, "completed", results[uses[0].ToolUseID].Status)
	assert.Equal(t, []string{"done"}, r.Replies())
}

func TestRecordedInterrupt(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "interrupt")
	checkRecorded(t, r)
	assert.Equal(t, []string{"turn_started", "turn_completed:interrupted"}, r.Sink.TurnLog())
	replies := r.Replies()
	require.Len(t, replies, 1)
	assert.Regexp(t, `^one\ntwo\nthree\n`, replies[0])
	assert.NotContains(t, replies[0], "four hundred")
}

func TestRecordedSettings(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "settings")
	checkRecorded(t, r)
	assert.Equal(t, []string{"one", "two"}, r.Replies())
	assert.Equal(t, "sonnet", r.Settings().Model)
	var models []string
	for _, m := range r.Sink.Final() {
		if m.Role == "assistant" {
			models = append(models, m.Model)
		}
	}
	assert.Equal(t, []string{"claude-haiku-5-5", "claude-sonnet-5-5"}, models)
}

func TestRecordedResume(t *testing.T) {
	t.Parallel()
	r := replayRecorded(t, "resume")
	checkRecorded(t, r)
	require.Len(t, r.Commands, 2)
	assert.Contains(t, r.Commands[1].Args, "--resume="+r.Sink.State().Refs[0])
	assert.Equal(t, []string{"ok", "kiwi"}, r.Replies())
}

// A record type Claude Code sends that the adapter doesn't know reaches the
// server's drift collector, with the CLI's version from initialize.
func TestRecordedUnknownRecordIsCollected(t *testing.T) {
	t.Parallel()
	f, err := protorecord.Load("testdata/recorded/plain.ndjson")
	require.NoError(t, err)
	edited := false
	for i, r := range f.Records {
		if r.Dir == protorecord.DirOut && strings.Contains(r.Line, `"type":"rate_limit_event"`) {
			f.Records[i].Line = strings.Replace(r.Line, `"type":"rate_limit_event"`, `"type":"rate_limit_event_v2"`, 1)
			edited = true
			break
		}
	}
	require.True(t, edited)
	collector := drift.New(nil)
	r := protoreplay.RunFixture(t, f, protoreplay.Options{
		Factory: func(env protoreplay.Env) (native.Factory, error) {
			return NewFactory(Config{
				Program: "claude", Args: env.Args, CWD: env.CWD, Env: []string{}, Logger: env.Logger,
				StartProcess: env.Start, AuthStatus: loggedIn, Drift: collector,
			})
		},
		AllowWarnings: []string{"rate_limit_event_v2"},
	})
	assert.Equal(t, []string{"pong"}, r.Replies())
	entries := collector.Entries()
	require.Len(t, entries, 1)
	assert.Equal(t, agentstate.DriftUnknown, entries[0].Kind)
	assert.Equal(t, "claude", entries[0].Agent)
	assert.Equal(t, "2.1.346", entries[0].Version)
	assert.Equal(t, "rate_limit_event_v2", entries[0].Key)
}
