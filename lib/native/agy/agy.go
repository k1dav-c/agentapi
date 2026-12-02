// Package agy drives Antigravity CLI (agy) through the Agent Client
// Protocol (`agy acp`): JSON-RPC 2.0 on stdin and stdout, one message per
// line. A turn is one session/prompt request, whose response ends it; the
// session/update notifications meanwhile stream the reply and the tool
// calls, and agy asks for approvals with session/request_permission.
package agy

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
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agentio"
	"github.com/coder/agentapi/lib/native/procutil"
	"github.com/coder/agentapi/lib/procenv"
)

// Config configures the Antigravity CLI adapter.
type Config struct {
	// Program is the Antigravity CLI executable, usually "agy".
	Program string
	// Args are the user's arguments after the program. Mode and session
	// options are refused (see NewFactory); the adapter adds its own.
	Args []string
	// CWD is the working directory of the agent.
	CWD string
	// Env is the agent's environment; nil means this process's. Variables
	// leaked from a parent agent session are removed either way.
	Env    []string
	Logger *slog.Logger
	// StartProcess starts Antigravity CLI; nil runs Program with procutil.Start.
	StartProcess procutil.StartFunc
	// Clock is the real clock when nil.
	Clock quartz.Clock
	// Quota returns what `agy -p /quota` prints; nil runs Program.
	Quota func(ctx context.Context) (string, error)
}

// NewFactory returns a factory for Antigravity CLI adapters, or an error for
// options the native transport can't pass on. A resume ref is an agy
// session ID reported earlier with Sink.SessionRef, which the new process
// resumes. agy can't fork a session over ACP.
func NewFactory(cfg Config) (native.Factory, error) {
	args, err := filterArgs(cfg.Args)
	if err != nil {
		return nil, err
	}
	return func(resume native.Resume) (native.Adapter, error) {
		if resume.Fork && resume.Ref != "" {
			return nil, fmt.Errorf("agy can't fork a session: %w", native.ErrUnsupported)
		}
		return newAdapter(cfg, args, resume.Ref), nil
	}, nil
}

func (cfg Config) logger() *slog.Logger {
	if cfg.Logger == nil {
		return slog.Default()
	}
	return cfg.Logger
}

// Timeouts.
const (
	// interruptTimeout is how long an interrupted turn waits for
	// Antigravity CLI to end it before the adapter ends it.
	interruptTimeout = agentio.InterruptTimeout
	// snapshotInterval is the shortest time between two snapshots of a
	// message that is streaming.
	snapshotInterval = agentio.SnapshotInterval
)

// errExited is returned for operations after Antigravity CLI exited.
var errExited = errors.New("agy exited")

// Adapter is a native.Adapter for Antigravity CLI.
type Adapter struct {
	cfg Config
	// args are the user's arguments passed on to Antigravity CLI.
	args []string
	log  *slog.Logger
	// drift counts what Antigravity CLI sends that the adapter doesn't read.
	drift     *agentio.Drift
	resumeRef string
	// idPrefix starts the IDs of the messages and requests the adapter
	// makes, so that they don't repeat those of an earlier adapter.
	idPrefix string

	// The timeout of the constant above, which tests change, and the
	// clock of the snapshot and interrupt timers.
	interruptTimeout time.Duration
	clock            quartz.Clock
	// lineHandled, if set, is called after each stdout line is handled.
	lineHandled func()

	// quota reads the account's limits; quotaBusy is set while it runs.
	quota     quotaFunc
	quotaBusy atomic.Bool
	// ctx ends once Close is called; work the adapter starts on its own,
	// such as a quota read, stops with it.
	ctx    context.Context
	cancel context.CancelFunc

	writer *agentio.Writer
	host   *agentio.Host
	// calls are the requests waiting for their responses, by id; Close
	// fails them with errExited once Antigravity CLI's output ended.
	calls agentio.Calls[int64, rpcReply]

	mu        sync.Mutex
	started   bool
	exited    bool
	nextID    int64
	sessionID string
	caps      agentstate.Capabilities
	// turnActive is set from StartTurn until the turn ended; turnSeq
	// numbers the turns, so a late response or timer knows whether its
	// turn still runs, and prompt is the input of the turn turnSeq.
	turnActive bool
	turnSeq    int
	prompt     native.Input
	// interrupted is set by Interrupt and cleared when the turn ends.
	interrupted bool
	// prompts numbers the session/prompt requests; livePrompt is the one
	// whose response ends the turn: a steer's, once agy took it. steers are
	// the steers waiting for agy to take them, by the prompt they follow.
	prompts    int
	livePrompt int
	steers     map[int]*steer
	// turnEnded is closed when the running turn ends.
	turnEnded chan struct{}
	// permissions are the approvals Antigravity CLI waits on, by request ID.
	permissions map[string]*permission
	// modes, models and config are what the session offers; modeID,
	// modelID and effort what it runs with. bypass: the adapter approves
	// agy's requests; skipsPermissions: agy approves everything itself
	// (--dangerously-skip-permissions). See settings.go.
	modes            []sessionMode
	models           []modelInfo
	config           []configOption
	modeID           string
	modelID          string
	effort           string
	bypass           bool
	skipsPermissions bool

	// Loop state; only the event loop goroutine touches it.
	loop loopState
}

