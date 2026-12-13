package agy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/nativetest"
	"github.com/coder/agentapi/lib/native/procutil"
)

// fakeAgy plays Antigravity CLI's side of ACP: the test reads what the
// adapter wrote and writes Antigravity CLI's lines.
type fakeAgy struct {
	t *testing.T

	stdinR  *io.PipeReader
	stdinW  *io.PipeWriter
	stdoutR *io.PipeReader
	stdoutW *io.PipeWriter

	in chan map[string]any

	mu       sync.Mutex
	argv     []string
	exitCh   chan struct{}
	exitOnce sync.Once
}

func newFakeAgy(t *testing.T) *fakeAgy {
	f := &fakeAgy{t: t, in: make(chan map[string]any, 64), exitCh: make(chan struct{})}
	f.stdinR, f.stdinW = io.Pipe()
	f.stdoutR, f.stdoutW = io.Pipe()
	go f.read()
	t.Cleanup(f.exit)
	return f
}

func (f *fakeAgy) start(c procutil.Command) (procutil.Process, error) {
	f.mu.Lock()
	f.argv = c.Args
	f.mu.Unlock()
	return f, nil
}

func (f *fakeAgy) read() {
	r := bufio.NewReader(f.stdinR)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			var m map[string]any
			if json.Unmarshal(line, &m) == nil {
				f.in <- m
			}
		}
		if err != nil {
			// Like Antigravity CLI, exit once stdin closes.
			f.exit()
			return
		}
	}
}

func (f *fakeAgy) exit() {
	f.exitOnce.Do(func() {
		_ = f.stdoutW.Close()
		_ = f.stdinR.Close()
		close(f.exitCh)
	})
}

func (f *fakeAgy) Stdin() io.WriteCloser { return f.stdinW }
func (f *fakeAgy) Stdout() io.Reader     { return f.stdoutR }
func (f *fakeAgy) Wait() error           { <-f.exitCh; return nil }
func (f *fakeAgy) Terminate() error      { f.exit(); return errors.New("terminated") }
func (f *fakeAgy) Kill() error           { f.exit(); return nil }
func (f *fakeAgy) StderrTail() string    { return "" }

// next returns the next message the adapter wrote.
func (f *fakeAgy) next() map[string]any {
	f.t.Helper()
	select {
	case m := <-f.in:
		return m
	case <-time.After(5 * time.Second):
		f.t.Fatal("timed out waiting for the adapter")
		return nil
	}
}

// expect returns the next message, which must call method.
func (f *fakeAgy) expect(method string) map[string]any {
	f.t.Helper()
	m := f.next()
	require.Equal(f.t, method, m["method"], "message %v", m)
	return m
}

// send writes a line of Antigravity CLI's output.
func (f *fakeAgy) send(v any) {
	f.t.Helper()
	data, err := json.Marshal(v)
	require.NoError(f.t, err)
	_, err = f.stdoutW.Write(append(data, '\n'))
	require.NoError(f.t, err)
}

// reply answers request m with result.
func (f *fakeAgy) reply(m map[string]any, result any) {
	f.send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": result})
}

// fail answers request m with an error.
func (f *fakeAgy) fail(m map[string]any, code int, message string) {
	f.send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "error": map[string]any{"code": code, "message": message}})
}

// update sends a session/update notification.
func (f *fakeAgy) update(u map[string]any) {
	f.send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": testSession, "update": u}})
}

func (f *fakeAgy) chunk(kind, text string) {
	f.update(map[string]any{"sessionUpdate": kind, "content": map[string]any{"type": "text", "text": text}})
}

const testSession = "0b9d6f1e-1d2c-4a8e-9a1d-3c7d5e6f7a8b"

// testSessionResult is what agy 1.5.21 answers session/new with, cut
// short: availableModels has each model once per thinking level, the
// model option each model once.
var testSessionResult = map[string]any{
	"sessionId": testSession,
	"modes": map[string]any{
		"availableModes": []any{
			map[string]any{"id": "default", "name": "Default"},
			map[string]any{"id": "accept-edits", "name": "Accept edits"},
			map[string]any{"id": "plan", "name": "Plan"},
			map[string]any{"id": "auto", "name": "Auto"},
		},
		"currentModeId": "default",
	},
	"models": map[string]any{
		"availableModels": []any{
			map[string]any{"modelId": "gemini-4-neon-high", "name": "Gemini 4 Neon (High)"},
			map[string]any{"modelId": "gemini-4-neon-low", "name": "Gemini 4 Neon (Low)"},
			map[string]any{"modelId": "claude-opus-5-5-high", "name": "Claude Opus 5.5 (High)"},
		},
		"currentModelId": "gemini-4-neon-high",
	},
	"configOptions": []any{
		map[string]any{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": "gemini-4-neon",
			"options": []any{map[string]any{"value": "gemini-4-neon", "name": "Gemini 4 Neon"}, map[string]any{"value": "claude-opus-5-5", "name": "Claude Opus 5.5"}}},
		map[string]any{"id": "thought_level", "name": "Thinking Level", "category": "thought_level", "type": "select", "currentValue": "high",
			"options": []any{map[string]any{"group": "levels", "name": "Levels", "options": []any{
				map[string]any{"value": "low", "name": "Low"}, map[string]any{"value": "medium", "name": "Medium"}, map[string]any{"value": "high", "name": "High"},
			}}}},
		map[string]any{"id": "mode", "name": "Mode", "category": "mode", "type": "select", "currentValue": "default",
			"options": []any{map[string]any{"value": "default", "name": "Default"}, map[string]any{"value": "plan", "name": "Plan"}}},
	},
}

