// Package demo is a native.Adapter that simulates an agent without running
// one, for developing and testing clients such as the chat UI. Run it with
//
//	agentapi server --transport native --type custom -- native-demo
//
// Every turn streams a thinking block, runs a tool and streams a reply.
// Words in the message open requests the way a real agent would:
//
//   - "approve": a tool call that needs approval (allow, always allow, or
//     deny with feedback)
//   - "ask": a question request with a single-select, a multi-select and a
//     free-text question ("secret" adds a masked one)
//   - "plan": a plan to approve or reject with feedback
//   - "long": a turn that keeps working for about half a minute, to try
//     steering, interrupting and the queue
//   - "login": the agent loses its login (Sink.LoginRequired). The next
//     start (Check again, POST /login/retry) still finds no login, so the
//     conversation waits and tries again by itself; the start after that
//     works.
//   - "limit": the account reaches its 5-hour limit, which stops the turn
//     (native.StopReasonLimited) until it resets in three hours, after the
//     requests the message opens
//   - "gateway": the API's gateway answers 502 Bad Gateway after the
//     requests the message opens, which fails the turn
//     (native.StopReasonTransient): AgentAPI tries it again later
//   - "cold": the turn leaves a large context whose prompt cache already
//     expired, as after an hour away
//   - "delegate": the agent hands a task to a subagent with Claude Code's
//     Agent tool
//   - "crash": the agent's process exits with an error mid-turn. AgentAPI
//     starts it again on its session.
//   - "crashloop": the same, and the session can't be resumed any more:
//     every start that resumes it fails, so AgentAPI gives up after its
//     attempts. A restart starts a new session that works.
//
// With --type claude, codex or pi the demo poses as that agent, so
// AgentAPI reads that agent's session logs for it: its earlier sessions
// and its subagents show what logs are in the agent's directories (the
// screenshot script writes some).
//
// Its settings can change (native.Configurable): in the ask permission
// mode every turn's first command needs approval, and in the plan mode
// every turn ends with a plan, whose approval switches to bypass. Every
// turn reports a growing, simulated context and rate limit usage.
package demo

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/transcript"
)

// Program is the agent command line that selects the demo adapter.
const Program = "native-demo"

// defaultStep is the pause between two streamed snapshots.
const defaultStep = 120 * time.Millisecond

// Options configures an Adapter.
type Options struct {
	// Step is the pause between two streamed snapshots; zero means 120 ms.
	Step time.Duration
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
}

// LoginHint is what the demo reports when it simulates a missing login.
var LoginHint = agentstate.LoginRequired{
	Agent:   "Native demo",
	Message: "The demo agent is not logged in.",
	Command: "native-demo login",
	Detail:  "Nothing to run: this login is simulated. **Check again** restarts the demo, whose first start still finds no login; AgentAPI then tries again by itself and the start after that works.",
}

// loginState is shared by the adapters of one factory: how many starts
// still find no login.
type loginState struct {
	mu         sync.Mutex
	startsLeft int
}

// brokenSessions are the sessions of a factory's adapters that can't be
// resumed any more ("crashloop").
type brokenSessions struct {
	mu   sync.Mutex
	refs map[string]bool
}

func (b *brokenSessions) add(ref string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refs[ref] = true
}

func (b *brokenSessions) has(ref string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.refs[ref]
}

// missing reports whether a start finds no login, and counts the start.
func (l *loginState) missing() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.startsLeft == 0 {
		return false
	}
	l.startsLeft--
	return true
}

// lose makes the next start find no login.
func (l *loginState) lose() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.startsLeft = 1
}

// Adapter is the simulated agent.
type Adapter struct {
	step      time.Duration
	now       func() time.Time
	resumeRef string
	login     *loginState
	broken    *brokenSessions
	// prefix starts the IDs of the adapter's messages, tool calls and
	// requests, so they don't repeat those of an earlier adapter in the
	// same conversation.
	prefix string
	// limited and cold are set by a turn whose usage reports a reached
	// limit or an expired prompt cache.
	limited, cold atomic.Bool

	mu      sync.Mutex
	sink    native.Sink
	started bool
	closed  bool
	// ref is the session's; exitErr is what Wait returns once the
	// simulated process exited.
	ref      string
	exitErr  error
	turns    int
	active   *turn
	nextReq  int
	settings agentstate.Settings
	done     chan struct{}
	once     sync.Once
	// compacted is the turn the simulated context was compacted after.
	compacted int
}

