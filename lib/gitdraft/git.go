package gitdraft

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"unicode/utf8"
)

// gitArgs come before every git command run in the repository. Each turns
// off something the repository's configuration could have git run:
// fsmonitor's hook (ls-files would ask it), gpg for signatures git log
// shows; quotepath keeps paths as they are.
var gitArgs = []string{
	"-c", "core.quotepath=off",
	"-c", "core.fsmonitor=false",
	"-c", "log.showSignature=false",
}

// gitEnv is the environment of git: Tendyard's, without its own variables
// (its API token among them), without taking the index lock the agent may
// need (GIT_OPTIONAL_LOCKS), without prompts, and without fetching: a
// partial clone fetches a missing object lazily through the transport the
// configuration names, which can be a command (GIT_NO_LAZY_FETCH, and
// GIT_ALLOW_PROTOCOL allowing a protocol that doesn't exist overrides
// every protocol.*.allow).
func gitEnv() []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "AGENTAPI_") {
			env = append(env, kv)
		}
	}
	return append(env, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none")
}

// repo runs read-only git commands in a repository's top directory.
type repo struct {
	root string
}

// errTooLarge is a git command's output past its limit.
var errTooLarge = errors.New("git's output is too large")

// git runs git with args in the repository and returns its output, or
// errTooLarge past limit bytes.
func (r repo) git(ctx context.Context, limit int, args ...string) (string, error) {
	return runGit(ctx, r.root, limit, nil, args...)
}

func runGit(ctx context.Context, dir string, limit int, stdin io.Reader, args ...string) (string, error) {
	full := append(append([]string{}, gitArgs...), "-C", dir)
	cmd := exec.CommandContext(ctx, "git", append(full, args...)...)
	cmd.Env = gitEnv()
	cmd.Stdin = stdin
	stdout := &cappedBuffer{max: limit}
	stderr := &cappedBuffer{max: 4 << 10}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			err = fmt.Errorf("git %s: %w: %s", args[0], err, msg)
		} else {
			err = fmt.Errorf("git %s: %w", args[0], err)
		}
		return "", err
	}
	if stdout.dropped {
		return "", fmt.Errorf("git %s: %w", args[0], errTooLarge)
	}
	return stdout.String(), nil
}

// cappedBuffer keeps the first max bytes written to it and drops the rest.
type cappedBuffer struct {
	bytes.Buffer
	max     int
	dropped bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room < len(p) {
		b.dropped = true
		if room > 0 {
			b.Buffer.Write(p[:room])
		}
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

// cutRunes returns s cut to at most n bytes, not inside a UTF-8 sequence.
func cutRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 0 {
		return ""
	}
	s = s[:n]
	start := len(s) - 1
	for start > 0 && !utf8.RuneStart(s[start]) {
		start--
	}
	if !utf8.FullRuneInString(s[start:]) {
		s = s[:start]
	}
	return s
}