type harness struct {
	t     *testing.T
	g     *fakeAgy
	a     *Adapter
	sink  *nativetest.Sink
	clock *quartz.Mock

	startErr chan error
	// quotaOut is what the fake `agy -p /quota` prints; quotaRuns counts
	// its runs. With quotaHang set, a run waits for its ctx to end and
	// sends its error there.
	quotaMu   sync.Mutex
	quotaOut  string
	quotaRuns int
	quotaHang chan error
}

func (h *harness) quota(ctx context.Context) (string, error) {
	h.quotaMu.Lock()
	h.quotaRuns++
	hang := h.quotaHang
	h.quotaMu.Unlock()
	if hang != nil {
		<-ctx.Done()
		hang <- ctx.Err()
		return "", ctx.Err()
	}
	h.quotaMu.Lock()
	defer h.quotaMu.Unlock()
	if h.quotaOut == "" {
		return "Error: no quota with an API key\n", errors.New("exit status 2")
	}
	return h.quotaOut, nil
}

func newHarness(t *testing.T, args []string, resumeRef string) *harness {
	t.Helper()
	return newHarnessWith(t, args, resumeRef, nil)
}

// newHarnessWith is newHarness with setup run on the adapter before it
// starts.
func newHarnessWith(t *testing.T, args []string, resumeRef string, setup func(*Adapter)) *harness {
	t.Helper()
	h := &harness{t: t, g: newFakeAgy(t), sink: nativetest.NewSink(t), clock: quartz.NewMock(t), startErr: make(chan error, 1)}
	cfg := Config{CWD: "/work", StartProcess: h.g.start, Clock: h.clock, Quota: h.quota}
	if !testing.Verbose() {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	h.a = newAdapter(cfg, args, resumeRef)
	if setup != nil {
		setup(h.a)
	}
	h.a.sess.Host.InterruptGrace, h.a.sess.Host.StdinGrace, h.a.sess.Host.TermGrace = time.Second, time.Second, time.Second
	h.sink.CheckUnlocked(func() { h.a.Settings() })
	t.Cleanup(func() { _ = h.a.Close() })
	go func() { h.startErr <- h.a.Start(context.Background(), h.sink) }()
	return h
}

// handshake answers initialize and the session request.
func (h *harness) handshake() {
	h.t.Helper()
	h.handshakeWith(testSessionResult)
}

// handshakeWith is handshake with session/new answered with result.
func (h *harness) handshakeWith(result map[string]any) {
	h.t.Helper()
	init := h.g.expect("initialize")
	h.g.reply(init, map[string]any{
		"protocolVersion":   1,
		"agentInfo":         map[string]any{"name": "Antigravity ACP Server", "version": "1.5.21"},
		"agentCapabilities": map[string]any{"loadSession": true, "promptCapabilities": map[string]any{"image": true}, "sessionCapabilities": map[string]any{"resume": map[string]any{}}},
	})
	open := h.g.expect("session/new")
	h.g.reply(open, result)
	h.started()
}

func (h *harness) started() {
	h.t.Helper()
	select {
	case err := <-h.startErr:
		require.NoError(h.t, err)
	case <-time.After(5 * time.Second):
		h.t.Fatal("Start didn't return")
	}
}

// waitFor waits until the sink's log has entry.
func (h *harness) waitFor(entry string) {
	h.t.Helper()
	require.Eventually(h.t, func() bool {
		for _, e := range h.sink.State().Log {
			if e == entry {
				return true
			}
		}
		return false
	}, 5*time.Second, 5*time.Millisecond, "waiting for %q in %v", entry, h.sink.State().Log)
}

// turn starts a turn and returns the prompt request.
func (h *harness) turn(text string) map[string]any {
	h.t.Helper()
	require.NoError(h.t, h.a.StartTurn(context.Background(), native.Input{Text: text}))
	return h.g.expect("session/prompt")
}

// ask switches the session to ask, where agy's requests come to the user.
func (h *harness) ask() {
	h.t.Helper()
	done := make(chan error, 1)
	go func() {
		done <- h.a.ApplySettings(context.Background(), agentstate.Settings{PermissionMode: agentstate.PermissionModeAsk})
	}()
	h.g.reply(h.g.expect("session/set_mode"), map[string]any{})
	require.NoError(h.t, <-done)
}
