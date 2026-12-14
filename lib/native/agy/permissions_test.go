package agy

import (
	"bytes"
	"context"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
)

// callRequest is agy asking for a call of the kind that names paths.
func callRequest(id int, callID, kind string, paths ...string) map[string]any {
	call := map[string]any{"toolCallId": callID, "status": "pending", "title": kind + " call", "kind": kind}
	var locations []any
	for _, p := range paths {
		locations = append(locations, map[string]any{"path": p})
	}
	if locations != nil {
		call["locations"] = locations
	}
	return map[string]any{"jsonrpc": "2.0", "id": id, "method": "session/request_permission", "params": map[string]any{
		"sessionId": testSession,
		"toolCall":  call,
		"options": []any{
			map[string]any{"optionId": "once", "name": "Allow", "kind": "allow_once"},
			map[string]any{"optionId": "deny", "name": "Deny", "kind": "reject_once"},
		},
	}}
}

// sessionIn is testSessionResult with agy starting in mode.
func sessionIn(mode string) map[string]any {
	result := maps.Clone(testSessionResult)
	modes := maps.Clone(result["modes"].(map[string]any))
	modes["currentModeId"] = mode
	result["modes"] = modes
	return result
}

// expectApproved checks that the adapter approved request id by itself,
// with no request for the user.
func (h *harness) expectApproved(id int) {
	h.t.Helper()
	before := len(h.sink.State().Requests)
	answer := h.g.next()
	assert.EqualValues(h.t, id, answer["id"])
	assert.Equal(h.t, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "once"}}, answer["result"])
	assert.Len(h.t, h.sink.State().Requests, before)
}

// expectForwarded checks that request id came to the user: a pending
// approval, which the adapter didn't answer.
func (h *harness) expectForwarded(id int, requests int) {
	h.t.Helper()
	require.Eventually(h.t, func() bool { return len(h.sink.State().Requests) == requests }, 5*time.Second, 5*time.Millisecond)
	req := h.sink.State().Requests[requests-1]
	assert.Equal(h.t, agentstate.RequestKindApproval, req.Kind)
	assert.Contains(h.t, req.ID, "-perm-")
	select {
	case m := <-h.g.in:
		h.t.Fatalf("the adapter answered request %d: %v", id, m)
	default:
	}
}

// Each mode approves, or brings to the user, each kind of request.
func TestPermissionByMode(t *testing.T) {
	t.Parallel()
	type call struct {
		kind  string
		paths []string
	}
	calls := []call{
		{"edit", []string{"/work/main.go"}},
		{"edit", []string{"/etc/passwd"}},
		{"edit", []string{"/work/a.go", "/work/../b.go"}},
		{"edit", nil},
		{"delete", []string{"/work/old.go"}},
		{"move", []string{"/work/a.go", "/work/sub/a.go"}},
		{"execute", []string{"/work"}},
		{"fetch", nil},
		{"read", []string{"/work/main.go"}},
		{"other", nil},
	}
	for _, tc := range []struct {
		name string
		// start is agy's mode at start; apply the mode applied after.
		start string
		apply agentstate.PermissionMode
		// approved are the calls the adapter approves by itself.
		approved []int
		settings agentstate.PermissionMode
	}{
		{name: "default is bypass", start: "default", approved: []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, settings: agentstate.PermissionModeBypass},
		{name: "ask", start: "default", apply: agentstate.PermissionModeAsk, settings: agentstate.PermissionModeAsk},
		{name: "accept-edits", start: "accept-edits", approved: []int{0, 4, 5}},
		{name: "plan", start: "default", apply: agentstate.PermissionModePlan, settings: agentstate.PermissionModePlan},
		{name: "plan at start", start: "plan", settings: agentstate.PermissionModePlan},
		{name: "auto", start: "auto", settings: agentstate.PermissionModeAuto},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, nil, "")
			h.handshakeWith(sessionIn(tc.start))
			if tc.apply != "" {
				done := make(chan error, 1)
				go func() { done <- h.a.ApplySettings(context.Background(), agentstate.Settings{PermissionMode: tc.apply}) }()
				h.g.reply(h.g.expect("session/set_mode"), map[string]any{})
				require.NoError(t, <-done)
			}
			assert.Equal(t, tc.settings, h.a.Settings().PermissionMode)
			h.turn("go")
			forwarded := 0
			for i, c := range calls {
				h.g.send(callRequest(10+i, "call-"+c.kind+string(rune('a'+i)), c.kind, c.paths...))
				if contains(tc.approved, i) {
					h.expectApproved(10 + i)
				} else {
					forwarded++
					h.expectForwarded(10+i, forwarded)
				}
			}
		})
	}
}

