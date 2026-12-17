package protoreplay

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/native/procutil"
)

// process is a fake CLI process: the replay writes the recorded output to
// its stdout and reads what the adapter wrote to its stdin.
type process struct {
	cmd     procutil.Command
	stdinR  *io.PipeReader
	stdinW  *io.PipeWriter
	stdoutR *io.PipeReader
	stdoutW *io.PipeWriter

	mu      sync.Mutex
	changed chan struct{}
	// writes are the lines the adapter wrote, in order; used marks those
	// the replay matched.
	writes []string
	used   []bool
	// eof is closed when the adapter closed stdin.
	eof     chan struct{}
	eofOnce sync.Once
	signals []string

	exitOnce sync.Once
	exited   chan struct{}
	exitErr  error
}

var _ procutil.Process = (*process)(nil)

func newProcess(cmd procutil.Command) *process {
	p := &process{cmd: cmd, changed: make(chan struct{}), eof: make(chan struct{}), exited: make(chan struct{})}
	p.stdinR, p.stdinW = io.Pipe()
	p.stdoutR, p.stdoutW = io.Pipe()
	go p.read()
	return p
}

func (p *process) read() {
	scanner := bufio.NewScanner(p.stdinR)
	scanner.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		p.mu.Lock()
		p.writes = append(p.writes, line)
		p.used = append(p.used, false)
		p.notifyLocked()
		p.mu.Unlock()
	}
	p.eofOnce.Do(func() { close(p.eof) })
}

func (p *process) notifyLocked() {
	close(p.changed)
	p.changed = make(chan struct{})
}

// take waits until ok accepts one of the unused writes, and marks it used.
// It returns the unused writes if none was accepted in time.
func (p *process) take(timeout time.Duration, ok func(line string) bool) (string, []string, bool) {
	deadline := time.After(timeout)
	for {
		p.mu.Lock()
		var unused []string
		for i, w := range p.writes {
			if p.used[i] {
				continue
			}
			if ok(w) {
				p.used[i] = true
				p.mu.Unlock()
				return w, nil, true
			}
			unused = append(unused, w)
		}
		changed := p.changed
		p.mu.Unlock()
		select {
		case <-changed:
		case <-deadline:
			return "", unused, false
		}
	}
}

// unused returns the writes the replay didn't match.
func (p *process) unused() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for i, w := range p.writes {
		if !p.used[i] {
			out = append(out, w)
		}
	}
	return out
}

// send writes one line to stdout; it returns once the adapter read it.
func (p *process) send(line string, timeout time.Duration) error {
	done := make(chan error, 1)
	go func() {
		_, err := p.stdoutW.Write([]byte(line + "\n"))
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		return errors.New("the adapter didn't read the CLI's output")
	}
}

func (p *process) exit(err error) {
	p.exitOnce.Do(func() {
		p.exitErr = err
		_ = p.stdoutW.Close()
		_ = p.stdinR.CloseWithError(errors.New("process exited"))
		close(p.exited)
	})
}

func (p *process) Stdin() io.WriteCloser { return stdin{p} }
func (p *process) Stdout() io.Reader     { return p.stdoutR }
func (p *process) StderrTail() string    { return "" }

func (p *process) Wait() error {
	<-p.exited
	return p.exitErr
}

func (p *process) Terminate() error { return p.signal("terminate") }
func (p *process) Kill() error      { return p.signal("kill") }

func (p *process) signal(s string) error {
	p.mu.Lock()
	p.signals = append(p.signals, s)
	p.mu.Unlock()
	if s == "kill" {
		p.exit(errors.New("signal: killed"))
	}
	return nil
}

// stdin is the process's input; closing it is the adapter's eof.
type stdin struct{ p *process }

func (s stdin) Write(data []byte) (int, error) { return s.p.stdinW.Write(data) }

func (s stdin) Close() error {
	return s.p.stdinW.Close()
}
