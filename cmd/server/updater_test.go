package server

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/native/demo"
)

func TestAgentUpdater(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the agent CLI")
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// The update lock goes in the cache directory.
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	// Claude Code updates with `claude update`; built here, not run.
	require.NotNil(t, agentUpdater(instanceapi.AgentTypeClaude, "/usr/local/bin/claude", logger))
	require.Nil(t, agentUpdater(instanceapi.AgentTypeClaude, "claude-wrapper", logger))
	// Antigravity CLI updates with `agy update`; built here, not run.
	require.NotNil(t, agentUpdater(instanceapi.AgentTypeAgy, "/home/me/.local/bin/agy", logger))
	require.Nil(t, agentUpdater(instanceapi.AgentTypeAgy, "agy-wrapper", logger))
	// Codex-type wrappers aren't the Codex CLI and have no update command.
	require.Nil(t, agentUpdater(instanceapi.AgentTypeCodex, "python3", logger))

	dir := t.TempDir()
	record := filepath.Join(dir, "record")
	program := filepath.Join(dir, "codex")
	script := "#!/bin/sh\necho \"$* $CODEX_NON_INTERACTIVE [$AGENTAPI_API_TOKEN] [$CLAUDECODE]\" > " + record + "\n"
	require.NoError(t, os.WriteFile(program, []byte(script), 0o755))

	// The update gets the agent's environment: not AgentAPI's token, not
	// the variables of an agent session AgentAPI runs in.
	t.Setenv("AGENTAPI_API_TOKEN", "secret")
	t.Setenv("CLAUDECODE", "1")
	agentUpdater(instanceapi.AgentTypeCodex, program, logger)(context.Background())
	got, err := os.ReadFile(record)
	require.NoError(t, err)
	require.Equal(t, "update 1 [] []\n", string(got))

	// A failing update must not panic or block the restart.
	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\nexit 3\n"), 0o755))
	agentUpdater(instanceapi.AgentTypeCodex, program, logger)(context.Background())
	agentUpdater(instanceapi.AgentTypeCodex, filepath.Join(dir, "missing", "codex"), logger)(context.Background())

	// Pi updates itself only, not its installed packages.
	require.Nil(t, agentUpdater(instanceapi.AgentTypePi, "pi-wrapper", logger))
	pi := filepath.Join(dir, "pi")
	require.NoError(t, os.WriteFile(pi, []byte("#!/bin/sh\necho \"$*\" > "+record+"\n"), 0o755))
	agentUpdater(instanceapi.AgentTypePi, pi, logger)(context.Background())
	got, err = os.ReadFile(record)
	require.NoError(t, err)
	require.Equal(t, "update --self\n", string(got))
}

// An update whose children outlive it, or that hangs, doesn't hold the
// restart: the update runs in its own process group, which is killed when
// the timeout ends, and output a child holds open isn't waited for.
func TestAgentUpdaterDoesntHang(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the agent CLI")
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	program := filepath.Join(dir, "codex")

	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\nsleep 300 &\necho updated\n"), 0o755))
	start := time.Now()
	agentUpdater(instanceapi.AgentTypeCodex, program, logger)(context.Background())
	require.Less(t, time.Since(start), 5*time.Second, "a child holding the output")

	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\nsleep 300 &\nsleep 300\n"), 0o755))
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start = time.Now()
	agentUpdater(instanceapi.AgentTypeCodex, program, logger)(ctx)
	require.Less(t, time.Since(start), 5*time.Second, "an update that hangs")
}

// The AgentAPIs that run one agent CLI update it one at a time.
func TestAgentUpdaterTakesTurns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the agent CLI")
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	record := filepath.Join(dir, "record")
	program := filepath.Join(dir, "pi")
	script := "#!/bin/sh\necho start >> " + record + "\nsleep 0.3\necho end >> " + record + "\n"
	require.NoError(t, os.WriteFile(program, []byte(script), 0o755))
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			agentUpdater(instanceapi.AgentTypePi, program, logger)(context.Background())
		}()
	}
	wg.Wait()
	got, err := os.ReadFile(record)
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("start\nend\n", 3), string(got))
}

// The update through the API gets why the update command failed, with the
// end of its output.
func TestAgentUpdateReportsFailures(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the agent CLI")
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	record := filepath.Join(dir, "record")
	program := filepath.Join(dir, "claude")
	script := "#!/bin/sh\necho \"$*\" > " + record + "\nfor i in $(seq 1 20); do echo line $i; done\nexit 3\n"
	require.NoError(t, os.WriteFile(program, []byte(script), 0o755))
	update := agentUpdate(instanceapi.AgentTypeClaude, program, logger)
	require.NotNil(t, update)
	err := update(context.Background())
	require.Error(t, err)
	got, readErr := os.ReadFile(record)
	require.NoError(t, readErr)
	require.Equal(t, "update\n", string(got))
	require.True(t, strings.HasPrefix(err.Error(), "claude update: exit status 3:\nline 11\n"), err.Error())
	require.True(t, strings.HasSuffix(err.Error(), "\nline 20"), err.Error())

	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\necho done\n"), 0o755))
	require.NoError(t, update(context.Background()))
}

func TestParseAgentVersion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ output, want string }{
		{"2.1.302 (Claude Code)\n", "2.1.302"},
		{"codex-cli 0.172.0\n", "0.172.0"},
		{"1.3.0\n", "1.3.0"},
		{"1.5.22", "1.5.22"},
		{"v0.4.1\n", "0.4.1"},
		{"codex-cli 0.200.0-alpha.3\n", "0.200.0-alpha.3"},
		{"tool 1.2\n", "1.2"},
		{"warning: something\n2.0.0 (Claude Code)\n", "2.0.0"},
		{"", ""},
		{"unknown option --version\n", ""},
		{"agent 3\n", ""},
	} {
		assert.Equal(t, tc.want, parseAgentVersion(tc.output), "%q", tc.output)
	}
}

// The version comes from the CLI's --version; native-demo has none, and a
// program that doesn't answer is unknown.
func TestAgentVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the agent CLI")
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	require.Nil(t, agentVersion(demo.Program, logger))
	dir := t.TempDir()
	program := filepath.Join(dir, "codex")
	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\n[ \"$1\" = --version ] && echo 'codex-cli 0.172.0'\n"), 0o755))
	assert.Equal(t, "0.172.0", agentVersion(program, logger)(context.Background()))
	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\nexit 1\n"), 0o755))
	assert.Empty(t, agentVersion(program, logger)(context.Background()))
	assert.Empty(t, agentVersion(filepath.Join(dir, "missing"), logger)(context.Background()))
}
