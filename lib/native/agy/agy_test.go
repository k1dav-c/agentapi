package agy

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/jsonrpc"
	"github.com/coder/agentapi/lib/transcript"
)

func TestStartOpensASession(t *testing.T) {
	t.Parallel()
	h := newHarness(t, []string{"--sandbox"}, "")
	init := h.g.expect("initialize")
	params := init["params"].(map[string]any)
	assert.EqualValues(t, 1, params["protocolVersion"])
	assert.Equal(t, "agentapi", params["clientInfo"].(map[string]any)["name"])
	h.g.reply(init, map[string]any{
		"protocolVersion":   1,
		"agentCapabilities": map[string]any{"loadSession": true, "promptCapabilities": map[string]any{"image": true}},
	})
	open := h.g.expect("session/new")
	assert.Equal(t, "/work", open["params"].(map[string]any)["cwd"])
	h.g.reply(open, testSessionResult)
	h.started()

	h.g.mu.Lock()
	argv := h.g.argv
	h.g.mu.Unlock()
	assert.Equal(t, []string{"acp", "--sandbox"}, argv)
	state := h.sink.State()
	assert.Equal(t, []string{testSession}, state.Refs)
	assert.Equal(t, agentstate.Capabilities{Interrupt: true, Steer: true, Resume: true, Images: true, Settings: true}, h.a.Capabilities())
	// agy starts in default, where the adapter approves for it.
	assert.Equal(t, agentstate.Settings{PermissionMode: agentstate.PermissionModeBypass, Model: "gemini-4-neon", Effort: "high"}, h.a.Settings())
	options, err := h.a.SettingOptions(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []agentstate.PermissionMode{agentstate.PermissionModeBypass, agentstate.PermissionModeAsk, agentstate.PermissionModePlan, agentstate.PermissionModeAuto}, options.PermissionModes)
	require.Len(t, options.Models, 2)
	assert.Equal(t, native.ModelOption{ID: "gemini-4-neon", Name: "Gemini 4 Neon", Efforts: []string{"low", "medium", "high"}, DefaultEffort: "high"}, options.Models[0])
}

func TestSkipPermissions(t *testing.T) {
	t.Parallel()
	h := newHarness(t, []string{"--dangerously-skip-permissions"}, "")
	h.handshake()
	options, err := h.a.SettingOptions(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []agentstate.PermissionMode{agentstate.PermissionModeBypass}, options.PermissionModes)
	assert.Equal(t, agentstate.PermissionModeBypass, h.a.Settings().PermissionMode)
	assert.ErrorIs(t, h.a.ApplySettings(context.Background(), agentstate.Settings{PermissionMode: agentstate.PermissionModeAsk}), native.ErrInvalidSetting)
}

func TestStartWithoutLogin(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.g.reply(h.g.expect("initialize"), map[string]any{"protocolVersion": 1})
	h.g.fail(h.g.expect("session/new"), -32000, "Authentication required")
	var err error
	select {
	case err = <-h.startErr:
	case <-time.After(5 * time.Second):
		t.Fatal("Start didn't return")
	}
	var login *native.LoginRequiredError
	require.ErrorAs(t, err, &login)
	assert.Equal(t, "agy acp --login", login.Login.Command)
	assert.True(t, strings.HasPrefix(login.Login.Detail, "Authentication required. Run agy acp --login"), login.Login.Detail)
}

func TestResumeResumesTheSession(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, testSession)
	h.g.reply(h.g.expect("initialize"), map[string]any{"protocolVersion": 1,
		"agentCapabilities": map[string]any{"loadSession": true, "sessionCapabilities": map[string]any{"resume": map[string]any{}}}})
	resume := h.g.expect("session/resume")
	assert.Equal(t, testSession, resume["params"].(map[string]any)["sessionId"])
	h.g.reply(resume, map[string]any{"modes": testSessionResult["modes"]})
	h.started()
	assert.Equal(t, []string{testSession}, h.sink.State().Refs)
	assert.True(t, h.a.Capabilities().Resume)
}

