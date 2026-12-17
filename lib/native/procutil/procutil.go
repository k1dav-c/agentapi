// Package procutil starts and stops the agent processes the native adapters
// drive. Each process runs in its own process group, so stopping it also
// stops what it started (MCP servers, the commands its tools run), and so
// does its exit, however it came. The adapter owns the pipes; stderr is
// logged and its end kept for error messages; and Stop shuts the process
// down politely before it kills it.
package procutil

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// OutputGrace is how long the output of a process that exited may stay
// open. Processes it started can inherit its stdout and stderr and outlive
// it; their pipes are closed after this long without output, so readers
// see EOF instead of waiting for them.
const OutputGrace = 2 * time.Second

// GroupGrace is how long the processes an agent started get, once it
// exited, between SIGTERM and SIGKILL.
const GroupGrace = 2 * time.Second

// StderrTailBytes is how much of stderr a process keeps for error messages.
const StderrTailBytes = 4 << 10

// Command is a program to start.
type Command struct {
	Program string
	Args    []string
	Dir     string
	Env     []string
	// Stdin is what Output, CombinedOutput and OutputStderr's program
	// reads; nil reads nothing. Start gives the caller a pipe instead.
	Stdin io.Reader
	// Logger receives stderr at debug level; nil discards it.
	Logger *slog.Logger
}

// Process is a running agent process as an adapter sees it. Tests replace
// it with a scripted one.
type Process interface {
	// Stdin carries the adapter's messages to the agent. Closing it makes a
	// write that is blocked (an agent that stopped reading) fail.
	Stdin() io.WriteCloser
	// Stdout carries the agent's messages. It reaches EOF once the process
	// exited and everything it wrote was read.
	Stdout() io.Reader
	// Wait blocks until the process exits and returns its exit error. It
	// may be called more than once.
	Wait() error
	// Terminate asks the process and the processes it started to exit.
	Terminate() error
	// Kill stops the process and the processes it started at once.
	Kill() error
	// StderrTail returns the end of what the process wrote to stderr. It
	// explains most failed starts, including clean exits.
	StderrTail() string
}

// StartFunc starts a process. Adapters take one so that tests can replace
// Start.
type StartFunc func(Command) (Process, error)

var _ StartFunc = Start

// Start runs c in its own process group with pipes the caller owns:
// exec.Cmd's own pipes are closed by Wait, which can drop the last lines of
// output before they are read.
func Start(c Command) (Process, error) {
	cmd := exec.Command(c.Program, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	setProcessGroup(cmd)

	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW)
		return nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW, stdoutR, stdoutW)
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdinR, stdoutW, stderrW
	if err := cmd.Start(); err != nil {
		closeAll(stdinR, stdinW, stdoutR, stdoutW, stderrR, stderrW)
		return nil, fmt.Errorf("start %s: %w", c.Program, err)
	}
	// The child has its own copies now.
	closeAll(stdinR, stdoutW, stderrW)
	return newProcess(cmd, c, stdinW, stdoutR, stderrR), nil
}

func closeAll(files ...*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}

// WithStderr adds the end of stderr to an exit error.
func WithStderr(err error, tail string) error {
	if err == nil || tail == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, tail)
}

// Output runs c to completion and returns the first max bytes of its
// stdout. When ctx ends, c and the processes it started are killed; once
// c exits, what it started that still runs gets SIGTERM, and its output
// isn't waited for longer than a second.
func Output(ctx context.Context, c Command, max int) ([]byte, error) {
	var out bytes.Buffer
	err := run(ctx, c, &limitedWriter{w: &out, n: max}, nil)
	return out.Bytes(), err
}

// CombinedOutput runs c as Output does and returns the last max bytes of
// its stdout and stderr, interleaved: the end of a log explains a failure.
func CombinedOutput(ctx context.Context, c Command, max int) ([]byte, error) {
	out := &tailWriter{n: max}
	err := run(ctx, c, out, out)
	return out.Bytes(), err
}

