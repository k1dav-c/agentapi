package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/internal/version"
	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/drift"
	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agentio"
	"github.com/coder/agentapi/lib/native/jsonrpc"
	"github.com/coder/agentapi/lib/native/procutil"
	"github.com/coder/agentapi/lib/procenv"
	"github.com/coder/agentapi/lib/providerproxy"
)

// Config configures the adapters a Factory creates.
type Config struct {
	// Program is the codex executable; Args are the user's arguments after
	// it (see parseArgs).
	Program string
	Args    []string
	// CWD is the directory Codex works in, unless -C/--cd says otherwise.
	CWD string
	// Env is the environment of app-server; nil means os.Environ().
	// Variables a parent agent session sets are removed either way.
	Env    []string
	Logger *slog.Logger
	// Drift collects what the CLI sends that the adapter doesn't
	// understand, for the summary; nil collects nothing.
	Drift *drift.Collector

	// StartProcess starts app-server; nil runs Program with procutil.Start.
	// Tests inject pipes.
	StartProcess procutil.StartFunc
	// StopTimeout is how long Close waits for app-server to exit after
	// closing its stdin before it sends SIGTERM, and again before SIGKILL,
	// and before that for a turn it interrupted to end. Zero means 3s, 2s,
	// and 3s for the turn.
	StopTimeout time.Duration
	// SnapshotInterval is the least time between two snapshots of a
	// streaming message. Zero means 100 ms.
	SnapshotInterval time.Duration
	// InterruptTimeout is how long to wait for app-server to end an
	// interrupted turn before ending it here. Zero means 10 s.
	InterruptTimeout time.Duration
	// Clock times snapshots, interrupted turns and Close; nil means the
	// real clock.
	Clock quartz.Clock
	// ProviderProxy is where app-server calls a model provider; without
	// one it can't run on any.
	ProviderProxy native.ProviderProxy
	// HubLogin has the hub's login token, which Codex starts on when it
	// has no login of its own; nil has none.
	HubLogin *hublogin.Source
	// LoginStatus runs `codex login status`, which says whether Codex has
	// a login of its own, and returns its stdout and the end of its
	// stderr; nil runs it with procutil.OutputStderr.
	LoginStatus func(ctx context.Context, cmd procutil.Command) (stdout, stderr []byte, err error)
}

// NewFactory checks the command line and returns a factory for adapters
// that run it. An empty resume ref starts a new thread; otherwise the
// adapter resumes that thread, or with Fork, a copy of it.
func NewFactory(cfg Config) (native.Factory, error) {
	opts, err := parseArgs(cfg.Args, cfg.CWD)
	if err != nil {
		return nil, err
	}
	return func(resume native.Resume) (native.Adapter, error) {
		a := newAdapter(cfg, opts, resume.Ref)
		a.fork = resume.Fork && resume.Ref != ""
		a.launch = resume.Provider
		a.carry = resume.Carry
		a.account = resume.Account
		return a, nil
	}, nil
}

// optOutNotifications are notifications the adapter doesn't use; some are
// large (moderation metadata).
var optOutNotifications = []string{
	"turn/moderationMetadata",
	"remoteControl/status/changed",
	"turn/diff/updated",
	"thread/started",
	"app/list/updated",
	"fs/changed",
	"thread/settings/updated",
}