var (
	_ native.Adapter      = (*Adapter)(nil)
	_ native.Configurable = (*Adapter)(nil)
)

func newAdapter(cfg Config, args []string, resumeRef string) *Adapter {
	if cfg.Program == "" {
		cfg.Program = "agy"
	}
	if cfg.StartProcess == nil {
		cfg.StartProcess = procutil.Start
	}
	if cfg.Clock == nil {
		cfg.Clock = quartz.NewReal()
	}
	log := cfg.logger().With("agent", "agy")
	a := &Adapter{
		cfg:              cfg,
		args:             args,
		log:              log,
		drift:            agentio.NewDrift("Antigravity CLI", log),
		resumeRef:        resumeRef,
		idPrefix:         "agy-" + native.RequestPrefix(),
		interruptTimeout: interruptTimeout,
		clock:            cfg.Clock,
		writer:           agentio.NewWriter("agy"),
		permissions:      make(map[string]*permission),
		caps:             agentstate.Capabilities{Interrupt: true, Steer: true, Settings: true},
		skipsPermissions: skipsPermissions(args),
	}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.quota = cfg.Quota
	if a.quota == nil {
		a.quota = a.runQuota
	}
	a.host = agentio.NewHost(agentio.HostConfig{
		Name:   "Antigravity CLI",
		Logger: log,
		Clock:  cfg.Clock,
		Start:  cfg.StartProcess,
		Writer: a.writer,
	})
	return a
}