// OutputStderr runs c as Output does and returns the first max bytes of
// its stdout and the last StderrTailBytes of its stderr, which explains a
// failure.
func OutputStderr(ctx context.Context, c Command, max int) (stdout, stderr []byte, err error) {
	var out bytes.Buffer
	tail := &tailWriter{n: StderrTailBytes}
	err = run(ctx, c, &limitedWriter{w: &out, n: max}, tail)
	return out.Bytes(), tail.Bytes(), err
}

// run runs c with its stdout copied to stdout and its stderr to stderr:
// discarded when nil, interleaved with stdout when the same writer.
func run(ctx context.Context, c Command, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, c.Program, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	cmd.Stdin = c.Stdin
	setProcessGroup(cmd)
	cmd.Cancel = func() error { return signalGroup(cmd.Process, true) }
	cmd.WaitDelay = time.Second
	// The pipes are the caller's, not exec.Cmd's: Wait would wait for a
	// process c started that holds one before the group is signaled.
	type output struct {
		r, w *os.File
		to   io.Writer
	}
	var outputs []output
	pipe := func(to io.Writer) (*os.File, error) {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		outputs = append(outputs, output{r: r, w: w, to: to})
		return w, nil
	}
	closePipes := func() {
		for _, o := range outputs {
			closeAll(o.r, o.w)
		}
	}
	w, err := pipe(stdout)
	if err != nil {
		return err
	}
	cmd.Stdout = w
	switch {
	case stderr == nil:
	case stderr == stdout:
		cmd.Stderr = w
	default:
		if cmd.Stderr, err = pipe(stderr); err != nil {
			closePipes()
			return err
		}
	}
	if err := cmd.Start(); err != nil {
		closePipes()
		return err
	}
	copied := make([]chan struct{}, len(outputs))
	for i, o := range outputs {
		_ = o.w.Close()
		copied[i] = make(chan struct{})
		go func() {
			defer close(copied[i])
			_, _ = io.Copy(o.to, o.r)
		}()
	}
	err = cmd.Wait()
	_ = signalExitedGroup(cmd.Process.Pid, false)
	timer := time.NewTimer(cmd.WaitDelay)
	defer timer.Stop()
	// Then each output for what is left of a second.
	for i := 0; i < len(copied); i++ {
		select {
		case <-copied[i]:
		case <-timer.C:
			i = len(copied)
		}
	}
	for i, o := range outputs {
		_ = o.r.Close()
		<-copied[i]
	}
	return err
}

// tailWriter keeps the last n bytes written to it. One goroutine writes.
type tailWriter struct {
	buf []byte
	n   int
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.n {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-t.n:]...)
	}
	return len(p), nil
}

func (t *tailWriter) Bytes() []byte { return t.buf }

// limitedWriter keeps the first n bytes and drops the rest.
type limitedWriter struct {
	w io.Writer
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	keep := min(len(p), l.n)
	if keep > 0 {
		_, _ = l.w.Write(p[:keep])
		l.n -= keep
	}
	return len(p), nil
}

// process is a Process started with os/exec.
type process struct {
	cmd     *exec.Cmd
	program string
	logger  *slog.Logger
	stdin   *os.File
	stdout  *outputReader
	stderr  *os.File

	// pgid is the process group, which outlives the process while what
	// it started runs; groupGone is set once it is gone, after which its
	// id could name another group.
	pgid int

	mu        sync.Mutex
	tail      []byte
	groupGone bool

	stderrDone chan struct{}
	exited     chan struct{}
	err        error
}

func newProcess(cmd *exec.Cmd, c Command, stdin, stdout, stderr *os.File) *process {
	logger := c.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	p := &process{
		cmd:        cmd,
		program:    c.Program,
		logger:     logger,
		stdin:      stdin,
		stdout:     &outputReader{f: stdout},
		stderr:     stderr,
		pgid:       cmd.Process.Pid,
		stderrDone: make(chan struct{}),
		exited:     make(chan struct{}),
	}
	go p.readStderr()
	go p.wait()
	return p
}

func (p *process) Stdin() io.WriteCloser { return p.stdin }
func (p *process) Stdout() io.Reader     { return p.stdout }

