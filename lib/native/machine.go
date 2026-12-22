package native

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
)

// The agent's lifecycle is a state machine with one owner: stepLocked, which
// takes every lifecycle event under the conversation's lock, changes the
// phase and returns the effects the change needs (a launch, a timer, a
// lookup of the accounts). The effects run in goroutines of their own,
// without the lock, and post what they found as events carrying the
// attempt they belong to; an event of an attempt that is no longer the
// current one is dropped. The adapter is created inside a transition
// (evCreate), so a stale launch never creates one. Only this file changes
// the phase, the attempt and the adapter. See docs/specs/native-lifecycle.md.

// phase is where the agent's lifecycle is.
type phase uint8

const (
	// phaseNew: before Start.
	phaseNew phase = iota
	// phaseStarting: a launch of the current attempt is under way; the
	// adapter is set once it was created.
	phaseStarting
	// phaseRunning: the adapter accepts turns.
	phaseRunning
	// phaseWaitingLogin: a start found no login; a timer starts the
	// attempt after LoginRetryInterval, or RetryLogin at once.
	phaseWaitingLogin
	// phaseRestartDelay: the agent exited or failed to start; a timer
	// starts the attempt after the next restart delay.
	phaseRestartDelay
	// phaseReplacing: the server began a replacement and retired the
	// agent; Replacement.Start launches the attempt.
	phaseReplacing
	// phaseFailed: no agent runs until a replacement.
	phaseFailed
	// phaseClosed: Close ran; every event is dropped.
	phaseClosed
)

func (p phase) String() string {
	switch p {
	case phaseNew:
		return "new"
	case phaseStarting:
		return "starting"
	case phaseRunning:
		return "running"
	case phaseWaitingLogin:
		return "waitingLogin"
	case phaseRestartDelay:
		return "restartDelay"
	case phaseReplacing:
		return "replacing"
	case phaseFailed:
		return "failed"
	case phaseClosed:
		return "closed"
	}
	return fmt.Sprintf("phase(%d)", uint8(p))
}

// waiting reports whether a timer starts the next attempt.
func (p phase) waiting() bool { return p == phaseWaitingLogin || p == phaseRestartDelay }

// lifecycle is the state of the agent's lifecycle. The conversation's mu
// guards it; only the transitions in this file change it.
type lifecycle struct {
	phase phase
	// attempt names the agent the conversation is on now: the adapter
	// that runs, or the start under way or scheduled. It grows whenever
	// an agent is gone or retired; sinks, turns, timers and launch steps
	// carry the attempt they belong to.
	attempt int
	// retry (starting): a failed start is made again after the next
	// restart delay, rather than failing the replacement a caller waits
	// for.
	retry bool
	// loginCheck (waitingLogin, and starting from it): a start checks
	// whether the user logged in, so what it reports again was shown.
	loginCheck bool
	// resume (starting, waiting phases): the session the attempt opens.
	resume Resume
	// wake (waiting phases): closing it ends the timer's wait.
	wake chan struct{}
	// restarts counts the starts after exits since an agent last ran
	// restartReset.
	restarts int
	// effects counts the launches and account lookups that run.
	effects int
}

// stepHook, if set (by tests), sees every transition: the event, and the
// phase before and after.
var stepHook atomic.Pointer[func(c *Conversation, ev lifeEvent, from, to phase)]

// running reports whether an agent accepts turns.
func (c *Conversation) runningLocked() bool { return c.life.phase == phaseRunning }

// lifeEvent is an event of the lifecycle (see stepLocked).
type lifeEvent interface{ lifeEvent() }

