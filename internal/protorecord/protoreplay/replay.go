// Package protoreplay plays a protorecord fixture back to a native adapter
// without the CLI: a fake process writes what the CLI wrote, and checks
// that what the adapter writes matches what it wrote when the fixture was
// recorded. The calls the recorder made on the adapter (start, turns,
// answers, interrupts, settings, close) are made again at the same points.
// Then a test asserts on what the adapter reported to its Sink.
//
// Tolerances: IDs (fields named id, *_id, *Id, uuid, and UUIDs anywhere)
// are bound from the recording's to the replay's the first time they are
// seen and must map the same way after; the CLI's lines get the adapter's
// own back. Times (timestamp, *_at, *At) aren't compared. The adapter may
// write lines in another order than recorded (requests it sends from
// another goroutine); every one must still match a recorded line, and every
// recorded line one it wrote. Lines written after the adapter closed stdin
// are not compared, as they never reached the CLI.
package protoreplay

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/internal/protorecord"
	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/nativetest"
	"github.com/coder/agentapi/lib/native/procutil"
	"github.com/coder/agentapi/lib/transcript"
)

// Env is what the test's factory gets: the adapter must start its
// processes with Start, work in CWD, take Args and log to Logger.
type Env struct {
	Start  procutil.StartFunc
	CWD    string
	Args   []string
	Logger *slog.Logger
}

// Options configure a replay.
type Options struct {
	// Factory returns the adapter factory to replay with.
	Factory func(env Env) (native.Factory, error)
	// Timeout bounds each wait; zero means 5 s.
	Timeout time.Duration
	// AllowWarnings are substrings of adapter warnings the replay accepts;
	// any other warning fails it (drift warnings in the first place).
	AllowWarnings []string
}

// Result is what a replay saw.
type Result struct {
	Fixture *protorecord.Fixture
	// Sink has everything the adapters reported, in order.
	Sink *nativetest.Sink
	// Commands are the processes the adapters started.
	Commands []procutil.Command
	// Warnings are what the adapters logged at Warn and above.
	Warnings []string
	// Adapters are the adapters the replay started, closed, in order.
	Adapters []native.Adapter
}

// Settings returns the settings of the last adapter.
func (r *Result) Settings() agentstate.Settings {
	if len(r.Adapters) == 0 {
		return agentstate.Settings{}
	}
	if c, ok := r.Adapters[len(r.Adapters)-1].(native.Configurable); ok {
		return c.Settings()
	}
	return agentstate.Settings{}
}

// Run replays the fixture at path and fails t if the adapter's writes
// differ from the recording's, a call's outcome differs, or the adapter
// logs a warning.
func Run(t testing.TB, path string, opts Options) *Result {
	t.Helper()
	f, err := protorecord.Load(path)
	require.NoError(t, err)
	return RunFixture(t, f, opts)
}

// RunFixture is Run for a loaded fixture.
func RunFixture(t testing.TB, f *protorecord.Fixture, opts Options) *Result {
	t.Helper()
	if opts.Timeout == 0 {
		opts.Timeout = 5 * time.Second
	}
	logger, log := nativetest.NewLog()
	r := &player{
		t: t, f: f, opts: opts, b: newBindings(),
		sink:    nativetest.NewSink(t),
		started: make(chan *process, 8),
		procs:   map[int]*process{},
		binds:   map[int]*bindings{},
		skipIDs: map[string]bool{},
	}
	r.watch = protorecord.NewWatch(r.sink)
	factory, err := opts.Factory(Env{
		Start: func(c procutil.Command) (procutil.Process, error) {
			p := newProcess(c)
			r.mu.Lock()
			r.commands = append(r.commands, c)
			r.mu.Unlock()
			r.started <- p
			return p, nil
		},
		CWD: f.Header.CWD, Args: slices.Clone(f.Header.Args), Logger: logger,
	})
	require.NoError(t, err)
	r.factory = factory
	t.Cleanup(r.cleanup)
	r.play()

	res := &Result{Fixture: f, Sink: r.sink, Warnings: log.Warnings(), Adapters: slices.Clone(r.adapters)}
	r.mu.Lock()
	res.Commands = slices.Clone(r.commands)
	r.mu.Unlock()
	for _, w := range res.Warnings {
		if !slices.ContainsFunc(opts.AllowWarnings, func(a string) bool { return strings.Contains(w, a) }) {
			t.Errorf("the adapter logged a warning (protocol drift?): %s", w)
		}
	}
	return res
}

type player struct {
	t       testing.TB
	f       *protorecord.Fixture
	opts    Options
	b       *bindings
	sink    *nativetest.Sink
	watch   *protorecord.Watch
	factory native.Factory
	started chan *process

	mu       sync.Mutex
	commands []procutil.Command
	procs    map[int]*process
	// binds are each process's bindings.
	binds    map[int]*bindings
	adapters []native.Adapter
	// pending is the call of the last action, which runs while the
	// replay plays the CLI's side.
	pending *call
	// skipIDs are the recorded IDs of the lines the adapter wrote after it
	// closed stdin; the CLI never answered them.
	skipIDs map[string]bool
	eofs    map[int]bool
}

