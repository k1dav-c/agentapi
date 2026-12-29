package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/gitdraft"
	"github.com/coder/agentapi/lib/httpapi"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/logctx"
)

// gitServer serves the git routes of a server in dir with agent drafting.
func gitServer(t *testing.T, dir string, agent gitdraft.Agent) string {
	t.Helper()
	ctx := logctx.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	s, err := httpapi.NewServer(ctx, httpapi.ServerConfig{
		AgentType:      instanceapi.AgentTypeClaude,
		ChatBasePath:   "/chat",
		AllowedHosts:   []string{"*"},
		AllowedOrigins: []string{"http://localhost:3000"},
		CWD:            dir,
		Native:         httpapi.NativeConfig{GitDraft: agent},
	})
	require.NoError(t, err)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts.URL
}

// gitRepo returns a repository with a commit and an unstaged change.
func gitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git isn't installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@e", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
	}
	run("init", "--quiet")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644))
	run("add", ".")
	run("commit", "--quiet", "-m", "first")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two\n"), 0o644))
	return dir
}

// fakeClaude is a script that stands in for claude: it saves its stdin
// and runs body.
func fakeClaude(t *testing.T, body string) (program, stdin string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLI is a shell script")
	}
	dir := t.TempDir()
	program, stdin = filepath.Join(dir, "claude"), filepath.Join(dir, "stdin")
	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\ncat > '"+stdin+"'\n"+body+"\n"), 0o700))
	return program, stdin
}

func call(t *testing.T, method, url, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	require.NoError(t, err)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var v map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&v))
	return resp.StatusCode, v
}

func TestGitChanges(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t)
	url := gitServer(t, dir, gitdraft.Demo())
	status, body := call(t, http.MethodGet, url+"/git/changes", "")
	require.Equal(t, http.StatusOK, status, body)
	assert.Equal(t, true, body["repo"])
	assert.Equal(t, "main", body["branch"])
	assert.Equal(t, true, body["can_draft"])
	assert.Equal(t, false, body["drafting"])
	assert.Equal(t, []any{map[string]any{"path": "a.txt", "area": "unstaged", "change": "modified"}}, body["files"])

	// Outside a repository; an agent that can't draft.
	empty := t.TempDir()
	url = gitServer(t, empty, nil)
	status, body = call(t, http.MethodGet, url+"/git/changes", "")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, false, body["repo"])
	assert.Equal(t, []any{}, body["files"])
	assert.Equal(t, false, body["can_draft"])
	status, _ = call(t, http.MethodPost, url+"/git/draft", `{"kind":"commit"}`)
	assert.Equal(t, http.StatusNotImplemented, status)
}

func TestGitDraft(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t)

	t.Run("commit", func(t *testing.T) {
		program, stdin := fakeClaude(t, "printf '%s\\n' '```' 'Write two.' '' 'Co-authored-by: X' '```'")
		url := gitServer(t, dir, gitdraft.Claude(program, nil))
		status, body := call(t, http.MethodPost, url+"/git/draft", `{"kind":"commit"}`)
		require.Equal(t, http.StatusOK, status, body)
		assert.Equal(t, "commit", body["kind"])
		assert.Equal(t, "Write two", body["text"])
		assert.InDelta(t, 1, body["files"], 0)
		prompt, err := os.ReadFile(stdin)
		require.NoError(t, err)
		assert.Contains(t, string(prompt), "-one\n+two\n")
	})

	t.Run("pull request", func(t *testing.T) {
		url := gitServer(t, dir, gitdraft.Demo())
		status, body := call(t, http.MethodPost, url+"/git/draft", `{"kind":"pr"}`)
		// The only branch is main: no base to compare with.
		assert.Equal(t, http.StatusBadRequest, status, body)
	})

	t.Run("the CLI fails", func(t *testing.T) {
		program, _ := fakeClaude(t, `echo "Not logged in · Please run /login"; exit 1`)
		url := gitServer(t, dir, gitdraft.Claude(program, nil))
		status, body := call(t, http.MethodPost, url+"/git/draft", `{"kind":"commit"}`)
		assert.Equal(t, http.StatusBadGateway, status)
		assert.Contains(t, body["detail"], "Please run /login")
	})

	t.Run("refusals", func(t *testing.T) {
		url := gitServer(t, dir, gitdraft.Demo())
		status, _ := call(t, http.MethodPost, url+"/git/draft", `{"kind":"tweet"}`)
		assert.Equal(t, http.StatusUnprocessableEntity, status)
		status, body := call(t, http.MethodPost, url+"/git/draft", `{"kind":"commit","staged_only":true}`)
		assert.Equal(t, http.StatusBadRequest, status)
		assert.Contains(t, body["detail"], "no changes")
		status, _ = call(t, http.MethodPost, gitServer(t, t.TempDir(), gitdraft.Demo())+"/git/draft", `{"kind":"commit"}`)
		assert.Equal(t, http.StatusBadRequest, status, "not in a repository")
	})

	t.Run("one at a time", func(t *testing.T) {
		release := filepath.Join(t.TempDir(), "release")
		program, _ := fakeClaude(t, `while [ ! -f '`+release+`' ]; do sleep 0.05; done; echo Done`)
		url := gitServer(t, dir, gitdraft.Claude(program, nil))
		first := make(chan int)
		go func() {
			status, _ := call(t, http.MethodPost, url+"/git/draft", `{"kind":"commit"}`)
			first <- status
		}()
		require.Eventually(t, func() bool {
			_, body := call(t, http.MethodGet, url+"/git/changes", "")
			return body["drafting"] == true
		}, 10*time.Second, 20*time.Millisecond)
		status, _ := call(t, http.MethodPost, url+"/git/draft", `{"kind":"commit"}`)
		assert.Equal(t, http.StatusConflict, status)
		require.NoError(t, os.WriteFile(release, nil, 0o600))
		assert.Equal(t, http.StatusOK, <-first)
	})
}