func TestResumeLoadsTheSession(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, testSession)
	h.g.reply(h.g.expect("initialize"), map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true}})
	load := h.g.expect("session/load")
	assert.Equal(t, testSession, load["params"].(map[string]any)["sessionId"])
	// The replay of the session the conversation has already.
	h.g.chunk("user_message_chunk", "earlier")
	h.g.chunk("agent_message_chunk", "earlier answer")
	h.g.reply(load, map[string]any{"modes": testSessionResult["modes"]})
	h.started()
	state := h.sink.State()
	assert.Equal(t, []string{testSession}, state.Refs)
	assert.Empty(t, state.Rich)
	assert.Zero(t, state.Started)
}

func TestFork(t *testing.T) {
	t.Parallel()
	factory, err := NewFactory(Config{})
	require.NoError(t, err)
	_, err = factory(native.Resume{Ref: testSession, Fork: true})
	assert.ErrorIs(t, err, native.ErrUnsupported)
}

func TestTurn(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	prompt := h.turn("list the files")
	blocks := prompt["params"].(map[string]any)["prompt"].([]any)
	assert.Equal(t, map[string]any{"type": "text", "text": "list the files"}, blocks[0])

	h.g.chunk("agent_thought_chunk", "**Listing**\nI will list them.")
	h.g.chunk("agent_thought_chunk", "**Done**\nThat's it.")
	h.g.chunk("agent_message_chunk", "Let me ")
	h.g.chunk("agent_message_chunk", "look.")
	callID := "call-1"
	h.g.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": callID, "status": "in_progress", "title": "ls -la", "kind": "execute"})
	h.g.update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": callID, "status": "completed",
		"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "a.go\nb.go"}}}})
	h.g.update(map[string]any{"sessionUpdate": "usage_update", "used": 1200, "size": 1048576})
	h.g.chunk("agent_message_chunk", "Two files.")
	h.g.reply(prompt, map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 1000, "outputTokens": 50, "cachedReadTokens": 400}})
	h.waitFor("turn_completed:end_turn")

	final := h.sink.Final()
	require.Len(t, final, 4)
	assert.Equal(t, "user", final[0].Role)
	assert.Equal(t, "list the files", final[0].Content[0].Text)

	assert.Equal(t, "assistant", final[1].Role)
	require.Len(t, final[1].Content, 3)
	assert.Equal(t, "**Listing**\nI will list them.\n\n**Done**\nThat's it.", final[1].Content[0].Thinking)
	assert.Equal(t, "Let me look.", final[1].Content[1].Text)
	use := final[1].Content[2]
	assert.Equal(t, "tool_use", use.Type)
	assert.Equal(t, "execute", use.ToolName)
	assert.Equal(t, callID, use.ToolUseID)
	assert.JSONEq(t, `{"title":"ls -la","kind":"execute","command":"ls -la"}`, string(use.ToolInput))

	result := final[2].Content[0]
	assert.Equal(t, "tool_result", result.Type)
	assert.Equal(t, "a.go\nb.go", result.Text)
	assert.Equal(t, "completed", result.Status)

	assert.Equal(t, "Two files.", final[3].Content[0].Text)
	assert.Equal(t, &transcript.Usage{InputTokens: 600, OutputTokens: 50, CacheReadInputTokens: 400}, final[3].Usage)

	state := h.sink.State()
	assert.Equal(t, 1, state.Started)
	require.NotEmpty(t, state.Usage)
	assert.Equal(t, &agentstate.ContextUsage{Used: 1200, Size: 1048576}, state.Usage[len(state.Usage)-1].Context)
	assert.NotEmpty(t, state.Events)

	// The next turn can start.
	h.g.reply(h.turn("again"), map[string]any{"stopReason": "end_turn"})
	require.Eventually(t, func() bool { return len(h.sink.State().Results) == 2 }, 5*time.Second, 5*time.Millisecond)
}

func TestTurnActive(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	h.turn("one")
	assert.ErrorIs(t, h.a.StartTurn(context.Background(), native.Input{Text: "two"}), native.ErrTurnActive)
}