var (
	_ native.Adapter      = (*Adapter)(nil)
	_ native.Configurable = (*Adapter)(nil)
	_ native.Compacter    = (*Adapter)(nil)
)

// settingOptions are the demo's simulated models and modes.
var settingOptions = native.SettingOptions{
	PermissionModes: agentstate.PermissionModeValues,
	Models: []native.ModelOption{
		{ID: "demo-swift", Name: "Swift", Description: "Quick answers", Efforts: []string{"low", "medium", "high"}, DefaultEffort: "medium"},
		{ID: "demo-deep", Name: "Deep", Description: "Thinks longer about hard problems", Efforts: []string{"low", "medium", "high", "max"}, DefaultEffort: "high"},
		{ID: "demo-plain", Name: "Plain", Description: "No reasoning"},
	},
}

// defaultSettings are the settings a demo agent starts with.
var defaultSettings = agentstate.Settings{PermissionMode: agentstate.PermissionModeBypass, Model: "demo-swift", Effort: "medium"}

// Factory returns a native.Factory creating demo adapters. Its adapters
// share the simulated login.
func Factory(opts Options) native.Factory {
	if opts.Step <= 0 {
		opts.Step = defaultStep
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	login := &loginState{}
	broken := &brokenSessions{refs: map[string]bool{}}
	return func(resume native.Resume) (native.Adapter, error) {
		// A fork of the simulated session is a session like it.
		return newAdapter(resume.Ref, opts, login, broken), nil
	}
}

// newAdapter returns an adapter for a new session, or for resumeRef.
func newAdapter(resumeRef string, opts Options, login *loginState, broken *brokenSessions) *Adapter {
	return &Adapter{
		step:      opts.Step,
		now:       opts.Now,
		resumeRef: resumeRef,
		login:     login,
		broken:    broken,
		prefix:    "demo-" + native.RequestPrefix(),
		settings:  defaultSettings,
		done:      make(chan struct{}),
	}
}

// turn is the state of the turn being worked on.
type turn struct {
	ctx    context.Context
	cancel context.CancelFunc
	// steers holds messages added with Steer that the turn hasn't used yet;
	// steered is signaled when one arrives.
	steers  []string
	steered chan struct{}
	// waiting maps the open requests to the channel their answer goes to.
	waiting map[string]chan agentstate.Response
}

func (a *Adapter) Start(_ context.Context, sink native.Sink) error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return native.ErrNotStarted
	}
	if a.login.missing() {
		a.mu.Unlock()
		return &native.LoginRequiredError{Login: LoginHint}
	}
	if a.resumeRef != "" && a.broken.has(a.resumeRef) {
		a.mu.Unlock()
		return fmt.Errorf("native-demo exited during startup: session %s can't be read (simulated)", a.resumeRef)
	}
	ref := a.resumeRef
	if ref == "" {
		ref = fmt.Sprintf("demo-%d", a.now().UnixNano())
	}
	// The turns play on goroutines of their own, while Compact reports on
	// its caller's.
	sink = native.SerialSink(sink)
	a.sink = sink
	a.started = true
	a.ref = ref
	a.mu.Unlock()
	sink.SessionRef(ref)
	sink.SessionName("Native demo")
	return nil
}

func (a *Adapter) StartTurn(_ context.Context, input native.Input) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.started || a.closed {
		return native.ErrNotStarted
	}
	if a.active != nil {
		return native.ErrTurnActive
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &turn{ctx: ctx, cancel: cancel, steered: make(chan struct{}, 1), waiting: map[string]chan agentstate.Response{}}
	a.active = t
	a.turns++
	go a.run(t, a.turns, input)
	return nil
}

func (a *Adapter) Steer(_ context.Context, input native.Input) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active == nil {
		return native.ErrNoActiveTurn
	}
	a.active.steers = append(a.active.steers, strings.TrimSpace(input.Text))
	select {
	case a.active.steered <- struct{}{}:
	default:
	}
	return nil
}

func (a *Adapter) Interrupt(context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active == nil {
		return native.ErrNoActiveTurn
	}
	a.active.cancel()
	return nil
}

func (a *Adapter) Respond(_ context.Context, requestID string, response agentstate.Response) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active == nil {
		return native.ErrRequestNotFound
	}
	ch, ok := a.active.waiting[requestID]
	if !ok {
		return native.ErrRequestNotFound
	}
	delete(a.active.waiting, requestID)
	ch <- response
	return nil
}

func (a *Adapter) Capabilities() agentstate.Capabilities {
	return agentstate.Capabilities{Steer: true, Interrupt: true, Resume: true, Images: true, Settings: true, Compact: true}
}

