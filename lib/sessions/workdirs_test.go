package sessions

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A launcher finds the directories from the logs, and a Store of each with
// the home it found them in has the scope an instance there has.
func TestWorkdirsFindTheDirectoriesAndTheInstancesScope(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	writeLog(t, filepath.Join(config, "projects", "-w-a", "s1.jsonl"), time.Now(),
		claudeLine("s1", "/w/a", "2026-10-20T10:00:00.000Z", "Go"),
		claudeCall("s1", "2026-10-20T10:00:05.000Z", "msg_1", 10, 0, 0, 0, 200),
	)
	// Claude Code names /w/b_c's and /w/b-c's directory alike.
	writeLog(t, filepath.Join(config, "projects", "-w-b-c", "s2.jsonl"), time.Now(),
		claudeLine("s2", "/w/b_c", "2026-10-20T11:00:00.000Z", "Go"),
	)
	writeLog(t, filepath.Join(config, "projects", "-w-b-c", "s3.jsonl"), time.Now(),
		claudeLine("s3", "/w/b-c", "2026-10-20T11:00:00.000Z", "Go"),
	)
	// A log that records no directory yet.
	writeLog(t, filepath.Join(config, "projects", "-w-d", "s4.jsonl"), time.Now(), `{"type":"summary","summary":"x"}`)

	w, err := NewWorkdirs("claude", config)
	require.NoError(t, err)
	dirs, err := w.List()
	require.NoError(t, err)
	assert.Equal(t, []string{"/w/a", "/w/b-c", "/w/b_c"}, dirs)

	launcher, err := New("claude", "/w/a", w.Config(Config{}))
	require.NoError(t, err)
	instance := newStore(t, "claude", "/w/a")
	assert.Equal(t, instance.SpendScope(), launcher.SpendScope(), "the same scope as an instance in /w/a")
	assert.NotEqual(t, newStore(t, "claude", "/w/b-c").SpendScope(), instance.SpendScope())
	d, err := launcher.Costs()
	require.NoError(t, err)
	assert.Equal(t, 1, d.Total.Calls)

	// The log that said nothing says it later.
	writeLog(t, filepath.Join(config, "projects", "-w-d", "s4.jsonl"), time.Now(),
		`{"type":"summary","summary":"x"}`, claudeLine("s4", "/w/d", "2026-10-20T12:00:00.000Z", "Go"))
	dirs, err = w.List()
	require.NoError(t, err)
	assert.Equal(t, []string{"/w/a", "/w/b-c", "/w/b_c", "/w/d"}, dirs)
}

// An account's config directory of its own is another scope than the
// default's, with its own logs.
func TestWorkdirsOfAnAccountsHome(t *testing.T) {
	def, account := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", def)
	writeLog(t, filepath.Join(def, "projects", "-w", "s1.jsonl"), time.Now(),
		claudeLine("s1", "/w", "2026-10-20T10:00:00.000Z", "Go"),
		claudeCall("s1", "2026-10-20T10:00:05.000Z", "msg_1", 10, 0, 0, 0, 200),
	)
	writeLog(t, filepath.Join(account, "projects", "-w", "s2.jsonl"), time.Now(),
		claudeLine("s2", "/w", "2026-10-20T10:00:00.000Z", "Go"),
		claudeCall("s2", "2026-10-20T10:00:05.000Z", "msg_2", 10, 0, 0, 0, 300),
		claudeCall("s2", "2026-10-20T10:00:06.000Z", "msg_3", 10, 0, 0, 0, 300),
	)
	w, err := NewWorkdirs("claude", account)
	require.NoError(t, err)
	s, err := New("claude", "/w", w.Config(Config{}))
	require.NoError(t, err)
	assert.NotEqual(t, newStore(t, "claude", "/w").SpendScope(), s.SpendScope())
	d, err := s.Costs()
	require.NoError(t, err)
	assert.Equal(t, 2, d.Total.Calls, "the account's own logs only")
}

func TestWorkdirsOfCodexAndPi(t *testing.T) {
	codex := t.TempDir()
	day := filepath.Join(codex, "sessions", "2026", "10", "20")
	writeLog(t, filepath.Join(day, "rollout-1-t1.jsonl"), time.Now(),
		`{"timestamp":"2026-10-20T10:00:00.000Z","type":"session_meta","payload":{"id":"t1","session_id":"t1","cwd":"/w/x"}}`)
	writeLog(t, filepath.Join(day, "rollout-2-t2.jsonl"), time.Now(),
		`{"timestamp":"2026-10-20T10:00:00.000Z","type":"session_meta","payload":{"id":"t2","session_id":"t1","parent_thread_id":"t1","cwd":"/w/sub"}}`)
	w, err := NewWorkdirs("codex", codex)
	require.NoError(t, err)
	dirs, err := w.List()
	require.NoError(t, err)
	assert.Equal(t, []string{"/w/x"}, dirs, "a subagent's thread isn't a directory's")

	pi := t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", "")
	writeLog(t, filepath.Join(pi, "sessions", "--w-y--", "2026-10-20T10-00-00-000Z_p1.jsonl"), time.Now(),
		`{"type":"session","version":3,"id":"p1","timestamp":"2026-10-20T10:00:00.000Z","cwd":"/w/y"}`)
	w, err = NewWorkdirs("pi", pi)
	require.NoError(t, err)
	dirs, err = w.List()
	require.NoError(t, err)
	assert.Equal(t, []string{"/w/y"}, dirs)
	require.NoError(t, os.RemoveAll(filepath.Join(pi, "sessions")))
	dirs, err = w.List()
	require.NoError(t, err)
	assert.Empty(t, dirs)
}
