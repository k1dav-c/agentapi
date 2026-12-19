package codex

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/internal/protorecord"
	"github.com/coder/agentapi/internal/protorecord/protoreplay"
	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/drift"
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
	// account/read's ChatGPT account, scrubbed: its ID is that of the
	// workspace's chatgptAccountId and the userId.
	assert.Equal(t, &agentstate.AccountIdentity{
		ID: agentstate.AccountID("codex", protorecord.Redacted, protorecord.Redacted), Agent: "codex",
		Label: protorecord.Redacted, Email: protorecord.Redacted, Organization: protorecord.Redacted, Plan: protorecord.Redacted,
	}, last.Account)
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

// A notification app-server sends that the adapter doesn't know reaches
// the server's drift collector, with the CLI's version from the handshake,
// and the replay goes on.
func TestRecordedUnknownNotificationIsCollected(t *testing.T) {
	t.Parallel()
	f, err := protorecord.Load("testdata/recorded/plain.ndjson")
	require.NoError(t, err)
	edited := false
	for i, r := range f.Records {
		if r.Dir == protorecord.DirOut && strings.Contains(r.Line, `"method":"skills/changed"`) {
			f.Records[i].Line = strings.Replace(r.Line, `"method":"skills/changed"`, `"method":"skills/reshuffled"`, 1)
			edited = true
			break
		}
	}
	require.True(t, edited)
	collector := drift.New(nil)
	r := protoreplay.RunFixture(t, f, protoreplay.Options{
		Factory: func(env protoreplay.Env) (native.Factory, error) {
			return NewFactory(Config{Program: "codex", Args: env.Args, CWD: env.CWD, Env: []string{}, Logger: env.Logger, StartProcess: env.Start, Drift: collector})
		},
		AllowWarnings: []string{"skills/reshuffled"},
	})
	assert.Equal(t, []string{"pong"}, r.Replies(), "the rest of the turn is read")
	require.Len(t, r.Warnings, 1, "warned once")
	assert.Equal(t, []agentstate.DriftEntry{{
		Kind: agentstate.DriftUnknown, Agent: "codex", Version: "0.177.4", Key: "skills/reshuffled",
		Count: 1, FirstSeen: collector.Entries()[0].FirstSeen, LastSeen: collector.Entries()[0].LastSeen,
	}}, collector.Entries())
}

func TestUserAgentVersion(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "0.177.4", userAgentVersion("agentapi/0.177.4 (Ubuntu 24.4.0; x86_64) unknown (agentapi; 0.0.0-dev)"))
	assert.Equal(t, "codex", userAgentVersion("codex"))
	assert.Empty(t, userAgentVersion(""))
}
