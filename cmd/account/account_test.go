package account

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := Cmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestAccountCommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	config := filepath.Join(home, "cfg", "config.yaml")
	dir := filepath.Join(home, "cfg", "accounts", "codex", "work")

	out, err := run(t, "add", "codex", "work", "--config", config)
	require.NoError(t, err)
	assert.Contains(t, out, "The codex account work is "+dir)
	assert.Contains(t, out, "CODEX_HOME="+dir+" codex login --device-auth")
	assert.Contains(t, out, "sessions")
	assert.DirExists(t, dir)

	_, err = run(t, "add", "pi", "work", "--config", config)
	require.ErrorContains(t, err, "accounts are for claude and codex")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "auth.json"), []byte("{}"), 0o600))
	out, err = run(t, "list", "codex", "--config", config)
	require.NoError(t, err)
	assert.Regexp(t, `codex\s+default\s+no\s+-\s+`+filepath.Join(home, ".codex"), out)
	assert.Regexp(t, `codex\s+work\s+yes\s+-\s+`+dir, out)

	out, err = run(t, "list", "--json", "--config", config)
	require.NoError(t, err)
	assert.Contains(t, out, `"claude": [`)

	out, err = run(t, "remove", "codex", "work", "--config", config)
	require.NoError(t, err)
	assert.Contains(t, out, "Removed")
	assert.NoDirExists(t, dir)
	_, err = run(t, "remove", "codex", "default", "--config", config)
	require.Error(t, err)
}