type (
	// evStart: Conversation.Start.
	evStart struct{ ctx context.Context }
	// evLaunch: Replacement.Start, the second step of a server's
	// replacement, once the old agent is closed.
	evLaunch struct {
		r    *Replacement
		done chan<- error
	}
	// evCreate: a launch linked its account's directory; the transition
	// creates the adapter.
	evCreate struct {
		attempt int
		resume  Resume
		account *AccountRun
	}
	// evStartFailed: the adapter of a launch failed to start (stopping:
	// AgentAPI stops), or Factory failed.
	evStartFailed struct {
		attempt  int
		err      error
		stopping bool
	}
	// evStarted: the adapter of a launch started and took the chosen
	// settings.
	evStarted struct {
		attempt  int
		adapter  Adapter
		caps     agentstate.Capabilities
		settings agentstate.Settings
		run      *ProviderRun
		prompt   Input
	}
	// evExited: an adapter that started exited.
	evExited struct {
		attempt   int
		startedAt time.Time
		err       error
	}
	// evTimer: the timer of a wait fired.
	evTimer struct{ attempt int }
	// evReplace: the server begins a replacement (Begin*); the agent is
	// retired, and Replacement.Start launches the next.
	evReplace struct {
		reason ReplaceReason
		resume Resume
	}
	// evAbandon: whatever was to start r's agent failed first.
	evAbandon struct{ r *Replacement }
	// evClose: Conversation.Close.
	evClose struct{}
	// evRetryLogin: RetryLogin, the user says they logged in.
	evRetryLogin struct{}
	// evRecover: a turn or compaction ended, or a relaunch was refused,
	// with the provider a failed switch left unknown.
	evRecover struct{}
	// evAccounts: the accounts, listed after the limit stop stop ended a
	// turn of attempt on the account from.
	evAccounts struct {
		attempt int
		stop    *agentstate.LimitStop
		from    string
		list    []accounts.Account
	}
)

func (evStart) lifeEvent()       {}
func (evLaunch) lifeEvent()      {}
func (evCreate) lifeEvent()      {}
func (evStartFailed) lifeEvent() {}
func (evStarted) lifeEvent()     {}
func (evExited) lifeEvent()      {}
func (evTimer) lifeEvent()       {}
func (evReplace) lifeEvent()     {}
func (evAbandon) lifeEvent()     {}
func (evClose) lifeEvent()       {}
func (evRetryLogin) lifeEvent()  {}
func (evRecover) lifeEvent()     {}
func (evAccounts) lifeEvent()    {}

// effect is what a transition has done without the lock (see stepLocked).
type effect interface{ effect() }

type (
	// fxLaunch launches the agent of attempt, which opens the session
	// resume says, on the account named account: it closes old first (the
	// agent an automatic replacement retired), and sends the launch's
	// result to done, if set.
	fxLaunch struct {
		attempt int
		resume  Resume
		account string
		old     Adapter
		done    chan<- error
	}
	// fxTimer posts evTimer for attempt after delay, or once wake closes.
	fxTimer struct {
		attempt int
		delay   time.Duration
		tag     string
		wake    <-chan struct{}
	}
	// fxAccounts lists the accounts (it reads files) and posts evAccounts.
	fxAccounts struct {
		attempt int
		stop    *agentstate.LimitStop
		from    string
	}
)

func (fxLaunch) effect()   {}
func (fxTimer) effect()    {}
func (fxAccounts) effect() {}

// stepOut is what a transition returns to the one that posted its event.
type stepOut struct {
	fx []effect
	// adapter: evCreate created it; evClose retired it, for the caller
	// to close.
	adapter Adapter
	// replacement: evReplace began it.
	replacement *Replacement
	// run: the provider evCreate's adapter runs on.
	run *ProviderRun
	// err: why the event failed (a failed start's error).
	err error
	// turn: evStarted began the initial prompt's turn.
	turn *pendingTurn
	// taken: the event was the current attempt's (evExited).
	taken bool
}

// stepLocked takes ev, changes the lifecycle and starts the effects of the
// change, each in a goroutine of its own. c.mu is held.
func (c *Conversation) stepLocked(ev lifeEvent) stepOut {
	from := c.life.phase
	out := c.transitionLocked(ev)
	if hook := stepHook.Load(); hook != nil {
		(*hook)(c, ev, from, c.life.phase)
	}
	for _, fx := range out.fx {
		c.spawnLocked(fx)
	}
	out.fx = nil
	return out
}

