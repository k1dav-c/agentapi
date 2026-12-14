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
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/internal/version"
	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agentio"
	"github.com/coder/agentapi/lib/native/jsonrpc"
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
// The session starts in native.DefaultPermissionMode unless agy starts
// in a mode of its own (see Start).
func NewFactory(cfg Config) (native.Factory, error) {
	return newFactory(cfg, os.Geteuid())
}

// newFactory is NewFactory for a process that runs as the user euid.
func newFactory(cfg Config, euid int) (native.Factory, error) {
	args, err := filterArgs(cfg.Args)
	if err != nil {
		return nil, err
	}
	defaultMode := native.DefaultPermissionMode(euid, procenv.ForAgent(cfg.Env))
	if defaultMode != agentstate.PermissionModeBypass && !skipsPermissions(args) {
		cfg.logger().Warn(native.RootDefaultWarning, "agent", "agy")
	}
	return func(resume native.Resume) (native.Adapter, error) {
		if resume.Fork && resume.Ref != "" {
			return nil, fmt.Errorf("agy can't fork a session: %w", native.ErrUnsupported)
		}
		a := newAdapter(cfg, args, resume.Ref)
		a.defaultMode = defaultMode
		return a, nil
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

	// clock is the clock of the snapshot and interrupt timers.
	clock quartz.Clock

	// quota reads the account's limits; quotaBusy is set while it runs.
	quota     quotaFunc
	quotaBusy atomic.Bool

	// sess runs Antigravity CLI and the event loop, writes its stdin, and
	// keeps whether it started and exited and the turn, under mu. Work
	// the adapter starts on its own, such as a quota read, stops with its
	// Context.
	sess *agentio.Session
	// rpc sends the adapter's requests; handleExit fails those still
	// waiting with errExited once Antigravity CLI's output ended.
	rpc *jsonrpc.Client

	mu        sync.Mutex
	sessionID string
	caps      agentstate.Capabilities
	// prompt is the input of the latest turn, which runs (sess.Turn) from
	// StartTurn until it ended.
	prompt native.Input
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
	// (--dangerously-skip-permissions); defaultMode is the permission mode
	// a session agy starts in default takes (bypass or ask, see
	// native.DefaultPermissionMode). See settings.go.
	defaultMode      agentstate.PermissionMode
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
		idPrefix:         native.IDPrefix("agy"),
		clock:            cfg.Clock,
		permissions:      make(map[string]*permission),
		caps:             agentstate.Capabilities{Interrupt: true, Steer: true, Settings: true},
		skipsPermissions: skipsPermissions(args),
		defaultMode:      agentstate.PermissionModeBypass,
	}
	a.sess = agentio.NewSession(agentio.SessionConfig{
		Name:             "Antigravity CLI",
		Short:            "agy",
		Logger:           log,
		Clock:            cfg.Clock,
		Start:            cfg.StartProcess,
		Mu:               &a.mu,
		Exited:           errExited,
		InterruptTimeout: interruptTimeout,
		SnapshotInterval: snapshotInterval,
		Hooks: agentio.SessionHooks{
			Line:           a.handleLine,
			EndInterrupted: func() { a.endTurn(native.TurnResult{StopReason: native.StopReasonInterrupted}) },
			ExitLocked:     a.exitLocked,
			Exited:         a.exited,
			CloseTurn:      a.cancelForClose,
		},
	})
	a.rpc = jsonrpc.NewClient(a.sess.Writer)
	a.quota = cfg.Quota
	if a.quota == nil {
		a.quota = a.runQuota
	}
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
	a.loop = a.newLoopState()
	err := a.sess.Launch(procutil.Command{
		Program: a.cfg.Program,
		Args:    args,
		Dir:     a.cfg.CWD,
		Env:     procenv.ForAgent(a.cfg.Env),
		Logger:  a.log,
	}, sink)
	if err != nil {
		return err
	}

	var init initializeResult
	err = a.request(ctx, "initialize", initializeParams{
		ProtocolVersion: protocolVersion,
		ClientInfo:      implementation{Name: "agentapi", Title: "AgentAPI", Version: version.Version},
	}, &init)
	if err != nil {
		return a.sess.StartError(err)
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
			return a.sess.StartError(errors.New("it can't load a session"))
		}
		// agy replays the session's messages before it answers; the
		// conversation has them already.
		a.sess.RunOnLoop(func() { a.loop.loading = true })
		err = a.request(ctx, "session/load", loadSessionParams{SessionID: a.resumeRef, CWD: a.cfg.CWD, MCPServers: []any{}}, &session)
		a.sess.RunOnLoop(func() { a.loop.loading = false })
		session.SessionID = a.resumeRef
	default:
		err = a.request(ctx, "session/new", newSessionParams{CWD: a.cfg.CWD, MCPServers: []any{}}, &session)
	}
	if err != nil {
		var rpcErr *jsonrpc.Error
		if errors.As(err, &rpcErr) && isLoginError(rpcErr) {
			login := loginHint
			login.Detail = strings.TrimRight(rpcErr.Message, ".") + ". " + loginHint.Detail
			return &native.LoginRequiredError{Login: login}
		}
		return a.sess.StartError(err)
	}
	if session.SessionID == "" {
		return a.sess.StartError(errors.New("it opened a session without an ID"))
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
	// agy starts in default unless the user's agy settings pick another
	// mode, so default is no choice: the session takes the default
	// permission mode, bypass (the adapter approves for agy) or ask. In
	// accept-edits, plan or auto agy keeps its mode.
	a.bypass = a.skipsPermissions ||
		a.defaultMode == agentstate.PermissionModeBypass && (a.modeID == "" || a.modeID == bypassMode)
	a.mu.Unlock()
	a.log.Info("Antigravity CLI session open", "session", session.SessionID, "mode", a.modeID, "model", a.modelID)
	if !a.sess.RunOnLoop(func() { a.handleOpened(session.SessionID) }) {
		return a.sess.StartError(errExited)
	}
	a.sess.MarkStarted()
	return nil
}

