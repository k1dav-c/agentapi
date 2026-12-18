package protorecord

import (
	"context"
	"sync"

	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/transcript"
)

// Watch is a native.Sink that counts what the adapter reported, so that a
// recording or a replay can wait for it, and passes every call on to
// Inner, if set.
type Watch struct {
	Inner native.Sink

	mu      sync.Mutex
	changed chan struct{}
	count   Cond
	open    []agentstate.Request
	refs    []string
	results []native.TurnResult
}

var (
	_ native.Sink         = (*Watch)(nil)
	_ native.SettingsSink = (*Watch)(nil)
	_ native.UsageSink    = (*Watch)(nil)
)

// NewWatch returns a Watch that passes the calls on to inner, if not nil.
func NewWatch(inner native.Sink) *Watch {
	return &Watch{Inner: inner, changed: make(chan struct{})}
}

func (w *Watch) update(f func()) {
	w.mu.Lock()
	f()
	close(w.changed)
	w.changed = make(chan struct{})
	w.mu.Unlock()
}

// Count returns the counts so far.
func (w *Watch) Count() Cond {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.count
}

// Ref returns the last session ref reported.
func (w *Watch) Ref() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.refs) == 0 {
		return ""
	}
	return w.refs[len(w.refs)-1]
}

// Results returns the results of the turns that completed.
func (w *Watch) Results() []native.TurnResult {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]native.TurnResult(nil), w.results...)
}

// OpenRequest returns the newest request still open.
func (w *Watch) OpenRequest() (agentstate.Request, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.open) == 0 {
		return agentstate.Request{}, false
	}
	return w.open[len(w.open)-1], true
}

// Met reports whether the counts reached c.
func (c Cond) Met(got Cond) bool {
	return got.TurnsStarted >= c.TurnsStarted && got.TurnsCompleted >= c.TurnsCompleted &&
		got.Requests >= c.Requests && got.Replies >= c.Replies
}

// WaitFor waits until the counts reach c or ctx ends.
func (w *Watch) WaitFor(ctx context.Context, c Cond) error {
	return w.WaitUntil(ctx, func(got Cond) bool { return c.Met(got) })
}

// WaitUntil waits until ok holds for the counts or ctx ends.
func (w *Watch) WaitUntil(ctx context.Context, ok func(Cond) bool) error {
	for {
		w.mu.Lock()
		met, changed := ok(w.count), w.changed
		w.mu.Unlock()
		if met {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (w *Watch) TurnStarted() {
	w.update(func() { w.count.TurnsStarted++ })
	if w.Inner != nil {
		w.Inner.TurnStarted()
	}
}

func (w *Watch) TurnCompleted(r native.TurnResult) {
	w.update(func() {
		w.count.TurnsCompleted++
		w.results = append(w.results, r)
	})
	if w.Inner != nil {
		w.Inner.TurnCompleted(r)
	}
}

func (w *Watch) RichMessage(m transcript.RichMessage) {
	if w.Inner != nil {
		w.Inner.RichMessage(m)
	}
	if m.Role != "assistant" {
		return
	}
	for _, b := range m.Content {
		if b.Type == "text" && b.Text != "" {
			w.update(func() { w.count.Replies++ })
			return
		}
	}
}

func (w *Watch) SessionEvents(events []transcript.SessionEvent) {
	if w.Inner != nil {
		w.Inner.SessionEvents(events)
	}
}

func (w *Watch) RequestOpened(r agentstate.Request) {
	if w.Inner != nil {
		w.Inner.RequestOpened(r)
	}
	w.update(func() {
		w.count.Requests++
		w.open = append(w.open, r)
	})
}

func (w *Watch) RequestClosed(id string) {
	if w.Inner != nil {
		w.Inner.RequestClosed(id)
	}
	w.update(func() { w.close(id) })
}

// close drops request id from the open ones.
func (w *Watch) close(id string) {
	for i, r := range w.open {
		if r.ID == id {
			w.open = append(w.open[:i], w.open[i+1:]...)
			return
		}
	}
}

// Responded marks request id answered.
func (w *Watch) Responded(id string) {
	w.update(func() { w.close(id) })
}

func (w *Watch) SessionName(name string) {
	if w.Inner != nil {
		w.Inner.SessionName(name)
	}
}

func (w *Watch) SessionRef(ref string) {
	if w.Inner != nil {
		w.Inner.SessionRef(ref)
	}
	w.update(func() { w.refs = append(w.refs, ref) })
}

func (w *Watch) LoginRequired(l agentstate.LoginRequired) {
	if w.Inner != nil {
		w.Inner.LoginRequired(l)
	}
}

func (w *Watch) Error(message string, level conv.ErrorLevel) {
	if w.Inner != nil {
		w.Inner.Error(message, level)
	}
}

func (w *Watch) SettingsChanged(s agentstate.Settings) {
	if inner, ok := w.Inner.(native.SettingsSink); ok {
		inner.SettingsChanged(s)
	}
}

func (w *Watch) UsageChanged(u agentstate.AgentUsage) {
	if inner, ok := w.Inner.(native.UsageSink); ok {
		inner.UsageChanged(u)
	}
}