// step is stepLocked with the lock taken.
func (c *Conversation) step(ev lifeEvent) stepOut {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stepLocked(ev)
}

// transitionLocked is the transition function: it changes the lifecycle
// for ev and returns the effects without starting them.
func (c *Conversation) transitionLocked(ev lifeEvent) stepOut {
	var out stepOut
	switch ev := ev.(type) {
	case evStart:
		c.onStartLocked(ev, &out)
	case evLaunch:
		c.onLaunchLocked(ev, &out)
	case evCreate:
		c.onCreateLocked(ev, &out)
	case evStartFailed:
		c.onStartFailedLocked(ev, &out)
	case evStarted:
		c.onStartedLocked(ev, &out)
	case evExited:
		c.onExitedLocked(ev, &out)
	case evTimer:
		c.onTimerLocked(ev, &out)
	case evReplace:
		c.onReplaceLocked(ev, &out)
	case evAbandon:
		c.onAbandonLocked(ev)
	case evClose:
		c.onCloseLocked(&out)
	case evRetryLogin:
		c.onRetryLoginLocked(&out)
	case evRecover:
		c.onRecoverLocked(&out)
	case evAccounts:
		c.onAccountsLocked(ev, &out)
	}
	return out
}

// spawnLocked starts fx in a goroutine, in the conversation's context.
func (c *Conversation) spawnLocked(fx effect) {
	ctx := c.ctx
	switch fx := fx.(type) {
	case fxLaunch:
		c.life.effects++
		go func() {
			defer c.effectDone()
			c.runLaunch(ctx, fx)
		}()
	case fxTimer:
		go c.runTimer(ctx, fx)
	case fxAccounts:
		c.life.effects++
		go func() {
			defer c.effectDone()
			c.runAccounts(fx)
		}()
	}
}

// effectDone records that a launch or an account lookup ended.
func (c *Conversation) effectDone() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.life.effects--
}

// current reports whether attempt is the one the conversation is on.
func (c *Conversation) currentLocked(attempt int) bool { return attempt == c.life.attempt }

func (c *Conversation) onStartLocked(ev evStart, out *stepOut) {
	if c.life.phase != phaseNew {
		return
	}
	c.ctx = ev.ctx
	c.cfg.Emitter.EmitStatus(conv.StatusInitializing)
	c.startingLocked(c.resumeLocked(), true, nil, nil, out)
}

// startingLocked enters starting for the current attempt, which opens the
// session resume says: a failed start is made again with retry. old is the
// retired agent the launch closes first; done gets the launch's result.
func (c *Conversation) startingLocked(resume Resume, retry bool, old Adapter, done chan<- error, out *stepOut) {
	c.life.loginCheck = c.life.phase == phaseWaitingLogin
	c.life.phase = phaseStarting
	c.life.retry = retry
	c.life.resume = resume
	c.life.wake = nil
	c.sup.launchingLocked()
	out.fx = append(out.fx, fxLaunch{attempt: c.life.attempt, resume: resume, account: c.chosen.Account, old: old, done: done})
}

func (c *Conversation) onLaunchLocked(ev evLaunch, out *stepOut) {
	r := ev.r
	if c.life.phase != phaseReplacing || !c.currentLocked(r.attempt) {
		// Another replacement or Close took its place: nothing starts.
		ev.done <- nil
		return
	}
	// From now on the start ends the replacement (see abandon).
	r.rec.launched = true
	c.cfg.Emitter.EmitStatus(conv.StatusInitializing)
	c.startingLocked(r.resume, false, nil, ev.done, out)
}

func (c *Conversation) onCreateLocked(ev evCreate, out *stepOut) {
	if c.life.phase != phaseStarting || !c.currentLocked(ev.attempt) {
		// The attempt was replaced, or closed, while it linked the
		// account: no adapter is created for it.
		return
	}
	resume := ev.resume
	resume.Provider = c.launchProviderLocked()
	resume.Account = ev.account
	adapter, err := c.cfg.Factory(resume)
	if err != nil {
		out.err = fmt.Errorf("create adapter: %w", err)
		c.downLocked()
		c.startFailedLocked(out.err, out)
		return
	}
	c.adapter = adapter
	if resume.Account != nil {
		// It runs on the account, or waits for its login.
		c.onAccountLocked(resume.Account.Name)
	}
	out.adapter, out.run = adapter, resume.Provider
}