// Start launches Antigravity CLI, initializes the connection and opens the
// session: session/load for a resume ref, else session/new. Without a
// login Antigravity CLI refuses the session, and Start returns a
// native.LoginRequiredError.
func (a *Adapter) Start(ctx context.Context, sink native.Sink) error {
	args := acpArgs(a.args)
	a.log.Info("Starting Antigravity CLI in ACP mode", "program", a.cfg.Program, "resume", a.resumeRef != "")
	a.log.Debug("Antigravity CLI command line", "args", args)
	// Before the loop runs, which owns it from then on.
	a.loop = a.newLoopState(sink)
	_, err := a.host.Launch(procutil.Command{
		Program: a.cfg.Program,
		Args:    args,
		Dir:     a.cfg.CWD,
		Env:     procenv.ForAgent(a.cfg.Env),
		Logger:  a.log,
	}, agentio.Loop{Line: a.handleRecord, NextWake: a.nextWake, Wake: a.wake, Ended: a.handleExit})
	if err != nil {
		return err
	}

	var init initializeResult
	err = a.request(ctx, "initialize", initializeParams{
		ProtocolVersion: protocolVersion,
		ClientInfo:      implementation{Name: "agentapi", Title: "AgentAPI", Version: version.Version},
	}, &init)
	if err != nil {
		return a.startError(err)
	}
	if init.AgentInfo != nil {
		a.drift.SetVersion(init.AgentInfo.Version)
		a.log.Info("Antigravity CLI connected", "version", init.AgentInfo.Version, "protocol", init.ProtocolVersion)
	}

	var session sessionResult
	canResume := init.AgentCapabilities.SessionCapabilities.Resume != nil
	switch {
	case a.resumeRef != "" && canResume:
		// session/resume opens the session without replaying it.
		err = a.request(ctx, "session/resume", loadSessionParams{SessionID: a.resumeRef, CWD: a.cfg.CWD, MCPServers: []any{}}, &session)
		session.SessionID = a.resumeRef
	case a.resumeRef != "":
		if !init.AgentCapabilities.LoadSession {
			return a.startError(errors.New("it can't load a session"))
		}
		// agy replays the session's messages before it answers; the
		// conversation has them already.
		a.runOnLoop(func() { a.loop.loading = true })
		err = a.request(ctx, "session/load", loadSessionParams{SessionID: a.resumeRef, CWD: a.cfg.CWD, MCPServers: []any{}}, &session)
		a.runOnLoop(func() { a.loop.loading = false })
		session.SessionID = a.resumeRef
	default:
		err = a.request(ctx, "session/new", newSessionParams{CWD: a.cfg.CWD, MCPServers: []any{}}, &session)
	}
	if err != nil {
		var rpcErr *rpcError
		if errors.As(err, &rpcErr) && isLoginError(rpcErr) {
			login := loginHint
			login.Detail = strings.TrimRight(rpcErr.Message, ".") + ". " + loginHint.Detail
			return &native.LoginRequiredError{Login: login}
		}
		return a.startError(err)
	}
	if session.SessionID == "" {
		return a.startError(errors.New("it opened a session without an ID"))
	}

	a.mu.Lock()
	a.sessionID = session.SessionID
	a.caps.Resume = init.AgentCapabilities.LoadSession || canResume
	a.caps.Images = init.AgentCapabilities.PromptCapabilities.Image
	if session.Modes != nil {
		a.modes, a.modeID = session.Modes.AvailableModes, session.Modes.CurrentModeID
	}
	if session.Models != nil {
		a.models, a.modelID = session.Models.AvailableModels, session.Models.CurrentModelID
	}
	a.setConfig(session.ConfigOptions)
	// The adapter approves for agy unless it starts planning or in its
	// own review (auto), as the user's agy settings may have it.
	a.bypass = a.skipsPermissions || a.modeID == "" || a.modeID == "default" || a.modeID == "accept-edits"
	a.mu.Unlock()
	a.log.Info("Antigravity CLI session open", "session", session.SessionID, "mode", a.modeID, "model", a.modelID)
	if !a.runOnLoop(func() { a.handleOpened(session.SessionID) }) {
		return a.startError(errExited)
	}
	a.mu.Lock()
	a.started = true
	a.mu.Unlock()
	return nil
}

// startError stops Antigravity CLI, which didn't open its session, and says
// why. When it exited, its exit error and stderr say why.
func (a *Adapter) startError(err error) error {
	return a.host.StartError(fmt.Errorf("agy didn't open its session: %w", err))
}

// register registers a request under a new id. onResult, if set, gets its
// response on the loop.
func (a *Adapter) register(onResult func(rpcReply, error)) (int64, *agentio.Call[rpcReply], error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.exited {
		return 0, nil, errExited
	}
	a.nextID++
	id := a.nextID
	call, err := a.calls.Add(id, onResult)
	if err != nil {
		return 0, nil, err
	}
	return id, call, nil
}

// request sends a request and waits for its response, which it decodes
// into out unless out is nil. An error response is an *rpcError. A request
// that was sent and got no response fails with native.ErrUnconfirmed.
func (a *Adapter) request(ctx context.Context, method string, params, out any) error {
	id, call, err := a.register(nil)
	if err != nil {
		return err
	}
	if err := a.writer.Write(ctx, outRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}); err != nil {
		a.calls.WriteFailed(id, err)
		return err
	}
	r, err := a.calls.Await(ctx, id, call)
	if err != nil {
		return err
	}
	if r.err != nil {
		return r.err
	}
	if out != nil && len(r.result) > 0 {
		if err := a.drift.Decode(method+" result", r.result, out); err != nil {
			a.log.Warn("Malformed Antigravity CLI result", "method", method, "error", err)
		}
	}
	return nil
}