// Adapter is a native.Adapter for one `codex app-server` process and one
// thread.
type Adapter struct {
	cfg       Config
	opts      launchOptions
	resumeRef string
	// fork opens a copy of the thread resumeRef.
	fork bool
	// launch is the provider app-server runs on, nil for Codex's own. See
	// provider.go.
	launch *native.ProviderRun
	// account is the account app-server runs on, nil without accounts.
	account *native.AccountRun
	// hubLogin is the hub's login token app-server runs on, or the one
	// OpenAI refused; nil on a login of its own. Start sets it before the
	// read loop runs.
	hubLogin *hublogin.Login
	// carry is the conversation a new thread gets, of a switch of
	// providers.
	carry []conv.Message
	log   *slog.Logger
	// drift counts what app-server sends that the adapter doesn't read.
	drift *agentio.Drift
	// prefix makes request IDs unique across processes: app-server numbers
	// its requests from 0 in every process.
	prefix string

	// host runs app-server and the read loop.
	host   *agentio.Host
	sink   native.Sink
	writer *agentio.Writer
	// rpc sends the adapter's requests and matches app-server's responses
	// to them.
	rpc    *jsonrpc.Client
	titles agentio.TitleUpdates

	mu       sync.Mutex
	started  bool
	threadID string
	// activeTurn is the turn app-server is working on, or ""; turnDone is
	// closed when it ends.
	activeTurn string
	turnDone   chan struct{}
	// interrupting marks the active turn while Interrupt asks app-server
	// to stop it.
	interrupting map[string]bool
	requests     map[string]*pendingRequest
	// settings are the thread's settings, with the changes in pending,
	// which the next turn/start carries; models are app-server's models,
	// nil until listed. See settings.go.
	settings agentstate.Settings
	pending  agentstate.Settings
	models   []native.ModelOption
	// plan: the thread plans (the plan collaboration mode), or will from
	// the next turn. collab is the collaboration mode the thread has, ""
	// for none; it overrides the model and effort of its turns, so
	// collabStale says a change to them needs it sent again. planWait is
	// the plan request the current turn waits on. See plan.go.
	plan        bool
	collab      string
	collabStale bool
	planWait    string

	// handled counts the lines the read loop has handled.
	handled atomic.Int64

	// loop is owned by the read loop.
	loop loopState
}

var (
	_ native.Adapter      = (*Adapter)(nil)
	_ native.Configurable = (*Adapter)(nil)
	_ native.Compacter    = (*Adapter)(nil)
)

func newAdapter(cfg Config, opts launchOptions, resumeRef string) *Adapter {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.SnapshotInterval == 0 {
		cfg.SnapshotInterval = agentio.SnapshotInterval
	}
	if cfg.InterruptTimeout == 0 {
		cfg.InterruptTimeout = agentio.InterruptTimeout
	}
	if cfg.Clock == nil {
		cfg.Clock = quartz.NewReal()
	}
	if cfg.LoginStatus == nil {
		cfg.LoginStatus = runLoginStatus
	}
	logger = logger.With("agent", "codex")
	writer := agentio.NewWriter("codex app-server")
	a := &Adapter{
		cfg:          cfg,
		opts:         opts,
		resumeRef:    resumeRef,
		log:          logger,
		drift:        agentio.NewDrift("Codex app-server", "codex", logger, cfg.Drift),
		prefix:       native.IDPrefix("codex"),
		writer:       writer,
		rpc:          jsonrpc.NewClient(writer),
		interrupting: make(map[string]bool),
		requests:     make(map[string]*pendingRequest),
	}
	a.host = agentio.NewHost(agentio.HostConfig{
		Name:           "Codex app-server",
		Logger:         a.log,
		Clock:          cfg.Clock,
		Start:          cfg.StartProcess,
		Writer:         a.writer,
		StdinGrace:     cfg.StopTimeout,
		TermGrace:      cfg.StopTimeout,
		InterruptGrace: cfg.StopTimeout,
	})
	a.loop.a = a
	a.loop.throttle = agentio.NewThrottle[*msgState](cfg.Clock, cfg.SnapshotInterval)
	a.loop.interrupt = agentio.NewInterruptDeadline(cfg.Clock, cfg.InterruptTimeout)
	return a
}

// Capabilities implements native.Adapter.
func (a *Adapter) Capabilities() agentstate.Capabilities {
	return agentstate.Capabilities{Steer: true, Interrupt: true, Resume: true, Images: true, Settings: true, Compact: true}
}

