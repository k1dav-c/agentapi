package jsonstate

import (
	"log/slog"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/writeretry"
)

// RetryDelay is how soon a Writer tries a failed write again, without
// another change, or its interval if that is longer: soon enough not to
// lose the change, not so soon that a full disk floods the log.
const RetryDelay = time.Second

// WriterOptions are how a Writer writes.
type WriterOptions struct {
	// Interval gathers the changes of the file into one write: a file
	// that changes many times a second costs one write, not one per
	// change.
	Interval time.Duration
	Logger   *slog.Logger
	// Write writes the file; WriteFile by default. Tests replace it.
	Write func(path string, data []byte) error
}

// Writer writes a file in the background: Mark says it is behind, and
// within the interval it writes what snapshot returns then. A write that
// fails is logged once, and tried again after RetryDelay, with the next
// change, or on Close.
type Writer struct {
	path     string
	what     string // what the file keeps, for the log
	snapshot func() ([]byte, error)
	opts     WriterOptions

	// writeMu serializes the writes: the background one and Flush.
	writeMu sync.Mutex
	mu      sync.Mutex
	pending bool
	// retries is the run of failed writes, logged once.
	retries *writeretry.State

	nudge     chan struct{}
	done      chan struct{}
	stopped   chan struct{}
	closeOnce sync.Once
}

// NewWriter starts the writer of path; what names what the file keeps in
// its log ("the hub's instances").
func NewWriter(path, what string, snapshot func() ([]byte, error), opts WriterOptions) *Writer {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Write == nil {
		opts.Write = WriteFile
	}
	w := &Writer{
		path: path, what: what, snapshot: snapshot, opts: opts,
		nudge: make(chan struct{}, 1), done: make(chan struct{}), stopped: make(chan struct{}),
		retries: writeretry.New(writeretry.Backoff{Base: RetryDelay, Max: RetryDelay}, 1, nil),
	}
	go w.run()
	return w
}

// Mark says the file is behind; it is written within the interval.
func (w *Writer) Mark() {
	w.mu.Lock()
	w.pending = true
	w.mu.Unlock()
	select {
	case w.nudge <- struct{}{}:
	default:
	}
}

func (w *Writer) run() {
	defer close(w.stopped)
	retry := false
	for {
		if !retry {
			select {
			case <-w.nudge:
			case <-w.done:
				return
			}
		}
		delay := w.opts.Interval
		if retry {
			delay = max(delay, RetryDelay)
		}
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-w.done:
			// Close writes what is pending once: a write that keeps
			// failing doesn't hold it.
			timer.Stop()
			return
		}
		retry = w.Flush() != nil
	}
}

// Flush writes the file now if a change is pending. A failure leaves it
// pending.
func (w *Writer) Flush() error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	w.mu.Lock()
	pending := w.pending
	w.pending = false
	w.mu.Unlock()
	if !pending {
		return nil
	}
	data, err := w.snapshot()
	if err == nil {
		err = w.opts.Write(w.path, data)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		w.pending = true
		if _, report := w.retries.Failed(); report {
			w.opts.Logger.Warn("Failed to keep "+w.what, "file", w.path, "error", err)
		}
		return err
	}
	if w.retries.Succeeded().Recovered() {
		w.opts.Logger.Info("Kept "+w.what+" again", "file", w.path)
	}
	return nil
}

// Close stops the background writes and writes what is pending.
func (w *Writer) Close() error {
	w.closeOnce.Do(func() { close(w.done) })
	<-w.stopped
	return w.Flush()
}