// Compact implements native.Compacter: the simulated context empties.
func (a *Adapter) Compact(context.Context) error {
	a.mu.Lock()
	if !a.started || a.closed {
		a.mu.Unlock()
		return native.ErrNotStarted
	}
	if a.active != nil {
		a.mu.Unlock()
		return native.ErrTurnActive
	}
	sink := a.sink
	a.compacted = a.turns
	a.mu.Unlock()
	native.ReportUsage(sink, demoUsage(0, a.now()))
	text := "context compacted"
	sink.SessionEvents([]transcript.SessionEvent{{Kind: "system", Content: &text, EventTime: a.now()}})
	return nil
}

func (a *Adapter) Settings() agentstate.Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.settings
}

func (a *Adapter) SettingOptions(context.Context) (native.SettingOptions, error) {
	return settingOptions, nil
}

// ApplySettings changes the settings. A new model without the current
// effort gets its default one.
func (a *Adapter) ApplySettings(_ context.Context, change agentstate.Settings) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := settingOptions.Check(change, a.settings); err != nil {
		return err
	}
	effort, newEffort := settingOptions.NewModelEffort(change, a.settings)
	a.settings = a.settings.Merge(change)
	if newEffort {
		a.settings.Effort = effort
	}
	return nil
}

func (a *Adapter) Wait() error {
	<-a.done
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.exitErr
}

func (a *Adapter) Close() error {
	a.exit(nil)
	return nil
}

// exit ends the simulated process; Wait returns err.
func (a *Adapter) exit(err error) {
	a.mu.Lock()
	if !a.closed {
		a.closed = true
		a.exitErr = err
	}
	if a.active != nil {
		a.active.cancel()
	}
	a.mu.Unlock()
	a.once.Do(func() { close(a.done) })
}

// takeSteers returns the messages steered into t since the last call.
func (a *Adapter) takeSteers(t *turn) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	steers := t.steers
	t.steers = nil
	return steers
}

// open registers a request of t and returns the channel its answer
// arrives on.
func (a *Adapter) open(t *turn) (string, chan agentstate.Response) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.nextReq++
	id := fmt.Sprintf("%s-req-%d", a.prefix, a.nextReq)
	ch := make(chan agentstate.Response, 1)
	t.waiting[id] = ch
	return id, ch
}

// finish ends turn t. The turn is cleared before the sink hears about it,
// so the next turn can start as soon as the conversation is idle.
func (a *Adapter) finish(t *turn, result native.TurnResult) {
	a.mu.Lock()
	if a.active == t {
		a.active = nil
	}
	sink := a.sink
	turns := a.turns - a.compacted
	a.mu.Unlock()
	t.cancel()
	usage := demoUsage(turns, a.now())
	if a.limited.Swap(false) {
		// The limit that stopped the turn, as Claude Code reports it.
		full := 100.0
		usage.RateLimits[0].UsedPercent, usage.RateLimits[0].Status = &full, agentstate.RateLimitRejected
	}
	if a.cold.Swap(false) {
		usage.Context.Used = max(usage.Context.Used, 120000)
		usage.PromptCache.ExpiresAt = a.now().Add(-time.Minute)
	}
	native.ReportUsage(sink, usage)
	sink.TurnCompleted(result)
}

// demoUsage is the simulated usage after the nth turn: the context grows
// with every turn, as do the rate limits.
func demoUsage(n int, now time.Time) agentstate.AgentUsage {
	fiveHour, weekly := min(float64(n)*7, 100), min(20+float64(n)*2, 100)
	fiveHourReset, weeklyReset := now.Add(3*time.Hour).Truncate(time.Minute), now.Add(4*24*time.Hour).Truncate(time.Hour)
	status := agentstate.RateLimitAllowed
	if fiveHour >= 80 {
		status = agentstate.RateLimitAllowedWarning
	}
	return agentstate.AgentUsage{
		Context:     &agentstate.ContextUsage{Used: min(18000+n*9500, 200000), Size: 200000},
		PromptCache: &agentstate.PromptCache{TTLSeconds: 3600, ExpiresAt: now.Add(time.Hour)},
		RateLimits: []agentstate.RateLimit{
			{ID: "five_hour", Label: "5-hour limit", UsedPercent: &fiveHour, ResetsAt: &fiveHourReset, Status: status},
			{ID: "seven_day", Label: "Weekly limit", UsedPercent: &weekly, ResetsAt: &weeklyReset},
		},
	}
}