// notify sends a notification.
func (a *Adapter) notify(ctx context.Context, method string, params any) error {
	return a.writer.Write(ctx, outNotification{JSONRPC: "2.0", Method: method, Params: params})
}

// StartTurn sends the message as a session/prompt request. It returns once
// the request was written: its response comes when the turn ends, and the
// loop handles it.
func (a *Adapter) StartTurn(ctx context.Context, input native.Input) error {
	if err := a.ready(); err != nil {
		return err
	}
	prompt, err := promptBlocks(input)
	if err != nil {
		return err
	}
	a.mu.Lock()
	if a.turnActive {
		a.mu.Unlock()
		return native.ErrTurnActive
	}
	a.turnActive = true
	a.turnSeq++
	turn := a.turnSeq
	a.prompt = input
	a.interrupted = false
	a.turnEnded = make(chan struct{})
	a.prompts++
	number := a.prompts
	a.livePrompt = number
	sessionID := a.sessionID
	a.mu.Unlock()

	id, _, err := a.register(func(r rpcReply, err error) { a.promptDone(turn, number, r, err) })
	if err == nil {
		err = a.writer.Write(ctx, outRequest{JSONRPC: "2.0", ID: id, Method: "session/prompt", Params: promptParams{SessionID: sessionID, Prompt: prompt}})
		if err != nil {
			a.calls.WriteFailed(id, err)
		}
	}
	if err != nil && !errors.Is(err, native.ErrUnconfirmed) {
		// Antigravity CLI didn't get it: no turn began.
		a.mu.Lock()
		if a.turnSeq == turn {
			a.turnActive = false
			close(a.turnEnded)
		}
		a.mu.Unlock()
		return err
	}
	// Antigravity CLI may stream the reply before this runs; the turn began
	// with whatever came first.
	a.post(func() { a.beginTurn(turn) })
	return err
}

// steer is a message sent while a turn runs, until agy took it or
// refused it.
type steer struct {
	// prompt is the steer's own prompt number.
	prompt int
	input  native.Input
	done   chan error
}