func TestSteer(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	assert.ErrorIs(t, h.a.Steer(context.Background(), native.Input{Text: "x"}), native.ErrNoActiveTurn)
	first := h.turn("run sleep 15, then say ALPHA")
	h.g.chunk("agent_message_chunk", "Waiting.")
	done := make(chan error, 1)
	go func() { done <- h.a.Steer(context.Background(), native.Input{Text: "also say BETA"}) }()
	second := h.g.expect("session/prompt")
	assert.Equal(t, "also say BETA", second["params"].(map[string]any)["prompt"].([]any)[0].(map[string]any)["text"])
	// agy took it: it answers the first prompt, and the turn goes on.
	h.g.reply(first, map[string]any{"stopReason": "end_turn"})
	require.NoError(t, <-done)
	h.g.chunk("agent_message_chunk", "ALPHA BETA")
	h.g.reply(second, map[string]any{"stopReason": "end_turn"})
	h.waitFor("turn_completed:end_turn")
	assert.Len(t, h.sink.State().Results, 1)
	var texts []string
	for _, m := range h.sink.Final() {
		texts = append(texts, m.Role+": "+m.Content[0].Text)
	}
	assert.Equal(t, []string{"user: run sleep 15, then say ALPHA", "assistant: Waiting.", "user: also say BETA", "assistant: ALPHA BETA"}, texts)
}

func TestSteerRefused(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	first := h.turn("work")
	done := make(chan error, 1)
	go func() { done <- h.a.Steer(context.Background(), native.Input{Text: "more"}) }()
	h.g.fail(h.g.expect("session/prompt"), -32603, "Can't add this prompt: the running prompt is waiting for a permission")
	assert.ErrorContains(t, <-done, "waiting for a permission")
	// The first prompt still ends the turn.
	h.g.reply(first, map[string]any{"stopReason": "end_turn"})
	h.waitFor("turn_completed:end_turn")
}

func TestSteerWhileAnApprovalWaits(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	h.ask()
	h.turn("edit it")
	h.g.send(permissionRequest(8, "call-8"))
	require.Eventually(t, func() bool { return len(h.sink.State().Requests) == 1 }, 5*time.Second, 5*time.Millisecond)
	assert.ErrorContains(t, h.a.Steer(context.Background(), native.Input{Text: "more"}), "answer it")
}

func TestInterrupt(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	prompt := h.turn("work")
	h.g.chunk("agent_message_chunk", "Working")
	require.NoError(t, h.a.Interrupt(context.Background()))
	cancel := h.g.expect("session/cancel")
	assert.Nil(t, cancel["id"])
	h.g.reply(prompt, map[string]any{"stopReason": "cancelled"})
	h.waitFor("turn_completed:interrupted")
	assert.ErrorIs(t, h.a.Interrupt(context.Background()), native.ErrNoActiveTurn)
}

func TestInterruptDeadline(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	h.turn("work")
	require.NoError(t, h.a.Interrupt(context.Background()))
	h.g.expect("session/cancel")
	// Antigravity CLI never answers the prompt.
	require.Eventually(t, func() bool {
		// Not past a timer that is due: the mock clock refuses that.
		step := time.Second
		if next, ok := h.clock.Peek(); ok && next < step {
			step = next
		}
		h.clock.Advance(step)
		return len(h.sink.State().Results) == 1
	}, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, native.StopReasonInterrupted, h.sink.State().Results[0].StopReason)
}

// permissionRequest is agy asking to edit main.go.
func permissionRequest(id int, callID string) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "method": "session/request_permission", "params": map[string]any{
		"sessionId": testSession,
		"toolCall":  map[string]any{"toolCallId": callID, "status": "pending", "title": "Edit main.go", "kind": "edit"},
		"options": []any{
			map[string]any{"optionId": "always", "name": "Always allow", "kind": "allow_always"},
			map[string]any{"optionId": "once", "name": "Allow", "kind": "allow_once"},
			map[string]any{"optionId": "deny", "name": "Deny", "kind": "reject_once"},
		},
	}}
}

func TestBypassApproves(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	prompt := h.turn("edit it")
	h.g.send(permissionRequest(4, "call-4"))
	answer := h.g.next()
	assert.EqualValues(t, 4, answer["id"])
	assert.Equal(t, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "once"}}, answer["result"])
	h.g.reply(prompt, map[string]any{"stopReason": "end_turn"})
	h.waitFor("turn_completed:end_turn")
	assert.Empty(t, h.sink.State().Requests)
}

