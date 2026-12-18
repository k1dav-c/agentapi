package sessions

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/drift"
	"github.com/coder/agentapi/lib/pricing"
)

// appendLines appends lines to a log and gives it back its modification
// time, as a coarse clock does for most appends.
func appendLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	require.NoError(t, err)
	for _, line := range lines {
		_, err = f.WriteString(line)
		require.NoError(t, err)
	}
	require.NoError(t, f.Close())
	require.NoError(t, os.Chtimes(path, info.ModTime(), info.ModTime()))
}

func TestStoreReadsWhatTheAgentAppends(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	dir := filepath.Join(config, "projects", "-w")
	path := filepath.Join(dir, "s1.jsonl")
	writeLog(t, path, time.Now(),
		claudePromptLine("s1", "2026-10-20T10:00:00.000Z", "Fix the bug"),
		claudeCall("s1", "2026-10-20T10:00:05.000Z", "msg_1", 10, 20000, 0, 0, 200),
	)
	store := newStore(t, "claude", "/w")
	d, err := store.Costs()
	require.NoError(t, err)
	assert.Equal(t, 1, d.Cost("s1").Calls)

	// The call goes on, a second one starts and the user writes again:
	// the modification time stays, the size tells.
	appendLines(t, path,
		claudeCall("s1", "2026-10-20T10:00:06.000Z", "msg_1", 10, 20000, 0, 0, 500)+"\n",
		claudePromptLine("s1", "2026-10-20T10:01:00.000Z", "And the tests")+"\n",
		claudeCall("s1", "2026-10-20T10:01:05.000Z", "msg_2", 5, 21000, 0, 0, 100)[:40],
	)
	d, err = store.Costs()
	require.NoError(t, err)
	c := d.Cost("s1")
	assert.Equal(t, 1, c.Calls, "the line being written waits")
	assert.Equal(t, 500, c.Tokens.Output, "the call's later line counts")
	list, err := store.List(10)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, 2, list[0].Prompts)

	appendLines(t, path, claudeCall("s1", "2026-10-20T10:01:05.000Z", "msg_2", 5, 21000, 0, 0, 100)[40:]+"\n")
	d, err = store.Costs()
	require.NoError(t, err)
	assert.Equal(t, 2, d.Cost("s1").Calls)
	opus, _ := pricing.Builtin().Lookup("claude-opus-5-5")
	want := opus.Cost(pricing.Tokens{Input: 10, CacheRead: 20000, Output: 500}) + opus.Cost(pricing.Tokens{Input: 5, CacheRead: 21000, Output: 100})
	assert.InDelta(t, want, d.Total.USD, 1e-12)

	// A log rewritten in place is read again.
	writeLog(t, path, time.Now(),
		claudePromptLine("s1", "2026-10-20T10:00:00.000Z", "Something else entirely, and longer than that"),
		claudeCall("s1", "2026-10-20T10:00:05.000Z", "msg_9", 10, 20000, 0, 0, 200),
		claudeCall("s1", "2026-10-20T10:00:06.000Z", "msg_9", 10, 20000, 0, 0, 900),
	)
	d, err = store.Costs()
	require.NoError(t, err)
	assert.Equal(t, 1, d.Cost("s1").Calls)
	assert.Equal(t, 900, d.Cost("s1").Tokens.Output)
	list, err = store.List(10)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, 1, list[0].Prompts)
	assert.Equal(t, "Something else entirely, and longer than that", list[0].FirstPrompt)
}

func TestStoreForgetsLogsThatAreGone(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	dir := filepath.Join(config, "projects", "-w")
	for _, id := range []string{"s1", "s2"} {
		writeLog(t, filepath.Join(dir, id+".jsonl"), time.Now(),
			claudePromptLine(id, "2026-10-20T10:00:00.000Z", "Hi"),
			claudeCall(id, "2026-10-20T10:00:05.000Z", "msg_"+id, 10, 20000, 0, 0, 200))
	}
	writeLog(t, filepath.Join(dir, "s1", "subagents", "agent-a1.jsonl"), time.Now(),
		claudeCall("s1", "2026-10-20T10:00:06.000Z", "msg_sub", 3, 1000, 0, 0, 100))
	store := newStore(t, "claude", "/w")
	d, err := store.Costs()
	require.NoError(t, err)
	assert.Len(t, d.Sessions, 2)
	assert.Equal(t, 2, store.logs.Len())
	assert.Equal(t, 1, store.subs.Len())

	require.NoError(t, os.RemoveAll(filepath.Join(dir, "s1")))
	require.NoError(t, os.Remove(filepath.Join(dir, "s1.jsonl")))
	d, err = store.Costs()
	require.NoError(t, err)
	assert.Len(t, d.Sessions, 1)
	assert.Equal(t, 1, store.logs.Len(), "what was read of a log that is gone is forgotten")
	assert.Zero(t, store.subs.Len())
	_, err = store.ReadHistory("s1")
	assert.ErrorIs(t, err, ErrSessionNotFound)
}