// command returns the app-server command line; endpoint is where it calls
// the provider it runs on (nil: Codex's own).
func (a *Adapter) command(endpoint *providerproxy.Endpoint) []string {
	args := append([]string{"app-server"}, a.opts.appServerArgs...)
	if a.launch != nil && endpoint != nil {
		// After the user's -c, which they override.
		args = append(args, providerArgs(a.launch.Provider, *endpoint)...)
	}
	return args
}

// env is app-server's environment: on a provider, with the proxy's token.
func (a *Adapter) env(endpoint *providerproxy.Endpoint) []string {
	var set []string
	if a.account != nil {
		set = append(set, a.account.Env...)
	}
	if endpoint != nil {
		set = append(set, providerKeyEnv+"="+endpoint.Token)
	}
	return procenv.ForAgent(a.cfg.Env, set...)
}

// Start implements native.Adapter: it starts app-server, initializes the
// connection, checks the login and starts (or resumes) the thread. Without
// a login it returns a native.LoginRequiredError.
func (a *Adapter) Start(ctx context.Context, sink native.Sink) error {
	endpoint, err := a.launchEndpoint()
	if err != nil {
		a.rpc.Close(errExited)
		return err
	}
	env := append(a.env(endpoint), a.hubLoginEnv(ctx)...)
	a.mu.Lock()
	a.sink = sink
	a.mu.Unlock()
	// The read loop handles app-server's messages in order, and is the
	// only goroutine that calls the sink.
	_, err = a.host.Launch(procutil.Command{
		Program: a.cfg.Program,
		Args:    a.command(endpoint),
		Dir:     a.cwd(),
		Env:     env,
		Logger:  a.log,
	}, agentio.Loop{Line: a.handleLine, NextWake: a.loop.nextWake, Wake: a.loop.wake, Ended: a.outputEnded})
	if err != nil {
		a.rpc.Close(errExited)
		return err
	}

	if err := a.handshake(ctx); err != nil {
		// Once app-server exited, its stderr says why (a bad -c value, …).
		return a.host.StartError(err)
	}
	a.mu.Lock()
	a.started = true
	a.mu.Unlock()
	return nil
}

// cwd is the directory of the thread.
func (a *Adapter) cwd() string {
	if a.opts.cwd != "" {
		return a.opts.cwd
	}
	return a.cfg.CWD
}

func (a *Adapter) handshake(ctx context.Context) error {
	result, err := a.call(ctx, "initialize", initializeParams{
		ClientInfo: clientInfo{Name: "agentapi", Title: "AgentAPI", Version: version.Version},
		Capabilities: initializeCapabilities{
			ExperimentalAPI:           true,
			OptOutNotificationMethods: optOutNotifications,
		},
	}, nil)
	if err != nil {
		return fmt.Errorf("initialize codex app-server: %w", err)
	}
	var info initializeResponse
	if a.drift.Decode("initialize response", result, &info) == nil && info.UserAgent != "" {
		a.log.Debug("Connected to codex app-server", "userAgent", info.UserAgent)
		// Until the thread says which version of the CLI runs.
		a.drift.SetVersion(userAgentVersion(info.UserAgent))
	}
	if err := a.notify(ctx, "initialized", nil); err != nil {
		return err
	}
	if err := a.checkLogin(ctx); err != nil {
		return err
	}

	if a.fork {
		err := a.openThread(ctx, "thread/fork", a.resumeParams(), false)
		if err != nil {
			return fmt.Errorf("fork codex thread %s: %w", a.resumeRef, err)
		}
		return nil
	}
	if a.resumeRef != "" {
		err := a.openThread(ctx, "thread/resume", a.resumeParams(), true)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil || a.loopEnded() {
			return fmt.Errorf("resume codex thread %s: %w", a.resumeRef, err)
		}
		msg := fmt.Sprintf("Could not resume Codex thread %s (%v); starting a new thread.", a.resumeRef, err)
		a.log.Warn("Could not resume the Codex thread; starting a new one", "thread", a.resumeRef, "error", err)
		_ = a.inLoop(ctx, func() { a.loop.warn(msg) })
	}
	err = a.openThread(ctx, "thread/start", threadStartParams{
		CWD:            a.cwd(),
		Model:          a.launchModel(),
		ApprovalPolicy: a.opts.approvalPolicy,
		Sandbox:        a.opts.sandbox,
	}, false)
	if err != nil {
		return fmt.Errorf("start codex thread: %w", err)
	}
	if err := a.injectCarry(ctx); err != nil {
		return fmt.Errorf("give the codex thread the conversation: %w", err)
	}
	return nil
}