func (c *Conversation) onStartFailedLocked(ev evStartFailed, out *stepOut) {
	if c.life.phase != phaseStarting || !c.currentLocked(ev.attempt) || ev.stopping {
		// A replacement or Close stopped the adapter while it started, or
		// AgentAPI stops.
		c.cfg.Logger.Debug("The agent stopped while it started", "error", ev.err)
		return
	}
	var login *LoginRequiredError
	if errors.As(ev.err, &login) {
		c.awaitLoginLocked(withLocalAccount(login.Login), out)
		return
	}
	out.err = ev.err
	c.downLocked()
	c.startFailedLocked(ev.err, out)
}

func (c *Conversation) onStartedLocked(ev evStarted, out *stepOut) {
	if c.life.phase != phaseStarting || !c.currentLocked(ev.attempt) {
		return
	}
	c.startedOnLocked(ev.adapter, ev.run)
	c.life.phase = phaseRunning
	c.markStartedLocked(ev.caps, ev.settings)
	// The prompt's turn begins before the lock is released, so no other
	// message can start a turn first.
	out.turn = c.beginInitialPromptLocked(ev.prompt)
	c.cfg.Emitter.EmitStatus(c.statusLocked())
}

func (c *Conversation) onExitedLocked(ev evExited, out *stepOut) {
	if (c.life.phase != phaseRunning && c.life.phase != phaseStarting) || !c.currentLocked(ev.attempt) {
		// The exit of a replaced adapter is expected.
		return
	}
	out.taken = true
	if c.cfg.Clock.Since(ev.startedAt) >= restartReset {
		c.life.restarts = 0
	}
	c.downLocked()
	if c.login != nil {
		c.cfg.Logger.Warn("The agent exited after it lost its login; waiting for the login", "error", ev.err)
		c.cfg.Emitter.EmitStatus(conv.StatusInitializing)
		c.waitLocked(phaseWaitingLogin, c.resumeLocked(), c.cfg.LoginRetryInterval, "loginRetry", out)
		return
	}
	what := "The agent exited."
	if ev.err != nil {
		what = sentence(fmt.Sprintf("The agent exited: %v", ev.err))
	}
	c.startAgainLocked(what, ev.err, out)
}

func (c *Conversation) onTimerLocked(ev evTimer, out *stepOut) {
	if !c.life.phase.waiting() || !c.currentLocked(ev.attempt) {
		// The wait ended otherwise: a replacement, Close, RetryLogin.
		return
	}
	c.cfg.Emitter.EmitStatus(conv.StatusInitializing)
	c.startingLocked(c.life.resume, true, nil, nil, out)
}

// startFailedLocked handles the failed start of the current attempt, whose
// agent is down: a start the conversation made by itself (retry) is made
// again after the next restart delay; one a caller waits for
// (Replacement.Start) leaves no agent running.
func (c *Conversation) startFailedLocked(err error, out *stepOut) {
	c.cfg.Logger.Error("Failed to start the agent", "error", err)
	what := fmt.Sprintf("Failed to start the agent: %v", err)
	if c.life.retry {
		c.startAgainLocked(sentence(what), err, out)
		return
	}
	c.life.phase = phaseFailed
	c.cfg.Emitter.EmitError(what, conv.ErrorLevelError)
	c.cfg.Observer.AgentExited(AgentExit{Err: err})
	c.sup.endLocked(ReplacementFailed)
}