// call is an action's call under way.
type call struct {
	act  protorecord.Action
	done chan error
}

// cleanup ends what a replay that failed left running: the processes
// first, so that the adapters needn't wait for them.
func (r *player) cleanup() {
	for len(r.started) > 0 {
		(<-r.started).exit(errors.New("replay ended"))
	}
	for _, p := range r.procs {
		p.exit(errors.New("replay ended"))
	}
	for _, a := range r.adapters {
		_ = a.Close()
	}
}

func (r *player) play() {
	t := r.t
	t.Helper()
	r.eofs = map[int]bool{}
	for i, rec := range r.f.Records {
		where := fmt.Sprintf("record %d (%s, t=%dms)", i+1, rec.Dir, rec.T)
		switch rec.Dir {
		case protorecord.DirAct:
			r.finishCall(where)
			r.act(*rec.Act, where)
		case protorecord.DirStart:
			r.start(rec, where)
		case protorecord.DirIn:
			if r.eofs[rec.P] {
				r.skipAfterEOF(rec)
				continue
			}
			r.expect(rec, where)
		case protorecord.DirOut:
			r.output(rec, where)
		case protorecord.DirEOF:
			p := r.proc(rec.P, where)
			select {
			case <-p.eof:
			case <-time.After(r.opts.Timeout):
				t.Fatalf("%s: the adapter didn't close the CLI's stdin", where)
			}
			r.eofs[rec.P] = true
		case protorecord.DirSignal:
			// The adapter signals a CLI that is slow to exit; the fake
			// one exits when the recording says.
		case protorecord.DirExit:
			var err error
			if rec.Exit != "" {
				err = errors.New(rec.Exit)
			}
			r.proc(rec.P, where).exit(err)
		}
	}
	r.finishCall("the end of the recording")
	for n, p := range r.procs {
		if unused := p.unused(); len(unused) > 0 && !r.eofs[n] {
			t.Errorf("process %d: the adapter wrote lines the recording doesn't have:\n%s", n, strings.Join(clipAll(unused), "\n"))
		}
	}
}

// skipAfterEOF notes the ID of a line written after stdin closed: the
// CLI's answer to it, if any, is not played either.
func (r *player) skipAfterEOF(rec protorecord.Record) {
	if v, err := decode(rec.Line); err == nil {
		if id, ok := responseID(v); ok {
			r.skipIDs[fmt.Sprintf("%d/%s", rec.P, id)] = true
		}
	}
}

func (r *player) proc(n int, where string) *process {
	p, ok := r.procs[n]
	if !ok {
		r.t.Fatalf("%s: process %d never started", where, n)
	}
	return p
}

