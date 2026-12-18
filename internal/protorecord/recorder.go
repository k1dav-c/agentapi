package protorecord

import (
	"bytes"
	"io"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/agentapi/lib/native/procutil"
)

// Recorder collects the records of one recording. Wrap the adapter's
// StartProcess with Start: every process it starts has its stdin and
// stdout teed into the recording. Act records what the recorder asked of
// the adapter. It is safe for concurrent use.
type Recorder struct {
	start time.Time

	mu      sync.Mutex
	records []Record
	procs   int
}

// NewRecorder returns a Recorder whose clock starts now.
func NewRecorder() *Recorder {
	return &Recorder{start: time.Now()}
}

// Records returns what was recorded so far.
func (r *Recorder) Records() []Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Record(nil), r.records...)
}

func (r *Recorder) add(rec Record) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec.T = time.Since(r.start).Milliseconds()
	r.records = append(r.records, rec)
}

// Act records an action. Record it before the call, so that what the
// adapter writes because of it comes after it; set Err with ActErr.
func (r *Recorder) Act(a Action) {
	r.add(Record{Dir: DirAct, Act: &a})
}

// ActErr records the error of the last action of op, if it failed.
func (r *Recorder) ActErr(op string, err error) {
	if err == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.records) - 1; i >= 0; i-- {
		if a := r.records[i].Act; a != nil && a.Op == op {
			a.Err = err.Error()
			return
		}
	}
}

// Start wraps start: the processes it starts are recorded.
func (r *Recorder) Start(start procutil.StartFunc) procutil.StartFunc {
	return func(c procutil.Command) (procutil.Process, error) {
		r.mu.Lock()
		r.procs++
		p := r.procs
		r.mu.Unlock()
		// The program's name, not where it is installed.
		r.add(Record{Dir: DirStart, P: p, Argv: append([]string{filepath.Base(c.Program)}, c.Args...)})
		proc, err := start(c)
		if err != nil {
			r.add(Record{Dir: DirExit, P: p, Exit: "start: " + err.Error()})
			return nil, err
		}
		tp := &teeProcess{Process: proc, r: r, p: p}
		tp.stdin = &lineTee{w: proc.Stdin(), emit: func(line string) { r.add(Record{Dir: DirIn, P: p, Line: line}) }}
		tp.stdout = &readTee{r: proc.Stdout(), tee: lineTee{w: io.Discard, emit: func(line string) { r.add(Record{Dir: DirOut, P: p, Line: line}) }}}
		return tp, nil
	}
}

// teeProcess is a Process whose stdin and stdout are recorded.
type teeProcess struct {
	procutil.Process
	r      *Recorder
	p      int
	stdin  *lineTee
	stdout *readTee

	eofOnce  sync.Once
	exitOnce sync.Once
	// closed is set once stdin closed: later writes never reach the CLI
	// and aren't recorded.
	closed atomic.Bool
}

func (t *teeProcess) Stdin() io.WriteCloser { return stdinTee{t} }
func (t *teeProcess) Stdout() io.Reader     { return t.stdout }

func (t *teeProcess) Wait() error {
	err := t.Process.Wait()
	t.exitOnce.Do(func() {
		t.stdout.flush()
		rec := Record{Dir: DirExit, P: t.p}
		if err != nil {
			rec.Exit = err.Error()
		}
		t.r.add(rec)
	})
	return err
}

func (t *teeProcess) Terminate() error {
	t.r.add(Record{Dir: DirSignal, P: t.p, Signal: "terminate"})
	return t.Process.Terminate()
}

func (t *teeProcess) Kill() error {
	t.r.add(Record{Dir: DirSignal, P: t.p, Signal: "kill"})
	return t.Process.Kill()
}

// stdinTee is the recorded stdin; closing it records an eof.
type stdinTee struct{ t *teeProcess }

func (s stdinTee) Write(p []byte) (int, error) {
	if s.t.closed.Load() {
		return s.t.stdin.w.Write(p)
	}
	return s.t.stdin.Write(p)
}

func (s stdinTee) Close() error {
	s.t.eofOnce.Do(func() {
		s.t.closed.Store(true)
		s.t.stdin.flush()
		s.t.r.add(Record{Dir: DirEOF, P: s.t.p})
	})
	return s.t.stdin.w.(io.Closer).Close()
}

// lineTee writes through to w and emits each complete line written.
type lineTee struct {
	w    io.Writer
	emit func(string)

	mu      sync.Mutex
	partial []byte
}

func (l *lineTee) Write(p []byte) (int, error) {
	l.mu.Lock()
	l.partial = append(l.partial, p...)
	for {
		i := bytes.IndexByte(l.partial, '\n')
		if i < 0 {
			break
		}
		line := string(bytes.TrimRight(l.partial[:i], "\r"))
		l.partial = l.partial[i+1:]
		if line != "" {
			l.emit(line)
		}
	}
	l.mu.Unlock()
	return l.w.Write(p)
}

// flush emits a last line without a newline.
func (l *lineTee) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(bytes.TrimSpace(l.partial)) > 0 {
		l.emit(string(l.partial))
	}
	l.partial = nil
}

// readTee is a reader whose data is also fed to tee.
type readTee struct {
	r   io.Reader
	tee lineTee
}

func (t *readTee) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if n > 0 {
		_, _ = t.tee.Write(p[:n])
	}
	if err != nil {
		t.tee.flush()
	}
	return n, err
}

func (t *readTee) flush() { t.tee.flush() }

// Ordered returns records with each process's exit record moved after the
// last of its other records: the exit can be seen before the rest of the
// output is read, but a replay ends the process only after it.
func Ordered(records []Record) []Record {
	last := map[int]int{}
	for i, r := range records {
		if r.Dir != DirExit && r.P != 0 {
			last[r.P] = i
		}
	}
	var out []Record
	pending := map[int]Record{}
	for i, r := range records {
		if r.Dir == DirExit && last[r.P] > i {
			pending[r.P] = r
			continue
		}
		out = append(out, r)
		for p, exit := range pending {
			if last[p] == i {
				exit.T = r.T
				out = append(out, exit)
				delete(pending, p)
			}
		}
	}
	return out
}