func TestSwitchToBypassApprovesWhatWaits(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	h.ask()
	h.turn("edit it")
	h.g.send(permissionRequest(5, "call-5"))
	require.Eventually(t, func() bool { return len(h.sink.State().Requests) == 1 }, 5*time.Second, 5*time.Millisecond)
	done := make(chan error, 1)
	go func() {
		done <- h.a.ApplySettings(context.Background(), agentstate.Settings{PermissionMode: agentstate.PermissionModeBypass})
	}()
	mode := h.g.expect("session/set_mode")
	assert.Equal(t, "default", mode["params"].(map[string]any)["modeId"])
	h.g.reply(mode, map[string]any{})
	require.NoError(t, <-done)
	answer := h.g.next()
	assert.EqualValues(t, 5, answer["id"])
	assert.Equal(t, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "once"}}, answer["result"])
	assert.Contains(t, h.sink.State().Closed, h.sink.State().Requests[0].ID)
}

func TestPermission(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	h.ask()
	prompt := h.turn("edit it")
	callID := "call-2"
	h.g.send(map[string]any{"jsonrpc": "2.0", "id": 0, "method": "session/request_permission", "params": map[string]any{
		"sessionId": testSession,
		"toolCall": map[string]any{"toolCallId": callID, "status": "pending", "title": "main.go: old => new", "kind": "edit",
			"locations": []any{map[string]any{"path": "/work/main.go"}},
			"content":   []any{map[string]any{"type": "diff", "path": "/work/main.go", "oldText": "old", "newText": "new"}}},
		"options": []any{
			map[string]any{"optionId": "proceed_always", "name": "Allow for this session", "kind": "allow_always"},
			map[string]any{"optionId": "proceed_once", "name": "Allow", "kind": "allow_once"},
			map[string]any{"optionId": "cancel", "name": "Reject", "kind": "reject_once"},
		},
	}})
	require.Eventually(t, func() bool { return len(h.sink.State().Requests) == 1 }, 5*time.Second, 5*time.Millisecond)
	req := h.sink.State().Requests[0]
	assert.Equal(t, agentstate.RequestKindApproval, req.Kind)
	assert.Equal(t, "main.go: old => new", req.Title)
	assert.Equal(t, "edit", req.ToolName)
	assert.Equal(t, callID, req.ToolUseID)
	assert.Equal(t, []agentstate.RequestOption{
		{ID: "proceed_always", Label: "Allow for this session", Kind: agentstate.OptionKindAllowAlways},
		{ID: "proceed_once", Label: "Allow", Kind: agentstate.OptionKindAllow},
		{ID: "cancel", Label: "Reject", Kind: agentstate.OptionKindDeny},
	}, req.Options)

	assert.ErrorIs(t, h.a.Respond(context.Background(), req.ID, agentstate.Response{OptionID: "nope"}), native.ErrInvalidResponse)
	require.NoError(t, h.a.Respond(context.Background(), req.ID, agentstate.Response{OptionID: "proceed_once"}))
	answer := h.g.next()
	assert.EqualValues(t, 0, answer["id"])
	assert.Equal(t, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "proceed_once"}}, answer["result"])
	assert.ErrorIs(t, h.a.Respond(context.Background(), req.ID, agentstate.Response{OptionID: "proceed_once"}), native.ErrRequestNotFound)

	h.g.update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": callID, "status": "completed",
		"content": []any{map[string]any{"type": "diff", "path": "/work/main.go", "oldText": "old", "newText": "new"}}})
	h.g.reply(prompt, map[string]any{"stopReason": "end_turn"})
	h.waitFor("turn_completed:end_turn")
	final := h.sink.Final()
	result := final[len(final)-1].Content[0]
	assert.Equal(t, "Edited /work/main.go", result.Text)
}