func TestConcurrentCostsShareAReading(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	writeLog(t, filepath.Join(config, "projects", "-w", "s1.jsonl"), time.Now(),
		claudePromptLine("s1", "2026-10-20T10:00:00.000Z", "Fix the bug"),
		claudeCall("s1", "2026-10-20T10:00:05.000Z", "msg_1", 10, 20000, 0, 0, 200))
	store := newStore(t, "claude", "/w")
	// A reading that takes a while, as one of a long log does.
	store.costPass = func() { time.Sleep(200 * time.Millisecond) }
	var (
		wg    sync.WaitGroup
		start = make(chan struct{})
	)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			d, err := store.Costs()
			assert.NoError(t, err)
			assert.Equal(t, 1, d.Cost("s1").Calls)
		}()
	}
	close(start)
	wg.Wait()
	assert.LessOrEqual(t, store.costPasses.Load(), int64(2), "the calls share a reading")
}

// A log holding records its format doesn't know is reported once, with
// the agent's version: the agent may have changed its format.
func TestStoreReportsFormatDrift(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	path := filepath.Join(config, "projects", "-w", "s1.jsonl")
	writeLog(t, path, time.Now(),
		`{"type":"user","timestamp":"2026-10-20T10:00:00.000Z","sessionId":"s1","version":"2.9.0","message":{"role":"user","content":"Hi"}}`,
		`{"type":"brand-new","sessionId":"s1"}`,
		`{"type":"assistant","timestamp":"2026-10-20T10:00:01.000Z","sessionId":"s1","message":{"id":"m1","content":[{"type":"text","text":"cut`)
	var out strings.Builder
	store, err := New("claude", "/w", Config{Logger: slog.New(slog.NewTextHandler(&out, nil))})
	require.NoError(t, err)
	_, err = store.Costs()
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(out.String(), "level=WARN"))
	assert.Contains(t, out.String(), `agent=claude version=2.9.0`)
	assert.Contains(t, out.String(), `unknown_record_types="\"brand-new\": 1" undecodable_lines=1`)

	appendLines(t, path, `{"type":"brand-new","sessionId":"s1"}`+"\n")
	_, err = store.Costs()
	require.NoError(t, err)
	_, err = store.List(10)
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(out.String(), "level=WARN"), "once per log")
}

// With a collector, the drift of every log goes to it, each record type
// counted once per line, and a key the server saw already isn't logged
// again for another log.
func TestStoreCollectsFormatDrift(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	for _, id := range []string{"s1", "s2"} {
		writeLog(t, filepath.Join(config, "projects", "-w", id+".jsonl"), time.Now(),
			`{"type":"user","timestamp":"2026-10-20T10:00:00.000Z","sessionId":"`+id+`","version":"2.9.0","message":{"role":"user","content":"Hi"}}`,
			`{"type":"brand-new","sessionId":"`+id+`"}`)
	}
	var out strings.Builder
	collector := drift.New(nil)
	store, err := New("claude", "/w", Config{Logger: slog.New(slog.NewTextHandler(&out, nil)), Drift: collector})
	require.NoError(t, err)
	_, err = store.Costs()
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(out.String(), "level=WARN"), "the second log's brand-new is known already: %s", out.String())
	entries := collector.Entries()
	require.Len(t, entries, 1)
	assert.Equal(t, agentstate.DriftLogUnknown, entries[0].Kind)
	assert.Equal(t, "claude", entries[0].Agent)
	assert.Equal(t, "2.9.0", entries[0].Version)
	assert.Equal(t, "brand-new", entries[0].Key)
	assert.Equal(t, 2, entries[0].Count)

	appendLines(t, filepath.Join(config, "projects", "-w", "s1.jsonl"), `{"type":"brand-new","sessionId":"s1"}`+"\n")
	_, err = store.Costs()
	require.NoError(t, err)
	assert.Equal(t, 3, collector.Entries()[0].Count, "only the new line counts")
}

// Stores of one agent in one directory, through a link to it or not, read
// the same logs, and have one scope; another agent, directory or place the
// agent keeps its logs in has another.
func TestScope(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", "")
	work := t.TempDir()
	link := filepath.Join(t.TempDir(), "work")
	require.NoError(t, os.Symlink(work, link))
	scope := func(agentType, cwd string) string { return newStore(t, agentType, cwd).Scope() }

	claude := scope("claude", work)
	assert.Equal(t, claude, scope("claude", link))
	assert.NotEqual(t, claude, scope("codex", work))
	assert.NotEqual(t, claude, scope("pi", work))
	assert.NotEqual(t, claude, scope("claude", t.TempDir()))
	assert.NotEqual(t, scope("codex", work), scope("codex", t.TempDir()))

	configLink := filepath.Join(t.TempDir(), "claude")
	require.NoError(t, os.Symlink(config, configLink))
	t.Setenv("CLAUDE_CONFIG_DIR", configLink)
	assert.Equal(t, claude, scope("claude", work), "a link to the same config directory")
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	assert.NotEqual(t, claude, scope("claude", work))

	pi := scope("pi", work)
	s, err := New("pi", work, Config{PiSessionDir: t.TempDir()})
	require.NoError(t, err)
	assert.NotEqual(t, pi, s.Scope(), "Pi's --session-dir")
}