// resumeParams are the params of the thread/resume or thread/fork of
// resumeRef.
func (a *Adapter) resumeParams() threadResumeParams {
	return threadResumeParams{
		ThreadID:       a.resumeRef,
		ExcludeTurns:   true,
		CWD:            a.cwd(),
		Model:          a.launchModel(),
		ApprovalPolicy: a.opts.approvalPolicy,
		Sandbox:        a.opts.sandbox,
	}
}

var errNoThread = errors.New("codex app-server returned no thread")

// openThread starts, resumes or forks the thread with method.
func (a *Adapter) openThread(ctx context.Context, method string, params any, resumed bool) error {
	if _, err := a.call(ctx, method, params, a.loop.threadOpened(resumed)); err != nil {
		return err
	}
	// threadOpened has run: it sets the thread before the response
	// returns.
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.threadID == "" {
		return errNoThread
	}
	return nil
}

// loopEnded reports whether app-server's output ended, which ends the
// read loop.
func (a *Adapter) loopEnded() bool {
	return a.host.OutputEnded()
}

// session returns the thread and the turn app-server is working on.
func (a *Adapter) session() (threadID, turnID string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.started {
		return "", "", native.ErrNotStarted
	}
	return a.threadID, a.activeTurn, nil
}

// StartTurn implements native.Adapter.
func (a *Adapter) StartTurn(ctx context.Context, input native.Input) error {
	return a.startTurn(ctx, input, "")
}

// startTurn sends input as a new turn. A turn with implement set carries
// out the plan the thread made, in that permission mode (see answerPlan).
func (a *Adapter) startTurn(ctx context.Context, input native.Input, implement agentstate.PermissionMode) error {
	threadID, turnID, err := a.session()
	if err != nil {
		return err
	}
	if turnID != "" {
		return native.ErrTurnActive
	}
	params := turnStartParams{ThreadID: threadID, Input: inputItems(input)}
	if !a.opts.summaryFromUser {
		params.Summary = "detailed"
	}
	changes := a.takeChanges(&params, implement)
	_, err = a.call(ctx, "turn/start", params, func(result json.RawMessage, rpcErr *jsonrpc.Error) {
		if rpcErr != nil {
			return
		}
		var resp turnResponse
		if a.drift.Decode("turn/start response", result, &resp) == nil && resp.Turn.ID != "" {
			a.loop.beginTurn(resp.Turn.ID)
		}
	})
	if err != nil {
		a.restoreChanges(changes)
		var rpcErr *jsonrpc.Error
		if errors.As(err, &rpcErr) && a.busy(rpcErr) {
			return native.ErrTurnActive
		}
		return fmt.Errorf("start turn: %w", err)
	}
	a.commitChanges(changes)
	return nil
}

// Compact implements native.Compacter: app-server compacts the thread in
// a turn of its own, whose contextCompaction item says it is done.
func (a *Adapter) Compact(ctx context.Context) error {
	threadID, turnID, err := a.session()
	if err != nil {
		return err
	}
	if turnID != "" {
		return native.ErrTurnActive
	}
	if _, err := a.call(ctx, "thread/compact/start", threadCompactStartParams{ThreadID: threadID}, nil); err != nil {
		return fmt.Errorf("compact the thread: %w", err)
	}
	return nil
}

// busy reports whether turn/start failed because app-server is working on
// another turn: the error says so, or the turn started meanwhile (its
// turn/started comes before the error).
func (a *Adapter) busy(err *jsonrpc.Error) bool {
	if isBusyError(err.Message) {
		return true
	}
	_, turnID, _ := a.session()
	return turnID != ""
}