func TestInterruptCancelsPermissions(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	h.ask()
	prompt := h.turn("run it")
	h.g.send(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "session/request_permission", "params": map[string]any{
		"sessionId": testSession,
		"toolCall":  map[string]any{"toolCallId": "call-3", "title": "rm -rf build"},
		"options":   []any{map[string]any{"optionId": "proceed_once", "name": "Allow", "kind": "allow_once"}},
	}})
	require.Eventually(t, func() bool { return len(h.sink.State().Requests) == 1 }, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, h.a.Interrupt(context.Background()))
	// The cancel and the cancelled answer, in either order.
	got := map[string]map[string]any{}
	for range 2 {
		m := h.g.next()
		if m["method"] == "session/cancel" {
			got["cancel"] = m
		} else {
			got["answer"] = m
		}
	}
	require.Contains(t, got, "cancel")
	assert.Equal(t, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, got["answer"]["result"])
	h.g.reply(prompt, map[string]any{"stopReason": "cancelled"})
	h.waitFor("turn_completed:interrupted")
	assert.Contains(t, h.sink.State().Closed, h.sink.State().Requests[0].ID)
}

func TestUnknownRequest(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	h.g.send(map[string]any{"jsonrpc": "2.0", "id": 3, "method": "fs/read_text_file", "params": map[string]any{"path": "/etc/passwd"}})
	answer := h.g.next()
	assert.EqualValues(t, 3, answer["id"])
	assert.EqualValues(t, jsonrpc.CodeMethodNotFound, answer["error"].(map[string]any)["code"])
}

func TestTurnErrors(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		code    int
		message string
		want    native.StopReason
		login   bool
	}{
		{"rate limit", 429, "Rate limit exceeded. Try again later.", native.StopReasonTransient, false},
		{"quota", 429, "You have exhausted your capacity on this model. Your quota will reset after 2h.", native.StopReasonLimited, false},
		{"login", -32000, "Authentication required.", native.StopReasonError, true},
		{"other", 500, "Unknown stream execution error.", native.StopReasonTransient, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, nil, "")
			h.handshake()
			h.g.fail(h.turn("hi"), test.code, test.message)
			require.Eventually(t, func() bool { return len(h.sink.State().Results) == 1 }, 5*time.Second, 5*time.Millisecond)
			state := h.sink.State()
			assert.Equal(t, test.want, state.Results[0].StopReason)
			assert.Equal(t, test.message, state.Results[0].Error)
			assert.Equal(t, test.login, len(state.Logins) == 1)
			assert.Equal(t, 1, state.Started)
		})
	}
}