func contains(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// As root, a session agy starts in default asks; the user can still
// switch to bypass, which takes effect for the next request.
func TestRootDefaultAsks(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, nil, "", func(a *Adapter) { a.defaultMode = agentstate.PermissionModeAsk })
	h.handshake()
	assert.Equal(t, agentstate.PermissionModeAsk, h.a.Settings().PermissionMode)
	h.turn("go")
	h.g.send(callRequest(1, "call-1", "execute"))
	h.expectForwarded(1, 1)
	h.g.send(callRequest(2, "call-2", "edit", "/work/main.go"))
	h.expectForwarded(2, 2)

	done := make(chan error, 1)
	go func() {
		done <- h.a.ApplySettings(context.Background(), agentstate.Settings{PermissionMode: agentstate.PermissionModeBypass})
	}()
	h.g.reply(h.g.expect("session/set_mode"), map[string]any{})
	require.NoError(t, <-done)
	// The two that waited are approved, then the next one.
	ids := []any{h.g.next()["id"], h.g.next()["id"]}
	assert.ElementsMatch(t, []any{1.0, 2.0}, ids)
	h.g.send(callRequest(3, "call-3", "execute"))
	h.expectApproved(3)
}

// A switch from bypass to ask brings the next request to the user, and a
// switch agy makes itself to accept-edits approves edits only.
func TestModeSwitchAppliesToTheNextRequest(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil, "")
	h.handshake()
	h.turn("go")
	h.g.send(callRequest(1, "call-1", "execute"))
	h.expectApproved(1)

	h.ask()
	h.g.send(callRequest(2, "call-2", "execute"))
	h.expectForwarded(2, 1)
	h.g.send(callRequest(3, "call-3", "edit", "/work/main.go"))
	h.expectForwarded(3, 2)

	h.g.update(map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": "accept-edits"})
	h.waitFor("settings:")
	h.g.send(callRequest(4, "call-4", "edit", "/work/main.go"))
	h.expectApproved(4)
	h.g.send(callRequest(5, "call-5", "execute"))
	h.expectForwarded(5, 3)
}

// The factory picks the default mode from the user AgentAPI runs as, and
// says so once when it is ask.
func TestFactoryDefaultMode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		euid int
		env  []string
		args []string
		want agentstate.PermissionMode
		warn bool
	}{
		{name: "user", euid: 1000, want: agentstate.PermissionModeBypass},
		{name: "root", euid: 0, want: agentstate.PermissionModeAsk, warn: true},
		{name: "root in a sandbox", euid: 0, env: []string{"IS_SANDBOX=1"}, want: agentstate.PermissionModeBypass},
		{name: "root skipping permissions", euid: 0, args: []string{"--dangerously-skip-permissions"}, want: agentstate.PermissionModeAsk},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var logs bytes.Buffer
			env := append([]string{"PATH=/usr/bin"}, tc.env...)
			factory, err := newFactory(Config{Args: tc.args, Env: env, Logger: slog.New(slog.NewTextHandler(&logs, nil))}, tc.euid)
			require.NoError(t, err)
			for range 2 {
				adapter, err := factory(native.Resume{})
				require.NoError(t, err)
				assert.Equal(t, tc.want, adapter.(*Adapter).defaultMode)
			}
			assert.Equal(t, tc.warn, bytes.Count(logs.Bytes(), []byte("runs as root")) == 1, logs.String())
			if !tc.warn {
				assert.NotContains(t, logs.String(), "runs as root")
			}
		})
	}
}

func TestInDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	outside := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0o755))
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "out")))
	require.NoError(t, os.Symlink(filepath.Join(dir, "sub"), filepath.Join(outside, "in")))

	assert.True(t, inDir(dir, filepath.Join(dir, "main.go")))
	assert.True(t, inDir(dir, "sub/new/file.go"))
	assert.True(t, inDir(dir, filepath.Join(outside, "in", "x.go")), "a symlink into the directory")
	assert.False(t, inDir(dir, filepath.Join(dir, "out", "x.go")), "a symlink out of the directory")
	assert.False(t, inDir(dir, "../x.go"))
	assert.False(t, inDir(dir, filepath.Join(dir, "..", filepath.Base(dir)+"x", "y")))
	assert.False(t, inDir(dir, outside))
	assert.False(t, inDir("/work", "/workshop/x"))
	assert.True(t, inDir("/work", "/work/a/../b"))
}