func (p *process) Wait() error {
	<-p.exited
	return p.err
}

func (p *process) Terminate() error { return p.signal(false) }
func (p *process) Kill() error      { return p.signal(true) }

func (p *process) signal(kill bool) error {
	err := signalGroup(p.cmd.Process, kill)
	if !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	// The process exited; what it started may still run.
	p.mu.Lock()
	gone := p.groupGone
	p.mu.Unlock()
	if gone {
		return nil
	}
	return signalExitedGroup(p.pgid, kill)
}

func (p *process) StderrTail() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.TrimSpace(string(p.tail))
}

// wait reaps the process and stops what it started (stopGroup). Wait
// returns once stderr is read too, so the tail explains the exit; a
// process the agent started may hold stderr open, so that wait is bounded.
func (p *process) wait() {
	err := p.cmd.Wait()
	p.stopGroup()
	p.stdout.processExited()
	select {
	case <-p.stderrDone:
	case <-time.After(OutputGrace):
		_ = p.stderr.Close()
		<-p.stderrDone
	}
	p.err = err
	close(p.exited)
}

// stopGroup stops the processes the agent started that outlive it,
// however it exited (on its own, closed, killed): MCP servers and the
// commands its tools ran would run on without it, and a reload would start
// a second set. They get SIGTERM, and SIGKILL GroupGrace later.
func (p *process) stopGroup() {
	if !groupAlive(p.pgid) {
		p.markGroupGone()
		return
	}
	_ = signalExitedGroup(p.pgid, false)
	go func() {
		time.Sleep(GroupGrace)
		if groupAlive(p.pgid) {
			p.logger.Info("Processes the agent started outlived it; killing them", "program", p.program)
			_ = signalExitedGroup(p.pgid, true)
		}
		p.markGroupGone()
	}()
}

func (p *process) markGroupGone() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.groupGone = true
}

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// readStderr logs the agent's diagnostics and keeps their end. They can
// contain prompt text, so they are only logged at debug level.
func (p *process) readStderr() {
	defer close(p.stderrDone)
	defer func() { _ = p.stderr.Close() }()
	reader := bufio.NewReader(p.stderr)
	for {
		line, err := reader.ReadString('\n')
		if line = strings.TrimSpace(ansiEscape.ReplaceAllString(line, "")); line != "" {
			p.logger.Debug("Agent stderr", "program", p.program, "line", line)
			p.mu.Lock()
			p.tail = append(p.tail, line...)
			p.tail = append(p.tail, '\n')
			if len(p.tail) > StderrTailBytes {
				p.tail = p.tail[len(p.tail)-StderrTailBytes:]
			}
			p.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// outputReader is the read end of the stdout pipe. Once the process
// exited, a Read that gets no output for OutputGrace means a process the
// agent started holds the pipe open; the pipe is then closed and the
// reader sees EOF. Output already written is always read first, however
// long the reader takes to come back for it. The pipe is closed at EOF
// too, so a restarted agent doesn't leave one open.
type outputReader struct {
	f *os.File

	mu      sync.Mutex
	reading bool
	exited  bool
	timer   *time.Timer
}

func (r *outputReader) Read(b []byte) (int, error) {
	r.mu.Lock()
	r.reading = true
	if r.exited {
		r.armLocked()
	}
	r.mu.Unlock()
	n, err := r.f.Read(b)
	r.mu.Lock()
	r.reading = false
	if r.timer != nil {
		r.timer.Stop()
	}
	r.mu.Unlock()
	switch {
	case errors.Is(err, io.EOF):
		_ = r.f.Close()
	case errors.Is(err, os.ErrClosed):
		err = io.EOF
	}
	return n, err
}

func (r *outputReader) processExited() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.exited = true
	if r.reading {
		r.armLocked()
	}
}

func (r *outputReader) armLocked() {
	if r.timer == nil {
		r.timer = time.AfterFunc(OutputGrace, func() { _ = r.f.Close() })
		return
	}
	r.timer.Reset(OutputGrace)
}