func TestApplySettings(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	done := make(chan error, 1)
	go func() {
		done <- h.a.ApplySettings(context.Background(), agentstate.Settings{PermissionMode: agentstate.PermissionModePlan, Model: "claude-opus-5-5", Effort: "low"})
	}()
	mode := h.g.expect("session/set_mode")
	assert.Equal(t, "plan", mode["params"].(map[string]any)["modeId"])
	h.g.reply(mode, map[string]any{})
	model := h.g.expect("session/set_config_option")
	assert.Equal(t, map[string]any{"sessionId": testSession, "configId": "model", "value": "claude-opus-5-5"}, model["params"])
	h.g.reply(model, map[string]any{})
	effort := h.g.expect("session/set_config_option")
	assert.Equal(t, map[string]any{"sessionId": testSession, "configId": "thought_level", "value": "low"}, effort["params"])
	h.g.reply(effort, map[string]any{})
	require.NoError(t, <-done)
	assert.Equal(t, agentstate.Settings{PermissionMode: agentstate.PermissionModePlan, Model: "claude-opus-5-5", Effort: "low"}, h.a.Settings())

	assert.ErrorIs(t, h.a.ApplySettings(context.Background(), agentstate.Settings{Effort: "max"}), native.ErrInvalidSetting)
	assert.ErrorIs(t, h.a.ApplySettings(context.Background(), agentstate.Settings{Model: "gpt-5"}), native.ErrInvalidSetting)

	// agy reports a mode it switched to itself.
	h.g.update(map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": "accept-edits"})
	h.waitFor("settings:")
	assert.Equal(t, agentstate.PermissionMode(""), h.a.Settings().PermissionMode)
}

func TestModelWithoutConfigOption(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.g.reply(h.g.expect("initialize"), map[string]any{"protocolVersion": 1})
	h.g.reply(h.g.expect("session/new"), map[string]any{"sessionId": testSession, "modes": testSessionResult["modes"], "models": testSessionResult["models"]})
	h.started()
	assert.Equal(t, "gemini-4-neon-high", h.a.Settings().Model)
	done := make(chan error, 1)
	go func() {
		done <- h.a.ApplySettings(context.Background(), agentstate.Settings{Model: "claude-opus-5-5-high"})
	}()
	set := h.g.expect("session/set_model")
	assert.Equal(t, "claude-opus-5-5-high", set["params"].(map[string]any)["modelId"])
	h.g.reply(set, map[string]any{})
	require.NoError(t, <-done)
	assert.Equal(t, "claude-opus-5-5-high", h.a.Settings().Model)
}

func TestConfigOptionUpdate(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	options := testSessionResult["configOptions"].([]any)
	effort := map[string]any{}
	for k, v := range options[1].(map[string]any) {
		effort[k] = v
	}
	effort["currentValue"] = "medium"
	h.g.update(map[string]any{"sessionUpdate": "config_option_update", "configOptions": []any{options[0], effort, options[2]}})
	require.Eventually(t, func() bool { return h.a.Settings().Effort == "medium" }, 5*time.Second, 5*time.Millisecond)
}

func TestExitDuringTurn(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	h.turn("hi")
	h.g.chunk("agent_message_chunk", "Let me look.")
	h.g.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "call-1", "status": "in_progress", "title": "ls", "kind": "execute"})
	h.g.exit()
	require.NoError(t, h.a.Wait())
	// The conversation ends the turn of an agent that exited, and reports
	// the exit once: the adapter doesn't end the turn too.
	assert.Empty(t, h.sink.State().Results)
	final := h.sink.Final()
	require.Len(t, final, 3)
	assert.Equal(t, "Let me look.", final[1].Content[0].Text)
	assert.Equal(t, "failed", final[2].Content[0].Status, "the tool call didn't finish")
	err := h.a.StartTurn(context.Background(), native.Input{Text: "again"})
	assert.True(t, errors.Is(err, errExited), err)
}

// TestExitDuringTurnDropsApprovals: once Antigravity CLI exited during a
// turn, the approvals it waited on can't be answered; the turn is left to
// the conversation.
func TestExitDuringTurnDropsApprovals(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	h.ask()
	h.turn("edit it")
	h.g.send(permissionRequest(6, "call-6"))
	require.Eventually(t, func() bool { return len(h.sink.State().Requests) == 1 }, 5*time.Second, 5*time.Millisecond)
	id := h.sink.State().Requests[0].ID
	h.g.exit()
	require.NoError(t, h.a.Wait())
	err := h.a.Respond(context.Background(), id, agentstate.Response{OptionID: "once"})
	assert.ErrorIs(t, err, native.ErrRequestNotFound)
	assert.Empty(t, h.sink.State().Results, "the conversation ends the turn")
}

func TestPermissionWithStringID(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	h.ask()
	h.turn("edit it")
	// agy's own ids are strings.
	req := permissionRequest(0, "call-6")
	req["id"] = "2"
	h.g.send(req)
	require.Eventually(t, func() bool { return len(h.sink.State().Requests) == 1 }, 5*time.Second, 5*time.Millisecond)
	id := h.sink.State().Requests[0].ID
	assert.NotContains(t, id, `"`)
	require.NoError(t, h.a.Respond(context.Background(), id, agentstate.Response{OptionID: "once"}))
	assert.Equal(t, "2", h.g.next()["id"])
}

// quotaOutput is what agy 1.5.21 prints for `agy -p /quota`.
const quotaOutput = "Gemini Models\tWeekly Limit Remaining\t100%\t2030-12-09T03:56:36Z\n" +
	"Gemini Models\tFive Hour Limit Remaining\t8%\t2030-12-02T08:56:36Z\n" +
	"Claude and GPT models\tWeekly Limit Remaining\t0%\t2030-12-09T03:57:08Z\n"