// isBusyError reports whether a turn/start error says another turn is
// running, such as "thread already has an active or pending turn".
func isBusyError(message string) bool {
	m := strings.ToLower(message)
	if !strings.Contains(m, "turn") || strings.Contains(m, "no active turn") {
		return false
	}
	for _, busy := range []string{"already", "active", "running", "in progress", "pending"} {
		if strings.Contains(m, busy) {
			return true
		}
	}
	return false
}

// Steer implements native.Adapter with turn/steer. The message joins the
// running turn at its next model request; the current output continues.
func (a *Adapter) Steer(ctx context.Context, input native.Input) error {
	threadID, turnID, err := a.session()
	if err != nil {
		return err
	}
	if turnID == "" {
		return native.ErrNoActiveTurn
	}
	_, err = a.call(ctx, "turn/steer", turnSteerParams{
		ThreadID: threadID, ExpectedTurnID: turnID, Input: inputItems(input),
	}, nil)
	return turnCallError("steer turn", err)
}

// Interrupt implements native.Adapter with turn/interrupt. The turn ends
// with turn/completed (status interrupted) a few milliseconds later.
func (a *Adapter) Interrupt(ctx context.Context) error {
	threadID, turnID, err := a.session()
	if err != nil {
		return err
	}
	if turnID == "" {
		if waited, err := a.cancelPlanDecision(ctx); waited {
			return err
		}
	}
	if turnID == "" || !a.markInterrupting(turnID) {
		return native.ErrNoActiveTurn
	}
	_, err = a.call(ctx, "turn/interrupt", turnInterruptParams{ThreadID: threadID, TurnID: turnID},
		func(_ json.RawMessage, rpcErr *jsonrpc.Error) {
			if rpcErr == nil {
				a.loop.interruptSent(turnID)
			}
		})
	if err != nil {
		// The turn may go on: if it completes, it was not interrupted.
		a.mu.Lock()
		delete(a.interrupting, turnID)
		a.mu.Unlock()
	}
	return turnCallError("interrupt turn", err)
}

// interruptForClose interrupts the turn app-server works on, if any, and
// returns the channel its end closes.
func (a *Adapter) interruptForClose(ctx context.Context) <-chan struct{} {
	a.mu.Lock()
	done := a.turnDone
	a.mu.Unlock()
	if done == nil {
		return nil
	}
	// Not waited for: a write app-server doesn't read must not hold Close,
	// whose closing stdin makes it fail.
	go func() {
		if err := a.Interrupt(ctx); err != nil && !errors.Is(err, native.ErrNoActiveTurn) && ctx.Err() == nil {
			a.log.Debug("Failed to interrupt the turn before closing", "error", err)
		}
	}()
	return done
}

// markInterrupting marks turnID as being interrupted, unless it ended. A
// turn that completes before app-server sees the interrupt still ends as
// interrupted (see completeTurn).
func (a *Adapter) markInterrupting(turnID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeTurn != turnID {
		return false
	}
	a.interrupting[turnID] = true
	return true
}

// turnCallError maps the error of a call about the active turn: app-server
// says there is no active turn when it ended meanwhile.
func turnCallError(what string, err error) error {
	if err == nil {
		return nil
	}
	var rpcErr *jsonrpc.Error
	if errors.As(err, &rpcErr) && strings.Contains(strings.ToLower(rpcErr.Message), "no active turn") {
		return native.ErrNoActiveTurn
	}
	return fmt.Errorf("%s: %w", what, err)
}

// inputItems converts a user message to UserInput items: the text, then
// each image as a local file (native.InputFromText makes the paths
// absolute).
func inputItems(input native.Input) []userInput {
	items := []userInput{{Type: "text", Text: input.Text}}
	for _, img := range input.Images {
		items = append(items, userInput{Type: "localImage", Path: img.Path})
	}
	return items
}

