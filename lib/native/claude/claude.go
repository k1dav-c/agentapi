package claude

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/drift"
	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agentio"
	"github.com/coder/agentapi/lib/native/procutil"
	"github.com/coder/agentapi/lib/provider"
)

// Config configures the adapter.
type Config struct {
	// Program is the Claude Code executable.
	Program string
	// Args are the user's arguments after the program.
	Args []string
	// CWD is the working directory; empty means the current one.
	CWD    string
	Logger *slog.Logger
	// Drift collects what the CLI sends that the adapter doesn't
	// understand, for the summary; nil collects nothing.
	Drift *drift.Collector
	// Env is the environment to start from; nil means os.Environ().
	Env []string
	// StartProcess starts the process; nil runs it with procutil.Start.
	StartProcess procutil.StartFunc
	// AuthStatus runs `claude auth status --json` before the session
	// starts and returns its stdout; nil runs it with procutil.Output.
	AuthStatus func(ctx context.Context, cmd procutil.Command) ([]byte, error)
	Clock      quartz.Clock
	// SnapshotInterval is the least time between two snapshots of a
	// streaming message; a change held back is sent when it is over. Zero
	// means 100ms.
	SnapshotInterval time.Duration
	// InterruptTimeout is how long to wait for Claude Code to end an
	// interrupted turn before ending it here. Zero means 10s.
	InterruptTimeout time.Duration
	// StopTimeout is how long Close waits for the process to exit after
	// closing its stdin before it sends SIGTERM, and again before SIGKILL,
	// and before that for a turn it interrupted to end. Zero means 3s, 2s,
	// and 3s for the turn.
	StopTimeout time.Duration
	// NewID generates session and message ids; nil uses random UUIDs.
	NewID func() string
	// ProviderProxy is where Claude Code calls a model provider; without
	// one it can't run on any.
	ProviderProxy native.ProviderProxy
	// HubLogin has the hub's login token, which Claude Code starts on when
	// it has no login of its own; nil has none.
	HubLogin *hublogin.Source
}

// NewFactory returns a factory for Claude Code adapters. It fails for
// arguments that conflict with the native transport.
func NewFactory(cfg Config) (native.Factory, error) {
	return newFactory(cfg, os.Getuid())
}

// newFactory is NewFactory for a process that runs as the user uid.
func newFactory(cfg Config, uid int) (native.Factory, error) {
	args, err := parseArgs(cfg.Args)
	if err != nil {
		return nil, err
	}
	if args.avoidRootBypass(buildEnv(cfg.Env), uid) {
		logger := cfg.Logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("Claude Code refuses to bypass permissions as root outside a sandbox, " +
			"so it starts in the default permission mode and asks before it runs tools. " +
			"Set IS_SANDBOX=1 if AgentAPI runs in a sandbox, or choose a mode with --permission-mode.")
	}
	return func(resume native.Resume) (native.Adapter, error) {
		var a *Adapter
		if resume.Fork && resume.Ref != "" {
			a = newForkAdapter(cfg, args, resume.Ref)
		} else {
			a = newAdapter(cfg, args, resume.Ref)
		}
		a.launchProvider(resume.Provider)
		a.account = resume.Account
		return a, nil
	}, nil
}

