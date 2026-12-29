package gitdraft

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeCLI writes a shell script that records its arguments, directory,
// stdin and environment in dir and then runs body.
func fakeCLI(t *testing.T, body string) (program, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLI is a shell script")
	}
	dir = t.TempDir()
	program = filepath.Join(dir, "fake-cli")
	script := "#!/bin/sh\n" +
		`for a in "$@"; do printf '%s\n' "$a"; done > "` + dir + `/args"` + "\n" +
		`pwd > "` + dir + `/pwd"` + "\n" +
		`env > "` + dir + `/env"` + "\n" +
		`cat > "` + dir + `/stdin"` + "\n" +
		body + "\n"
	// A parallel test that forks while the script is open for writing leaves
	// it open in its child, and Linux doesn't run it until then (ETXTBSY).
	syscall.ForkLock.RLock()
	err := os.WriteFile(program, []byte(script), 0o700)
	syscall.ForkLock.RUnlock()
	require.NoError(t, err)
	return program, dir
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

func TestClaudeAgent(t *testing.T) {
	t.Setenv("AGENTAPI_API_TOKEN", "secret")
	t.Setenv("CLAUDECODE", "1")
	program, dir := fakeCLI(t, `echo "Fix the login"`)
	work := t.TempDir()
	answer, err := Claude(program, nil).Run(context.Background(), Job{Dir: work, Kind: KindCommit, Prompt: "the prompt"})
	require.NoError(t, err)
	assert.Equal(t, "Fix the login\n", answer)
	assert.Equal(t, strings.Join([]string{
		"-p", "--no-session-persistence", "--output-format", "text", "--model", "sonnet",
		"--tools", "", "--strict-mcp-config", "--settings", `{"disableAllHooks":true}`,
	}, "\n")+"\n", readFile(t, filepath.Join(dir, "args")))
	assert.Equal(t, "the prompt", readFile(t, filepath.Join(dir, "stdin")))
	resolved, _ := filepath.EvalSymlinks(work)
	assert.Equal(t, resolved, strings.TrimSpace(readFile(t, filepath.Join(dir, "pwd"))))
	env := readFile(t, filepath.Join(dir, "env"))
	assert.NotContains(t, env, "AGENTAPI_API_TOKEN", "none of Tendyard's secrets")
	assert.NotContains(t, env, "CLAUDECODE=", "not the parent session's")
}

func TestCodexAgent(t *testing.T) {
	t.Parallel()
	// Codex writes its last message to the file after -o, and progress to
	// stdout.
	program, dir := fakeCLI(t, `
out=""; prev=""
for a in "$@"; do [ "$prev" = "--output-last-message" ] && out="$a"; prev="$a"; done
echo "progress"
echo "Add the parser" > "$out"`)
	answer, err := Codex(program, nil).Run(context.Background(), Job{Dir: t.TempDir(), Kind: KindCommit, Prompt: "p"})
	require.NoError(t, err)
	assert.Equal(t, "Add the parser\n", answer)
	args := strings.Split(strings.TrimSpace(readFile(t, filepath.Join(dir, "args"))), "\n")
	assert.Equal(t, []string{"exec", "--ephemeral", "--sandbox", "read-only", "--skip-git-repo-check", "--color", "never", "--output-last-message"}, args[:8])
	assert.Equal(t, "-", args[len(args)-1], "the prompt on stdin")
	assert.Equal(t, "p", readFile(t, filepath.Join(dir, "stdin")))
}

func TestAgentFailure(t *testing.T) {
	t.Parallel()
	program, _ := fakeCLI(t, `echo "Invalid API key · Please run /login"; echo "boom" >&2; exit 1`)
	_, err := Claude(program, nil).Run(context.Background(), Job{Dir: t.TempDir(), Prompt: "p"})
	var agentErr *AgentError
	require.ErrorAs(t, err, &agentErr)
	assert.Contains(t, err.Error(), "Please run /login")
	assert.Contains(t, err.Error(), "boom")

	program, _ = fakeCLI(t, `true`)
	_, err = Claude(program, nil).Run(context.Background(), Job{Dir: t.TempDir(), Prompt: "p"})
	assert.ErrorContains(t, err, "no answer")

	program, _ = fakeCLI(t, `sleep 30`)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = Claude(program, nil).Run(ctx, Job{Dir: t.TempDir(), Prompt: "p"})
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 5*time.Second)
}

func TestDemoAgent(t *testing.T) {
	t.Parallel()
	answer, err := Demo().Run(context.Background(), Job{Kind: KindCommit, Files: []string{"a.go", "b.go"}})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(answer, "Update a.go and 1 more files\n\n"))
	answer, err = Demo().Run(context.Background(), Job{Kind: KindPR, Files: []string{`we"ird.go`}})
	require.NoError(t, err)
	var pr map[string]string
	require.NoError(t, json.Unmarshal([]byte(answer), &pr))
	assert.Equal(t, `Update we"ird.go`, pr["title"])
}

// recorder is an Agent that records its job and answers or blocks.
type recorder struct {
	jobs    chan Job
	answer  string
	release chan struct{}
}

func (r *recorder) Run(ctx context.Context, job Job) (string, error) {
	r.jobs <- job
	if r.release != nil {
		select {
		case <-r.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return r.answer, nil
}

func TestDrafter(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "a.txt"), "one\nTWO\n")

	agent := &recorder{jobs: make(chan Job, 2), answer: "```\nShout two.\n\nCo-authored-by: X\n```", release: make(chan struct{})}
	d := &Drafter{Dir: repo, Agent: agent}
	done := make(chan Draft)
	go func() {
		draft, err := d.Draft(context.Background(), Request{Kind: KindCommit})
		assert.NoError(t, err)
		done <- draft
	}()
	job := <-agent.jobs
	assert.Equal(t, repo, job.Dir)
	assert.Equal(t, []string{"a.txt"}, job.Files)
	assert.Contains(t, job.Prompt, "+TWO")
	assert.True(t, d.Running())
	_, err := d.Draft(context.Background(), Request{Kind: KindCommit})
	assert.ErrorIs(t, err, ErrBusy, "one at a time")
	close(agent.release)
	draft := <-done
	assert.Equal(t, "Shout two", draft.Text)
	assert.Equal(t, 1, draft.Files)
	assert.False(t, d.Running())

	// A pull request's answer is parsed.
	gitIn(t, repo, "checkout", "--quiet", "-b", "feature")
	agent.answer, agent.release = `{"title":"Shout","body":"Louder."}`, nil
	draft, err = d.Draft(context.Background(), Request{Kind: KindPR})
	require.NoError(t, err)
	<-agent.jobs
	assert.Equal(t, "Shout", draft.Title)
	assert.Equal(t, "Louder.", draft.Body)
	assert.Equal(t, "main", draft.Base)
}

func TestDrafterTimeout(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "a.txt"), "x\n")
	agent := &recorder{jobs: make(chan Job, 1), release: make(chan struct{})}
	d := &Drafter{Dir: repo, Agent: agent, Timeout: 300 * time.Millisecond}
	_, err := d.Draft(context.Background(), Request{Kind: KindCommit})
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}