// startAgainLocked starts the agent again after the next restart delay, on
// its session, and reports it; what says what happened to it. Once the
// delays are used up it gives up: no agent runs until a replacement.
func (c *Conversation) startAgainLocked(what string, err error, out *stepOut) {
	// One replacement, from the exit until an agent runs again or the
	// conversation gives up, however many starts it takes.
	if _, beginErr := c.sup.beginLocked(ReasonExit); beginErr != nil {
		// AgentAPI stops.
		c.life.phase = phaseFailed
		return
	}
	delays := c.cfg.RestartDelays
	// A start that fails now isn't a check for a login.
	c.life.loginCheck = false
	if c.life.restarts >= len(delays) {
		c.life.phase = phaseFailed
		c.cfg.Logger.Error("The agent is gone; not starting it again", "error", err, "attempts", c.life.restarts)
		c.cfg.Emitter.EmitError(what+" "+gaveUpText(c.life.restarts), conv.ErrorLevelError)
		// Nothing waits for a login now.
		c.clearLoginLocked()
		c.cfg.Observer.AgentExited(AgentExit{Err: err})
		c.sup.endLocked(ReplacementFailed)
		return
	}
	delay := delays[c.life.restarts]
	c.life.restarts++
	resume := c.restartResumeLocked()
	var how string
	switch {
	case resume.Ref != "":
		how = " on its session"
	case c.ran:
		how = " in a new session"
	}
	c.cfg.Logger.Warn("Starting the agent again", "error", err, "in", delay, "attempt", c.life.restarts, "of", len(delays))
	c.cfg.Emitter.EmitError(fmt.Sprintf("%s AgentAPI starts it again%s in %s (attempt %d of %d).", what, how, delay, c.life.restarts, len(delays)), conv.ErrorLevelError)
	c.cfg.Observer.AgentExited(AgentExit{Err: err, Attempt: c.life.restarts, Attempts: len(delays), Delay: delay})
	c.waitLocked(phaseRestartDelay, resume, delay, "restart", out)
}

// awaitLoginLocked records that the agent of the current attempt, whose
// start found no login, waits for it, and starts it again after
// LoginRetryInterval, or sooner on RetryLogin.
func (c *Conversation) awaitLoginLocked(login agentstate.LoginRequired, out *stepOut) {
	resume := c.life.resume
	// The adapter that found no login is closed; the next start is an
	// attempt of its own, so the closed one can't change the state.
	c.life.attempt++
	c.adapter = nil
	// The new agent is up, as far as a replacement goes: it waits for the
	// user, not for AgentAPI.
	c.sup.endLocked(ReplacementDone)
	if c.setLoginLocked(login) {
		c.cfg.Logger.Warn("The agent needs a login", "agent", login.Agent, "command", login.Command)
		c.cfg.Emitter.EmitError(loginErrorText(login), conv.ErrorLevelWarning)
	}
	c.waitLocked(phaseWaitingLogin, resume, c.cfg.LoginRetryInterval, "loginRetry", out)
}

// waitLocked enters the waiting phase ph: a timer named tag starts the
// current attempt, which opens the session resume says, after delay.
func (c *Conversation) waitLocked(ph phase, resume Resume, delay time.Duration, tag string, out *stepOut) {
	c.life.phase = ph
	c.life.loginCheck = ph == phaseWaitingLogin
	c.life.resume = resume
	c.life.wake = make(chan struct{})
	out.fx = append(out.fx, fxTimer{attempt: c.life.attempt, delay: delay, tag: tag, wake: c.life.wake})
}

// endWaitLocked ends the timer's wait, if one runs: its event is dropped.
func (c *Conversation) endWaitLocked() {
	if c.life.wake != nil {
		close(c.life.wake)
		c.life.wake = nil
	}
}

// runTimer is the effect fxTimer.
func (c *Conversation) runTimer(ctx context.Context, fx fxTimer) {
	timer := c.cfg.Clock.NewTimer(fx.delay, "Conversation", fx.tag)
	defer timer.Stop("Conversation", fx.tag)
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	case <-fx.wake:
	}
	c.step(evTimer{attempt: fx.attempt})
}

// runLaunch is the effect fxLaunch.
func (c *Conversation) runLaunch(ctx context.Context, fx fxLaunch) {
	err := c.launch(ctx, fx)
	if fx.done != nil {
		fx.done <- err
	}
}