func TestParseQuota(t *testing.T) {
	t.Parallel()
	limits := parseQuota(quotaOutput+"Upgrade\thttps://antigravity.google\n", time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	require.Len(t, limits, 3)
	assert.Equal(t, "gemini_models_seven_day", limits[0].ID)
	assert.Equal(t, "Weekly limit (Gemini Models)", limits[0].Label)
	assert.Equal(t, 7*24*60*60, limits[0].WindowSeconds)
	assert.Equal(t, 0.0, *limits[0].UsedPercent)
	assert.Equal(t, agentstate.RateLimitAllowed, limits[0].Status)
	assert.Equal(t, time.Date(2030, 12, 9, 3, 56, 36, 0, time.UTC), *limits[0].ResetsAt)
	assert.Equal(t, "gemini_models_five_hour", limits[1].ID)
	assert.Equal(t, "5-hour limit (Gemini Models)", limits[1].Label)
	assert.Equal(t, 5*60*60, limits[1].WindowSeconds)
	assert.Equal(t, 92.0, *limits[1].UsedPercent)
	assert.Equal(t, agentstate.RateLimitAllowedWarning, limits[1].Status)
	assert.Equal(t, "claude_and_gpt_models_seven_day", limits[2].ID)
	assert.Equal(t, agentstate.RateLimitRejected, limits[2].Status)
	assert.Empty(t, parseQuota("Error: no quota\n", time.Now()))
}

func TestQuotaWithTheUsage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.quotaMu.Lock()
	h.quotaOut = quotaOutput
	h.quotaMu.Unlock()
	h.handshake()
	// Read once the session opened, and kept beside the context.
	require.Eventually(t, func() bool {
		u := h.sink.State().Usage
		return len(u) > 0 && len(u[len(u)-1].RateLimits) == 3
	}, 5*time.Second, 5*time.Millisecond)
	h.g.update(map[string]any{"sessionUpdate": "usage_update", "used": 100, "size": 1000})
	require.Eventually(t, func() bool {
		u := h.sink.State().Usage
		last := u[len(u)-1]
		return last.Context != nil && len(last.RateLimits) == 3
	}, 5*time.Second, 5*time.Millisecond)
	// And again after a turn.
	h.g.reply(h.turn("hi"), map[string]any{"stopReason": "end_turn"})
	h.waitFor("turn_completed:end_turn")
	require.Eventually(t, func() bool {
		h.quotaMu.Lock()
		defer h.quotaMu.Unlock()
		return h.quotaRuns >= 2
	}, 5*time.Second, 5*time.Millisecond)
}

func TestNoQuota(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	require.Eventually(t, func() bool {
		h.quotaMu.Lock()
		defer h.quotaMu.Unlock()
		return h.quotaRuns == 1
	}, 5*time.Second, 5*time.Millisecond)
	for _, u := range h.sink.State().Usage {
		assert.Empty(t, u.RateLimits)
	}
}

// quotaRunCount returns how many times the quota was read.
func (h *harness) quotaRunCount() int {
	h.quotaMu.Lock()
	defer h.quotaMu.Unlock()
	return h.quotaRuns
}

// A turn that ends while the adapter closes reads no quota: the loop it
// would report to is going away.
func TestNoQuotaAfterClose(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	require.Eventually(t, func() bool { return h.quotaRunCount() == 1 && !h.a.quotaBusy.Load() }, 5*time.Second, 5*time.Millisecond)
	prompt := h.turn("hi")
	h.waitFor("turn_started")
	closed := make(chan struct{})
	go func() {
		_ = h.a.Close()
		close(closed)
	}()
	h.g.expect("session/cancel")
	h.g.reply(prompt, map[string]any{"stopReason": "cancelled"})
	<-closed
	h.waitFor("turn_completed:interrupted")
	// A read that started would still be busy, or counted.
	assert.False(t, h.a.quotaBusy.Load())
	assert.Equal(t, 1, h.quotaRunCount())
}

// Close stops a quota read under way.
func TestCloseStopsTheQuotaRead(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	hang := make(chan error, 1)
	h.quotaMu.Lock()
	h.quotaHang = hang
	h.quotaMu.Unlock()
	h.handshake()
	require.Eventually(t, func() bool { return h.quotaRunCount() == 1 }, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, h.a.Close())
	select {
	case err := <-hang:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("Close didn't stop the quota read")
	}
}