// Wait implements native.Adapter: it returns once app-server exited and
// the loop handled its output (see agentio.Host).
func (a *Adapter) Wait() error {
	return a.host.Wait()
}

// Close implements native.Adapter: it interrupts the turn app-server works
// on (closing stdin mid-turn leaves the thread with a turn that never
// finished, which a resumed session goes on from), closes app-server's
// stdin (it exits on EOF), then sends SIGTERM and SIGKILL if it doesn't
// exit (see Config.StopTimeout).
func (a *Adapter) Close() error {
	a.host.Close(a.interruptForClose)
	// The loop does so when the output ends, if it ran.
	a.rpc.Close(errExited)
	return nil
}

// --- JSON-RPC plumbing ---

var errExited = errors.New("codex app-server exited")

// call sends a request and waits for its response, bounded by ctx. Once
// the loop has ended, waiting calls fail with errExited. A request that
// was sent and got no response fails with native.ErrUnconfirmed: app-server
// may carry it out all the same.
// onResult runs in the read loop before the caller sees the response, so
// the loop's state is updated before later notifications.
func (a *Adapter) call(ctx context.Context, method string, params any, onResult func(json.RawMessage, *jsonrpc.Error)) (json.RawMessage, error) {
	var then func(jsonrpc.Reply, error)
	if onResult != nil {
		then = func(r jsonrpc.Reply, _ error) { onResult(r.Result, r.Err) }
	}
	return a.rpc.Call(ctx, method, params, then)
}

func (a *Adapter) notify(ctx context.Context, method string, params any) error {
	return a.rpc.Notify(ctx, method, params)
}

// respondAsync answers a server request without blocking the read loop.
func (a *Adapter) respondAsync(id json.RawMessage, result any, rpcErr *jsonrpc.Error) {
	a.rpc.RespondAsync(id, result, rpcErr, a.log)
}

// inLoop runs f in the read loop, so it may call the sink. Unless it
// returns an error, the loop runs f.
func (a *Adapter) inLoop(ctx context.Context, f func()) error {
	err := a.host.Post(ctx, f)
	if errors.Is(err, agentio.ErrLoopEnded) {
		return errExited
	}
	return err
}

// handleLine handles a line of app-server's output in the read loop.
func (a *Adapter) handleLine(line []byte) {
	defer a.handled.Add(1)
	var msg rpcMessage
	changed, err := agentio.Decode(line, &msg)
	if err != nil {
		// The line isn't logged: it can hold the user's prompt.
		a.log.Warn("Ignoring a line from codex app-server that is not JSON", "error", err)
		return
	}
	a.drift.Changed(msg.kind(), changed)
	a.dispatch(msg)
}

// outputEnded handles the end of app-server's output, the read loop's last
// call: the process is gone.
func (a *Adapter) outputEnded() {
	a.loop.exited()
	a.rpc.Close(errExited)
}

// dispatch routes one message from app-server.
func (a *Adapter) dispatch(msg rpcMessage) {
	switch {
	case msg.Method == "" && len(msg.ID) > 0:
		a.handleResponse(msg)
	case msg.Method != "" && len(msg.ID) > 0:
		a.loop.serverRequest(msg)
	case msg.Method != "":
		a.loop.notification(msg)
	}
}

func (a *Adapter) handleResponse(msg rpcMessage) {
	var id int64
	if json.Unmarshal(msg.ID, &id) != nil {
		return
	}
	a.rpc.Resolve(id, jsonrpc.Reply{Result: msg.Result, Err: msg.Error})
}

// userAgentVersion is the CLI's version in app-server's user agent
// ("agentapi/0.177.4 (Ubuntu 24.4.0; x86_64) ..."), else the user agent.
func userAgentVersion(userAgent string) string {
	product, _, _ := strings.Cut(userAgent, " ")
	if _, version, ok := strings.Cut(product, "/"); ok && version != "" {
		return version
	}
	return userAgent
}