// Steer sends the message as another session/prompt of the session. agy
// takes it into the running turn: it answers the prompt before with
// end_turn, and the steer's response ends the turn. It refuses one while an
// approval waits, with an error at once. Steer returns once agy took the
// message or refused it.
func (a *Adapter) Steer(ctx context.Context, input native.Input) error {
	if err := a.ready(); err != nil {
		return err
	}
	blocks, err := promptBlocks(input)
	if err != nil {
		return err
	}
	a.mu.Lock()
	switch {
	case !a.turnActive || a.interrupted:
		a.mu.Unlock()
		return native.ErrNoActiveTurn
	case len(a.permissions) > 0:
		a.mu.Unlock()
		return errors.New("agy waits for an approval: answer it before you add a message")
	}
	turn, before := a.turnSeq, a.livePrompt
	a.prompts++
	s := &steer{prompt: a.prompts, input: input, done: make(chan error, 1)}
	if a.steers == nil {
		a.steers = make(map[int]*steer)
	}
	a.steers[before] = s
	a.livePrompt = s.prompt
	sessionID := a.sessionID
	a.mu.Unlock()

	id, _, err := a.register(func(r rpcReply, err error) { a.promptDone(turn, s.prompt, r, err) })
	if err == nil {
		err = a.writer.Write(ctx, outRequest{JSONRPC: "2.0", ID: id, Method: "session/prompt", Params: promptParams{SessionID: sessionID, Prompt: blocks}})
		if err != nil {
			a.calls.WriteFailed(id, err)
		}
	}
	if err != nil && !errors.Is(err, native.ErrUnconfirmed) {
		a.dropSteer(before, s)
		return err
	}
	select {
	case err := <-s.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// dropSteer forgets a steer agy didn't take: the prompt before it ends
// the turn again.
func (a *Adapter) dropSteer(before int, s *steer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.steers[before] == s {
		delete(a.steers, before)
		if a.livePrompt == s.prompt {
			a.livePrompt = before
		}
	}
}

// Interrupt sends session/cancel. Antigravity CLI answers the prompt with
// stopReason "cancelled", which ends the turn; if it doesn't within
// interruptTimeout, the adapter ends the turn.
func (a *Adapter) Interrupt(ctx context.Context) error {
	if err := a.ready(); err != nil {
		return err
	}
	a.mu.Lock()
	if !a.turnActive {
		a.mu.Unlock()
		return native.ErrNoActiveTurn
	}
	first := !a.interrupted
	a.interrupted = true
	turn := a.turnSeq
	sessionID := a.sessionID
	a.mu.Unlock()
	err := a.notify(ctx, "session/cancel", sessionIDParams{SessionID: sessionID})
	if errors.Is(err, native.ErrUnconfirmed) {
		a.log.Warn("Antigravity CLI didn't confirm the cancel; the turn ends by the deadline if Antigravity CLI doesn't end it", "error", err)
		err = nil
	}
	if err != nil {
		a.mu.Lock()
		if first && a.turnSeq == turn {
			a.interrupted = false
		}
		a.mu.Unlock()
		return err
	}
	a.post(func() {
		if a.isCurrentTurn(turn) {
			// ACP: the client answers the approvals still open as
			// cancelled once it sent session/cancel.
			a.cancelPermissions(true)
			a.loop.interrupt.Start()
		}
	})
	return nil
}

// Capabilities reports interrupt and settings, resume when Antigravity CLI can
// load a session, and images when it takes them.
func (a *Adapter) Capabilities() agentstate.Capabilities {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.caps
}

// Wait returns when Antigravity CLI has exited and the loop handled its output.
func (a *Adapter) Wait() error {
	return a.host.Wait()
}

// Close stops Antigravity CLI: it cancels a running turn, so the session
// doesn't end in a tool call without result, closes stdin, which ends
// Antigravity CLI, then sends SIGTERM and SIGKILL to the process group if it
// doesn't exit.
func (a *Adapter) Close() error {
	a.cancel()
	a.host.Close(a.cancelForClose)
	return nil
}

// cancelForClose cancels a running turn, if any, and returns a channel
// closed once it ended.
func (a *Adapter) cancelForClose(ctx context.Context) <-chan struct{} {
	a.mu.Lock()
	busy := a.turnActive && !a.exited
	ended := a.turnEnded
	sessionID := a.sessionID
	if busy {
		a.interrupted = true
	}
	a.mu.Unlock()
	if !busy {
		return nil
	}
	go func() {
		if a.notify(ctx, "session/cancel", sessionIDParams{SessionID: sessionID}) == nil {
			a.post(func() { a.cancelPermissions(false) })
		}
	}()
	return ended
}

// ready returns an error until Start has completed, and after Antigravity CLI
// exited.
func (a *Adapter) ready() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.exited {
		return errExited
	}
	if !a.started {
		return native.ErrNotStarted
	}
	return nil
}

// promptBlocks is the prompt of a message: its text, then its images.
func promptBlocks(input native.Input) ([]contentBlock, error) {
	blocks := []contentBlock{{Type: "text", Text: input.Text}}
	for _, img := range input.Images {
		data, err := img.Base64()
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, contentBlock{Type: "image", Data: data, MimeType: img.MediaType})
	}
	return blocks, nil
}

// decodeParams decodes the params of a message from Antigravity CLI. A field of
// another type is left out (see agentio.Decode); params that don't decode
// are counted as drift.
func decodeParams[T any](a *Adapter, method string, raw json.RawMessage) (T, bool) {
	var v T
	return v, a.drift.Decode(method, raw, &v) == nil
}