// launch starts the agent of fx.attempt, posting each step's result. It
// returns nil once the agent accepts turns, when it waits for a login, and
// when it was replaced or closed meanwhile; else why it failed to start.
func (c *Conversation) launch(ctx context.Context, fx fxLaunch) error {
	if fx.old != nil {
		// Closed first: the new agent opens the same session.
		_ = fx.old.Close()
	}
	// Outside the lock, as launchAccount: they read the accounts' files.
	if err := c.duplicateLogin(fx.account); err != nil {
		return c.step(evStartFailed{attempt: fx.attempt, err: err}).err
	}
	account := c.launchAccount(fx.account)
	out := c.step(evCreate{attempt: fx.attempt, resume: fx.resume, account: account})
	adapter := out.adapter
	if adapter == nil {
		return out.err
	}
	startCtx, cancel := context.WithTimeout(ctx, c.cfg.StartTimeout)
	defer cancel()
	if err := adapter.Start(startCtx, &sink{c: c, attempt: fx.attempt}); err != nil {
		_ = adapter.Close()
		return c.step(evStartFailed{attempt: fx.attempt, err: err, stopping: ctx.Err() != nil}).err
	}
	// Adapters know what they support once they started.
	caps := adapter.Capabilities()
	startedAt := c.cfg.Clock.Now()
	go func() {
		err := adapter.Wait()
		if c.step(evExited{attempt: fx.attempt, startedAt: startedAt, err: err}).taken {
			// Gone already; closing lets go of what the adapter still
			// holds. A replaced one was closed by what replaced it.
			_ = adapter.Close()
		}
	}()
	settings := c.applyChosen(ctx, fx.attempt, adapter, caps, out.run)
	var prompt Input
	if c.cfg.InitialPrompt != "" {
		// Before the lock: it looks for the files the prompt names.
		prompt = InputFromText(c.cfg.InitialPrompt)
	}
	out = c.step(evStarted{attempt: fx.attempt, adapter: adapter, caps: caps, settings: settings, run: out.run, prompt: prompt})
	if out.turn != nil {
		c.sendInitialPrompt(ctx, *out.turn)
	}
	return nil
}

func (c *Conversation) onReplaceLocked(ev evReplace, out *stepOut) {
	rec, err := c.sup.beginLocked(ev.reason)
	if err != nil {
		out.err = err
		return
	}
	old := c.retireLocked()
	c.life.restarts = 0
	c.life.phase = phaseReplacing
	c.life.resume = ev.resume
	out.replacement = &Replacement{c: c, rec: rec, attempt: c.life.attempt, resume: ev.resume, old: old}
}

// onAbandonLocked ends ev.r as failed if it is still under way and the
// start of its agent never began.
func (c *Conversation) onAbandonLocked(ev evAbandon) {
	r := ev.r
	if c.sup.active != r.rec || r.rec.launched {
		return
	}
	if c.life.phase == phaseReplacing && c.currentLocked(r.attempt) {
		c.life.phase = phaseFailed
	}
	c.sup.endLocked(ReplacementFailed)
}

func (c *Conversation) onCloseLocked(out *stepOut) {
	c.sup.stopLocked()
	out.adapter = c.retireLocked()
	c.life.phase = phaseClosed
}

func (c *Conversation) onRetryLoginLocked(out *stepOut) {
	switch {
	case c.login == nil:
		out.err = ErrNoLoginRequired
	case c.life.phase.waiting():
		// The wait ends now: its timer's event is dropped.
		c.endWaitLocked()
		c.onTimerLocked(evTimer{attempt: c.life.attempt}, out)
	case c.runningLocked():
		// The agent lost its login while it ran: a new one resumes the
		// session.
		out.err = c.autoReplaceLocked(ReasonLogin, c.resumeLocked(), nil, out)
	}
	// Otherwise a start is under way, which is the check, or no agent
	// runs until a replacement.
}