// newAdapter creates an adapter that starts a new session, or resumes
// resumeRef.
func newAdapter(cfg Config, args parsedArgs, resumeRef string) *Adapter {
	if cfg.Program == "" {
		cfg.Program = "claude"
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.StartProcess == nil {
		cfg.StartProcess = procutil.Start
	}
	if cfg.AuthStatus == nil {
		cfg.AuthStatus = runAuthStatus
	}
	if cfg.Clock == nil {
		cfg.Clock = quartz.NewReal()
	}
	if cfg.SnapshotInterval == 0 {
		cfg.SnapshotInterval = agentio.SnapshotInterval
	}
	if cfg.InterruptTimeout == 0 {
		cfg.InterruptTimeout = agentio.InterruptTimeout
	}
	if cfg.NewID == nil {
		cfg.NewID = newUUID
	}
	log := cfg.Logger.With("agent", "claude")
	a := &Adapter{
		cfg:         cfg,
		log:         log,
		drift:       agentio.NewDrift("Claude Code", "claude", log, cfg.Drift),
		args:        args,
		resumeRef:   resumeRef,
		parser:      newStreamParser(cfg.Clock, cfg.SnapshotInterval),
		reportedRef: resumeRef,
		writer:      agentio.NewWriter("claude"),
		interrupt:   agentio.NewInterruptDeadline(cfg.Clock, cfg.InterruptTimeout),
		requests:    make(map[string]*pendingRequest),
	}
	a.host = agentio.NewHost(agentio.HostConfig{
		Name:           "Claude Code",
		Logger:         log,
		Clock:          cfg.Clock,
		Start:          cfg.StartProcess,
		Writer:         a.writer,
		StdinGrace:     cfg.StopTimeout,
		TermGrace:      cfg.StopTimeout,
		InterruptGrace: cfg.StopTimeout,
	})
	a.parser.drift = a.drift
	if resumeRef == "" {
		a.sessionID = cfg.NewID()
	}
	return a
}

// newForkAdapter creates an adapter that opens a copy of the session
// resumeRef under a new session ID.
func newForkAdapter(cfg Config, args parsedArgs, resumeRef string) *Adapter {
	a := newAdapter(cfg, args, resumeRef)
	a.fork = true
	a.sessionID = a.cfg.NewID()
	return a
}

// Adapter is a native.Adapter for Claude Code.
type Adapter struct {
	cfg       Config
	args      parsedArgs
	resumeRef string
	// fork opens a copy of resumeRef's session under sessionID.
	fork bool
	// sessionID is the id passed with --session-id for a new session.
	sessionID string
	// account is the account Claude Code runs on, nil without accounts.
	account *native.AccountRun
	// hubLogin is the hub's login token the CLI runs on, or the one
	// Anthropic refused; nil on a login of its own. Start sets it.
	hubLogin *hublogin.Login

	// host runs the CLI and the read loop.
	host   *agentio.Host
	sink   native.Sink
	parser *streamParser
	log    *slog.Logger
	// drift counts what the CLI sends that the adapter doesn't read.
	drift *agentio.Drift
	// reportedRef is the session id last reported with SessionRef, at
	// first the session to resume. Read loop only.
	reportedRef string
	// interrupt runs from when the CLI accepted the interrupt of the
	// current turn. Read loop only.
	interrupt agentio.InterruptDeadline

	// writer writes frames to the CLI's stdin, once it started.
	writer *agentio.Writer
	// calls are the control requests waiting for the CLI's answer.
	calls  agentio.Calls[string, controlResult]
	titles agentio.TitleUpdates
	// topic tracks the current task on the read loop.
	topic native.TaskTopic

	mu      sync.Mutex
	started bool
	// turn is the current turn, if any.
	turn turnState
	// sessionStates: the CLI reports session_state_changed, so "idle" ends
	// a turn (otherwise every result does).
	sessionStates bool
	// prompt is the text of the turn sent last, until the CLI starts it.
	prompt     string
	controlSeq int
	requests   map[string]*pendingRequest
	// mode is Claude Code's permission mode, model the value of the model
	// option it runs and effort its reasoning effort; models are the
	// models it offers. See settings.go.
	mode   string
	model  string
	effort string
	models []claudeModel
	// provider is the provider Claude Code runs on, nil for its own; launch
	// is the one it started on. See provider.go.
	provider *provider.Provider
	launch   *native.ProviderRun
	// usage is the usage the CLI last reported (see usage.go). Read loop
	// only.
	usage agentstate.AgentUsage
	// identity is the subscription account the CLI runs on, nil without
	// one (account.go); set once it started.
	identity *agentstate.AccountIdentity
}

var (
	_ native.Adapter      = (*Adapter)(nil)
	_ native.Configurable = (*Adapter)(nil)
)

// errExited fails the control requests the CLI didn't answer before
// its output ended.
var errExited = errors.New("claude exited")

// turnPhase is where the current turn is.
type turnPhase int

const (
	// turnIdle: there is no turn.
	turnIdle turnPhase = iota
	// turnSent: a turn was sent, which the CLI hasn't started on yet.
	turnSent
	// turnRunning: the CLI works on a turn, reported with TurnStarted.
	// It can start one by itself (after a background task finished).
	turnRunning
)

// turnState is what the adapter knows of the current turn. endTurn
// clears it.
type turnState struct {
	phase turnPhase
	// ended is closed when the turn ends.
	ended chan struct{}
	// interrupted: the user interrupted it.
	interrupted bool
	// interruptAccepted: the CLI answered the interrupt.
	interruptAccepted bool
	// authFailed: the CLI reported a login failure in it.
	authFailed bool
	// result is its latest result.
	result *native.TurnResult
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// accountEnv is the environment that starts Claude Code on its account.
func (a *Adapter) accountEnv() []string {
	if a.account == nil {
		return nil
	}
	return a.account.Env
}

// Capabilities implements native.Adapter.
func (a *Adapter) Capabilities() agentstate.Capabilities {
	return agentstate.Capabilities{Steer: true, Interrupt: true, Resume: !a.args.noPersistence, Images: true, Settings: true}
}

// Start implements native.Adapter: it checks the login, starts the CLI and
// completes the initialize handshake. Without a login it returns a
// native.LoginRequiredError.
func (a *Adapter) Start(ctx context.Context, sink native.Sink) error {
	providerEnv, err := a.launchEnv()
	if err != nil {
		return err
	}
	cmd := procutil.Command{
		Program: a.cfg.Program,
		Args:    buildArgs(a.args, a.sessionID, a.resumeRef, a.fork),
		Env:     buildEnv(a.cfg.Env, append(a.accountEnv(), providerEnv...)...),
		Dir:     a.cfg.CWD,
		Logger:  a.log,
	}
	// The login check takes up to 10 s; the host doesn't start the CLI if
	// a restart closed the adapter meanwhile. On a provider, the proxy has
	// its key.
	if a.launch == nil {
		if err := a.signIn(ctx, &cmd); err != nil {
			return err
		}
	}
	a.mu.Lock()
	a.sink = sink
	a.mu.Unlock()
	// The arguments can hold secrets (inline --settings or --mcp-config).
	a.log.Info("Starting Claude Code", "program", cmd.Program, "resume", a.resumeRef != "")
	a.log.Debug("Claude Code command line", "args", cmd.Args)
	// The read loop is the only caller of the sink after Start.
	_, err = a.host.Launch(cmd, agentio.Loop{Line: a.handleLine, NextWake: a.nextWake, Wake: a.wake, Ended: a.outputClosed})
	if err != nil {
		return err
	}

	response, err := a.request(ctx, "initialize", map[string]any{"hooks": nil}, nil)
	if err != nil {
		// Timed out, or the CLI answered with an error, or exited: it can
		// exit cleanly after a fatal error (an unknown session to resume),
		// and its stderr says why.
		if !errors.Is(err, errExited) {
			err = fmt.Errorf("initialize claude: %w", err)
		}
		return a.host.StartError(err)
	}
	var info initializeInfo
	_ = a.drift.Decode("initialize response", response, &info)
	a.drift.SetVersion(info.Version)
	a.readSettings(ctx, info)
	a.log.Info("Claude Code is ready", "version", info.Version, "permission_mode", info.PermissionMode)

	identity := accountIdentity(info.Account, cmd.Env)
	if identity == nil {
		identity = native.HubLoginIdentity("claude", a.hubLogin)
	}
	a.mu.Lock()
	a.started = true
	a.identity = identity
	a.mu.Unlock()
	go a.readRateLimits()
	return nil
}

// userMessage builds a user frame. Images go before the text, as Claude
// Code expands slash commands only from the last text block.
func (a *Adapter) userMessage(input native.Input) (map[string]any, error) {
	var content any = input.Text
	if len(input.Images) > 0 {
		blocks := make([]map[string]any, 0, len(input.Images)+1)
		for _, image := range input.Images {
			data, err := image.Base64()
			if err != nil {
				return nil, err
			}
			blocks = append(blocks, map[string]any{
				"type": "image",
				"source": map[string]any{
					"type": "base64", "media_type": image.MediaType, "data": data,
				},
			})
		}
		blocks = append(blocks, map[string]any{"type": "text", "text": input.Text})
		content = blocks
	}
	return map[string]any{
		"type":               "user",
		"message":            map[string]any{"role": "user", "content": content},
		"parent_tool_use_id": nil,
		"session_id":         "",
		"uuid":               a.cfg.NewID(),
	}, nil
}

// StartTurn implements native.Adapter. The CLI takes the message right
// away; the turn starts when it reports running. A message whose write
// went out unconfirmed may yet reach the CLI, so its turn stays sent: the
// CLI's frames start and end it, and Interrupt can stop it.
func (a *Adapter) StartTurn(ctx context.Context, input native.Input) error {
	msg, err := a.userMessage(input)
	if err != nil {
		return err
	}
	a.mu.Lock()
	if !a.started {
		a.mu.Unlock()
		return native.ErrNotStarted
	}
	if a.turn.phase != turnIdle {
		a.mu.Unlock()
		return native.ErrTurnActive
	}
	a.beginTurnLocked(turnSent)
	a.turn.interrupted = false
	a.prompt = input.Text
	a.mu.Unlock()
	if err := a.write(ctx, msg); err != nil {
		if !errors.Is(err, native.ErrUnconfirmed) {
			a.mu.Lock()
			a.endTurnLocked()
			a.prompt = ""
			a.mu.Unlock()
		}
		return err
	}
	return nil
}

// requestTitle asks the CLI to title a new session after its first prompt,
// as the terminal UI does. The answer is reported from the read loop.
func (a *Adapter) requestTitle(prompt string, onTitle func(string)) {
	if runes := []rune(prompt); len(runes) > 2000 {
		prompt = string(runes[:2000])
	}
	onResponse := func(response json.RawMessage) {
		var r struct {
			Title string `json:"title"`
		}
		if json.Unmarshal(response, &r) == nil && r.Title != "" {
			onTitle(r.Title)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := a.request(ctx, "generate_session_title", map[string]any{"description": prompt, "persist": true}, onResponse); err != nil {
		a.log.Debug("Failed to ask Claude Code for a session title", "error", err)
	}
}

// renameSession asks the CLI to save the new title. The resulting
// session_title_changed frame updates the chat and the Hub.
func (a *Adapter) renameSession(title string) {
	a.titles.Send(func(ctx context.Context) {
		if _, err := a.request(ctx, "rename_session", map[string]any{"title": title, "source": "host"}, nil); err != nil {
			a.log.Debug("Failed to rename the Claude Code session", "error", err)
		}
	})
}

// Steer implements native.Adapter. Without a priority the CLI adds the
// message to the running turn at its next model call.
func (a *Adapter) Steer(ctx context.Context, input native.Input) error {
	msg, err := a.userMessage(input)
	if err != nil {
		return err
	}
	a.mu.Lock()
	busy := a.turn.phase != turnIdle
	a.mu.Unlock()
	if !busy {
		return native.ErrNoActiveTurn
	}
	return a.write(ctx, msg)
}

// Interrupt implements native.Adapter. The turn ends with the result the
// CLI sends after it stopped, or here if that doesn't come within
// Config.InterruptTimeout.
func (a *Adapter) Interrupt(ctx context.Context) error {
	a.mu.Lock()
	busy := a.turn.phase != turnIdle
	ended := a.turn.ended
	if busy {
		a.turn.interrupted = true
	}
	a.mu.Unlock()
	if !busy {
		return native.ErrNoActiveTurn
	}
	_, err := a.request(ctx, "interrupt", nil, func(json.RawMessage) { a.interruptAccepted(ended) })
	if err != nil {
		// Not interrupted, unless the CLI accepts it later: the turn ends
		// as it ends, its error included.
		a.mu.Lock()
		if a.turn.ended == ended && !a.turn.interruptAccepted {
			a.turn.interrupted = false
		}
		a.mu.Unlock()
	}
	return err
}

// interruptAccepted starts the wait for the end of the interrupted turn
// (see wake), the one that ends closes. It runs in the read loop, also for
// an answer that came after Interrupt stopped waiting.
func (a *Adapter) interruptAccepted(ended chan struct{}) {
	a.mu.Lock()
	// The turn may have ended before the answer came.
	same := ended != nil && a.turn.ended == ended
	if same {
		a.turn.interrupted = true
		a.turn.interruptAccepted = true
	}
	a.mu.Unlock()
	if same {
		a.interrupt.Start()
	}
}

// Respond implements native.Adapter.
func (a *Adapter) Respond(ctx context.Context, requestID string, response agentstate.Response) error {
	a.mu.Lock()
	p, ok := a.requests[requestID]
	if !ok || p.answer.Answering {
		a.mu.Unlock()
		return native.ErrRequestNotFound
	}
	answer, err := p.response(response)
	if err != nil {
		a.mu.Unlock()
		return err
	}
	p.answer.Begin()
	a.mu.Unlock()
	err = a.write(ctx, map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype": "success", "request_id": requestID, "response": answer,
		},
	})
	a.mu.Lock()
	defer a.mu.Unlock()
	// An answer the CLI didn't get leaves the request open; an unconfirmed
	// one may yet reach the CLI: the request takes no other until the CLI
	// cancels it or the turn ends.
	p.answer.Written(err)
	if err == nil && a.requests[requestID] == p {
		delete(a.requests, requestID)
	}
	return err
}

// Wait implements native.Adapter.
func (a *Adapter) Wait() error {
	return a.host.Wait()
}

// Close implements native.Adapter: a turn that runs is interrupted first
// (closing stdin mid-turn leaves the session with a tool call that has no
// result, which a resumed session goes on from); closing stdin lets the CLI
// finish and exit on its own; SIGTERM and SIGKILL follow if it doesn't.
func (a *Adapter) Close() error {
	a.host.Close(a.interruptForClose)
	return nil
}

// interruptForClose interrupts the running turn, if any, and returns the
// channel its end closes.
func (a *Adapter) interruptForClose(ctx context.Context) <-chan struct{} {
	a.mu.Lock()
	ended := a.turn.ended
	if ended != nil {
		a.turn.interrupted = true
	}
	a.mu.Unlock()
	if ended == nil {
		return nil
	}
	// Not waited for: a write the CLI doesn't read must not hold Close,
	// whose closing stdin makes it fail. Sent although the adapter is
	// closing, which refuses other requests.
	go func() {
		if _, _, err := a.issueControl(ctx, "interrupt", nil, func(json.RawMessage) { a.interruptAccepted(ended) }); err != nil {
			a.log.Debug("Failed to interrupt the turn before closing", "error", err)
		}
	}()
	return ended
}
