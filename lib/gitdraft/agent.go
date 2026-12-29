package gitdraft

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/coder/agentapi/lib/native/procutil"
	"github.com/coder/agentapi/lib/procenv"
)

// Job is one draft for an Agent to write.
type Job struct {
	// Dir is the directory the agent runs in.
	Dir    string
	Kind   Kind
	Prompt string
	// Files are the changed files' paths.
	Files []string
}

// Agent writes a draft: it runs an agent CLI headless on the job's prompt
// and returns its answer.
type Agent interface {
	Run(ctx context.Context, job Job) (string, error)
}

// maxAnswerBytes is how much of an agent's answer is read.
const maxAnswerBytes = 256 << 10

// cli is an agent CLI run once on a prompt it reads on stdin, in a session
// it doesn't keep, with the agent's environment (procenv.ForAgent: none of
// Tendyard's secrets).
type cli struct {
	name    string
	program string
	args    []string
	// login is the variable that logs the CLI in, when the agent runs on
	// the hub's login token (hublogin.Source.Env); nil has none.
	login func() []string
	// lastMessage is the option that writes the answer to a file
	// (Codex's -o), whose output otherwise mixes in progress.
	lastMessage string
}

// Claude runs Claude Code with print mode: no session saved, no tools (the
// prompt holds what it needs, and a patch could ask for a tool), no MCP
// servers and no hooks, on Sonnet.
func Claude(program string, login func() []string) Agent {
	return cli{name: "claude", program: program, login: login, args: []string{
		"-p", "--no-session-persistence", "--output-format", "text", "--model", "sonnet",
		"--tools", "", "--strict-mcp-config", "--settings", `{"disableAllHooks":true}`,
	}}
}

// Codex runs codex exec without a session file, in its read-only sandbox,
// with its default model.
func Codex(program string, login func() []string) Agent {
	return cli{name: "codex", program: program, login: login, args: []string{
		"exec", "--ephemeral", "--sandbox", "read-only", "--skip-git-repo-check", "--color", "never",
	}, lastMessage: "--output-last-message"}
}

func (c cli) Run(ctx context.Context, job Job) (string, error) {
	args := append([]string{}, c.args...)
	var answerFile string
	if c.lastMessage != "" {
		tmp, err := os.MkdirTemp("", "agentapi-gitdraft-answer-")
		if err != nil {
			return "", err
		}
		defer func() { _ = os.RemoveAll(tmp) }()
		answerFile = filepath.Join(tmp, "answer.txt")
		args = append(args, c.lastMessage, answerFile)
	}
	if c.name == "codex" {
		// The prompt comes on stdin.
		args = append(args, "-")
	}
	var login []string
	if c.login != nil {
		login = c.login()
	}
	stdout, stderr, err := procutil.OutputStderr(ctx, procutil.Command{
		Program: c.program,
		Args:    args,
		Dir:     job.Dir,
		Env:     procenv.ForAgent(nil, login...),
		Stdin:   strings.NewReader(job.Prompt),
	}, maxAnswerBytes)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", &AgentError{Agent: c.name, Err: err, Output: tail(string(stderr) + "\n" + string(stdout))}
	}
	answer := string(stdout)
	if answerFile != "" {
		if data, err := os.ReadFile(answerFile); err == nil && strings.TrimSpace(string(data)) != "" {
			answer = string(data)
		}
	}
	if strings.TrimSpace(answer) == "" {
		return "", &AgentError{Agent: c.name, Err: errors.New("no answer"), Output: tail(string(stderr))}
	}
	return answer, nil
}

// AgentError is an agent CLI that failed, with the end of what it printed.
type AgentError struct {
	Agent  string
	Err    error
	Output string
}

func (e *AgentError) Error() string {
	if e.Output == "" {
		return fmt.Sprintf("%s: %v", e.Agent, e.Err)
	}
	return fmt.Sprintf("%s: %v: %s", e.Agent, e.Err, e.Output)
}

func (e *AgentError) Unwrap() error { return e.Err }

// tail is the last lines of s, for an error.
func tail(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > 8 {
		lines = lines[len(lines)-8:]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// Demo is native-demo's agent: a canned draft at once, without running
// anything, for developing clients and the screenshots.
func Demo() Agent { return demo{} }

type demo struct{}

func (demo) Run(_ context.Context, job Job) (string, error) {
	what := "the changed files"
	switch len(job.Files) {
	case 0:
	case 1:
		what = job.Files[0]
	default:
		what = fmt.Sprintf("%s and %d more files", job.Files[0], len(job.Files)-1)
	}
	if job.Kind == KindPR {
		answer, err := json.Marshal(map[string]string{
			"title": "Update " + what,
			"body":  "## Summary\n\nA canned draft from native-demo: no agent ran.\n\n## Changes\n\n- " + strings.Join(job.Files, "\n- "),
		})
		return string(answer), err
	}
	return fmt.Sprintf("Update %s\n\nA canned draft from native-demo: no agent ran.", what), nil
}