// onRecoverLocked replaces an agent whose provider/model a failed switch
// left unknown with one on c.chosen, the last known configuration, in the
// same session, once no turn runs or compaction is under way. It is what
// recovers when the server can't relaunch the agent itself.
func (c *Conversation) onRecoverLocked(out *stepOut) {
	if !c.prov.unsafe || !c.runningLocked() || c.adapter == nil || c.turnActive || c.compacting {
		return
	}
	c.cfg.Logger.Warn("Starting the agent again on its previous provider after a failed switch", "provider", c.chosen.Provider)
	c.cfg.Emitter.EmitError("The provider switch failed; AgentAPI starts the agent again on its previous provider and model.", conv.ErrorLevelWarning)
	// AgentAPI may stop: then nothing starts.
	_ = c.autoReplaceLocked(ReasonRecovery, c.resumeLocked(), nil, out)
}

// onAccountsLocked switches the agent, whose turn the limit stop ev.stop
// ended on the account ev.from, to the next account that is signed in and
// not limited, on the same session, and schedules the continuation of the
// turn for now. Without such an account, or once anything changed
// meanwhile (a turn started, the stop was dismissed, the agent was
// replaced), it does nothing: the limit stop stays as it is.
func (c *Conversation) onAccountsLocked(ev evAccounts, out *stepOut) {
	if !c.currentLocked(ev.attempt) || !c.runningLocked() || c.hold.limit != ev.stop || c.turnActive {
		return
	}
	next, ok := c.nextAccountLocked(ev.list, ev.from)
	if !ok {
		c.cfg.Logger.Info("A usage limit stopped the turn; no other account is signed in and free", "account", ev.from)
		c.warnSameLoginLocked(ev.list, ev.from)
		return
	}
	resume := c.restartResumeLocked()
	// AgentAPI may stop: then nothing starts.
	_ = c.autoReplaceLocked(ReasonAccountLimit, resume, func() {
		c.switchedForLimitLocked(ev.list, ev.stop, ev.from, next, resume)
	}, out)
}

// runAccounts is the effect fxAccounts.
func (c *Conversation) runAccounts(fx fxAccounts) {
	list, err := c.cfg.Accounts.List()
	if err != nil {
		c.cfg.Logger.Warn("Failed to list the accounts to switch to", "error", err)
		return
	}
	c.step(evAccounts{attempt: fx.attempt, stop: fx.stop, from: fx.from, list: list})
}

// autoReplaceLocked replaces the running agent by itself, for reason (one
// of the automatic ones), with one that opens the session resume says: the
// launch closes the old agent first. prepare, if set, runs once the agent
// is retired, before the launch reads what it starts on. It returns the
// supervisor's refusal (AgentAPI stops).
func (c *Conversation) autoReplaceLocked(reason ReplaceReason, resume Resume, prepare func(), out *stepOut) error {
	rec, err := c.sup.beginLocked(reason)
	if err != nil {
		return err
	}
	old := c.retireLocked()
	c.life.restarts = 0
	if prepare != nil {
		prepare()
	}
	rec.launched = true
	c.cfg.Emitter.EmitStatus(conv.StatusInitializing)
	c.startingLocked(resume, true, old, nil, out)
	return nil
}

// retireLocked stops using the current adapter and returns it for the
// caller to close once it unlocked. The adapter's events are ignored from
// now on, its requests can't be answered any more, and a wait to start the
// agent again (for a login, after an exit) ends. The caller sets the phase.
func (c *Conversation) retireLocked() Adapter {
	old := c.adapter
	c.life.loginCheck = false
	c.startErrors = nil
	c.endWaitLocked()
	c.downLocked()
	return old
}

// downLocked records that the agent is gone, as it exited, failed to start
// or was retired: no turn runs, and its requests expire. The next agent is
// an attempt of its own, so the old one's events are ignored. The caller
// sets the phase.
func (c *Conversation) downLocked() {
	c.life.attempt++
	c.adapter = nil
	c.turnActive = false
	c.unconfirmedTurn = false
	// The turn that ran, a continuation or not, is gone with its agent.
	c.continues = hold{}
	c.compacting = false
	c.expireRequestsLocked(true)
	c.messages.forgetRich()
}