// request sends a request and waits for its response, which it decodes
// into out unless out is nil. An error response is a *jsonrpc.Error. A
// request that was sent and got no response fails with
// native.ErrUnconfirmed.
func (a *Adapter) request(ctx context.Context, method string, params, out any) error {
	result, err := a.rpc.Call(ctx, method, params, nil)
	if err != nil {
		return err
	}
	if out != nil && len(result) > 0 {
		if err := a.drift.Decode(method+" result", result, out); err != nil {
			a.log.Warn("Malformed Antigravity CLI result", "method", method, "error", err)
		}
	}
	return nil
}

// StartTurn sends the message as a session/prompt request. It returns once
// the request was written: its response comes when the turn ends, and the
// loop handles it.
func (a *Adapter) StartTurn(ctx context.Context, input native.Input) error {
	if err := a.sess.Ready(); err != nil {
		return err
	}
	prompt, err := promptBlocks(input)
	if err != nil {
		return err
	}
	a.mu.Lock()
	if a.sess.Turn.Active() {
		a.mu.Unlock()
		return native.ErrTurnActive
	}
	turn := a.sess.Turn.Begin()
	a.prompt = input
	a.turnEnded = make(chan struct{})
	a.prompts++
	number := a.prompts
	a.livePrompt = number
	sessionID := a.sessionID
	a.mu.Unlock()

	_, err = a.rpc.Send(ctx, "session/prompt", promptParams{SessionID: sessionID, Prompt: prompt},
		func(r jsonrpc.Reply, err error) { a.promptDone(turn, number, r, err) })
	if err != nil && !errors.Is(err, native.ErrUnconfirmed) {
		// Antigravity CLI didn't get it: no turn began.
		a.mu.Lock()
		if a.sess.Turn.Abandon(turn) {
			close(a.turnEnded)
		}
		a.mu.Unlock()
		return err
	}
	// Antigravity CLI may stream the reply before this runs; the turn began
	// with whatever came first.
	a.sess.Post(func() { a.beginTurn(turn) })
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
	if err := a.sess.Ready(); err != nil {
		return err
	}
	blocks, err := promptBlocks(input)
	if err != nil {
		return err
	}
	a.mu.Lock()
	switch {
	case !a.sess.Turn.Active() || a.sess.Turn.Interrupted():
		a.mu.Unlock()
		return native.ErrNoActiveTurn
	case len(a.permissions) > 0:
		a.mu.Unlock()
		return errors.New("agy waits for an approval: answer it before you add a message")
	}
	turn, before := a.sess.Turn.Seq(), a.livePrompt
	a.prompts++
	s := &steer{prompt: a.prompts, input: input, done: make(chan error, 1)}
	if a.steers == nil {
		a.steers = make(map[int]*steer)
	}
	a.steers[before] = s
	a.livePrompt = s.prompt
	sessionID := a.sessionID
	a.mu.Unlock()

	_, err = a.rpc.Send(ctx, "session/prompt", promptParams{SessionID: sessionID, Prompt: blocks},
		func(r jsonrpc.Reply, err error) { a.promptDone(turn, s.prompt, r, err) })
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
	if err := a.sess.Ready(); err != nil {
		return err
	}
	a.mu.Lock()
	turn, first, ok := a.sess.Turn.Interrupt()
	if !ok {
		a.mu.Unlock()
		return native.ErrNoActiveTurn
	}
	sessionID := a.sessionID
	a.mu.Unlock()
	err := a.rpc.Notify(ctx, "session/cancel", sessionIDParams{SessionID: sessionID})
	if errors.Is(err, native.ErrUnconfirmed) {
		a.log.Warn("Antigravity CLI didn't confirm the cancel; the turn ends by the deadline if Antigravity CLI doesn't end it", "error", err)
		err = nil
	}
	if err != nil {
		a.mu.Lock()
		a.sess.Turn.Unmark(turn, first)
		a.mu.Unlock()
		return err
	}
	a.sess.Post(func() {
		if a.sess.CurrentTurn(turn) {
			// ACP: the client answers the approvals still open as
			// cancelled once it sent session/cancel.
			a.cancelPermissions(true)
			a.sess.InterruptDeadline().Start()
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
	return a.sess.Wait()
}

// Close stops Antigravity CLI: it cancels a running turn, so the session
// doesn't end in a tool call without result, closes stdin, which ends
// Antigravity CLI, then sends SIGTERM and SIGKILL to the process group if it
// doesn't exit.
func (a *Adapter) Close() error {
	a.sess.Close()
	return nil
}

// cancelForClose, under the lock as Close finds a turn running, returns
// what cancels it: it returns a channel closed once the turn ended.
func (a *Adapter) cancelForClose() func(ctx context.Context) <-chan struct{} {
	ended := a.turnEnded
	sessionID := a.sessionID
	return func(ctx context.Context) <-chan struct{} {
		go func() {
			if a.rpc.Notify(ctx, "session/cancel", sessionIDParams{SessionID: sessionID}) == nil {
				a.sess.Post(func() { a.cancelPermissions(false) })
			}
		}()
		return ended
	}
}

// promptBlocks is the prompt of a message: its text, then its images.
func promptBlocks(input native.Input) ([]contentBlock, error) {
	images, err := agentio.ImageBlocks(input.Images, func(data, mediaType string) contentBlock {
		return contentBlock{Type: "image", Data: data, MimeType: mediaType}
	})
	if err != nil {
		return nil, err
	}
	return append([]contentBlock{{Type: "text", Text: input.Text}}, images...), nil
}

// decodeParams decodes the params of a message from Antigravity CLI. A field of
// another type is left out (see agentio.Decode); params that don't decode
// are counted as drift.
func decodeParams[T any](a *Adapter, method string, raw json.RawMessage) (T, bool) {
	var v T
	return v, a.drift.Decode(method, raw, &v) == nil
}