func (r *player) start(rec protorecord.Record, where string) {
	t := r.t
	var p *process
	select {
	case p = <-r.started:
	case <-time.After(r.opts.Timeout):
		t.Fatalf("%s: the adapter didn't start process %d", where, rec.P)
	}
	r.procs[rec.P] = p
	r.binds[rec.P] = r.b.forProcess()
	got := append([]string{rec.Argv[0]}, p.cmd.Args...)
	if d := match(toAny(rec.Argv), toAny(got), "", "argv", r.binds[rec.P]); d != "" {
		t.Fatalf("%s: the command line differs: %s\nrecorded: %q\ngot:      %q", where, d, rec.Argv, got)
	}
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// expect waits for the adapter to write a line that matches rec.
func (r *player) expect(rec protorecord.Record, where string) {
	t := r.t
	want, err := decode(rec.Line)
	require.NoError(t, err, where)
	p := r.proc(rec.P, where)
	binds := r.binds[rec.P]
	var diffs []string
	_, unused, ok := p.take(r.opts.Timeout, func(line string) bool {
		got, err := decode(line)
		if err != nil {
			return false
		}
		b := binds.clone()
		if d := match(want, got, "", "$", b); d != "" {
			diffs = append(diffs, d)
			return false
		}
		binds.set(b)
		return true
	})
	if !ok {
		t.Fatalf("%s: the adapter didn't write the recorded line\nrecorded: %s\nunmatched writes:\n%s\ndifferences seen:\n%s",
			where, clip(rec.Line), strings.Join(clipAll(unused), "\n"), strings.Join(lastN(diffs, 5), "\n"))
	}
}

// output writes a line of the CLI's to the adapter.
func (r *player) output(rec protorecord.Record, where string) {
	if len(r.skipIDs) > 0 {
		if v, err := decode(rec.Line); err == nil {
			if id, ok := responseID(v); ok && r.skipIDs[fmt.Sprintf("%d/%s", rec.P, id)] {
				return
			}
		}
	}
	p := r.proc(rec.P, where)
	select {
	case <-p.exited:
		return
	default:
	}
	if err := p.send(rewrite(rec.Line, r.binds[rec.P]), r.opts.Timeout); err != nil {
		r.t.Fatalf("%s: %v", where, err)
	}
}

// finishCall waits for the call of the last action to return and checks
// its outcome against the recording's.
func (r *player) finishCall(where string) {
	c := r.pending
	if c == nil {
		return
	}
	r.pending = nil
	var err error
	select {
	case err = <-c.done:
	case <-time.After(r.opts.Timeout):
		r.t.Fatalf("%s: %s didn't return", where, c.act.Op)
	}
	switch {
	case c.act.Err == "" && err != nil:
		r.t.Fatalf("%s: %s failed: %v (it didn't when recorded)", where, c.act.Op, err)
	case c.act.Err != "" && err == nil:
		r.t.Fatalf("%s: %s succeeded; when recorded it failed: %s", where, c.act.Op, c.act.Err)
	}
}

// act makes the call of a recorded action once the Sink reached the
// state the recorder waited for.
func (r *player) act(a protorecord.Action, where string) {
	t := r.t
	if a.After != nil {
		ctx, cancel := context.WithTimeout(context.Background(), r.opts.Timeout)
		err := r.watch.WaitFor(ctx, *a.After)
		cancel()
		if err != nil {
			t.Fatalf("%s: waiting for %+v before %s, the adapter reported %+v", where, *a.After, a.Op, r.watch.Count())
		}
	}
	ctx := context.Background()
	var adapter native.Adapter
	if a.Op != protorecord.OpStart {
		require.NotEmpty(t, r.adapters, "%s: %s before start", where, a.Op)
		adapter = r.adapters[len(r.adapters)-1]
	}
	var f func() error
	switch a.Op {
	case protorecord.OpStart:
		resume := native.Resume{}
		if a.Resume {
			resume.Ref = r.watch.Ref()
			require.NotEmpty(t, resume.Ref, "%s: no session ref to resume", where)
		}
		ad, err := r.factory(resume)
		require.NoError(t, err)
		r.adapters = append(r.adapters, ad)
		f = func() error { return ad.Start(ctx, r.watch) }
	case protorecord.OpTurn:
		f = func() error { return adapter.StartTurn(ctx, native.Input{Text: a.Text}) }
	case protorecord.OpRespond:
		req, ok := r.watch.OpenRequest()
		require.True(t, ok, "%s: no open request to answer", where)
		i := slices.IndexFunc(req.Options, func(o agentstate.RequestOption) bool { return o.Kind == a.Option })
		require.GreaterOrEqual(t, i, 0, "%s: request %q has no %s option", where, req.Title, a.Option)
		f = func() error {
			err := adapter.Respond(ctx, req.ID, agentstate.Response{OptionID: req.Options[i].ID})
			r.watch.Responded(req.ID)
			return err
		}
	case protorecord.OpInterrupt:
		f = func() error { return adapter.Interrupt(ctx) }
	case protorecord.OpOptions:
		f = func() error {
			_, err := adapter.(native.Configurable).SettingOptions(ctx)
			return err
		}
	case protorecord.OpSettings:
		f = func() error { return adapter.(native.Configurable).ApplySettings(ctx, *a.Settings) }
	case protorecord.OpClose:
		f = func() error {
			err := adapter.Close()
			_ = adapter.Wait()
			return err
		}
	default:
		t.Fatalf("%s: unknown action %q", where, a.Op)
	}
	c := &call{act: a, done: make(chan error, 1)}
	r.pending = c
	go func() { c.done <- f() }()
}

func clipAll(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = "  " + clip(l)
	}
	return out
}

func lastN(s []string, n int) []string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

// Replies returns the text of the final assistant messages that have
// text, in order.
func (r *Result) Replies() []string {
	var out []string
	for _, m := range r.Sink.Final() {
		if m.Role != "assistant" {
			continue
		}
		var text strings.Builder
		for _, b := range m.Content {
			if b.Type == "text" {
				text.WriteString(b.Text)
			}
		}
		if text.Len() > 0 {
			out = append(out, strings.TrimSpace(text.String()))
		}
	}
	return out
}

// ToolCalls returns the final tool_use blocks and their tool_result
// blocks, by tool use ID.
func (r *Result) ToolCalls() (uses []transcript.RichContentBlock, results map[string]transcript.RichContentBlock) {
	results = map[string]transcript.RichContentBlock{}
	for _, m := range r.Sink.Final() {
		for _, b := range m.Content {
			switch b.Type {
			case "tool_use":
				uses = append(uses, b)
			case "tool_result":
				results[b.ToolUseID] = b
			}
		}
	}
	return uses, results
}

// StopReasons returns how each turn ended.
func (r *Result) StopReasons() []string {
	var out []string
	for _, res := range r.Sink.State().Results {
		out = append(out, string(res.StopReason))
	}
	return out
}
