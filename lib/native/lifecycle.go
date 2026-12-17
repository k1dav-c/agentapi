package native

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/provider"
)

// Start launches the agent in the background. Status reports initializing
// until the agent accepts turns.
func (c *Conversation) Start(ctx context.Context) {
	c.step(evStart{ctx: ctx})
}

// markStartedLocked records that the agent started, with caps and
// settings: it accepts turns, and no start waits for a login any more.
func (c *Conversation) markStartedLocked(caps agentstate.Capabilities, settings agentstate.Settings) {
	c.ran = true
	c.prov.unsafe = false
	c.caps = caps
	c.settings = c.withProviderLocked(settings)
	c.life.loginCheck = false
	c.startErrors = nil
	c.login = nil
	// One report for all of it, before the agent counts as started.
	c.stateChangedLocked()
	c.cfg.Observer.Started()
	c.reportProviderLocked()
	c.sup.endLocked(ReplacementDone)
}

// beginInitialPromptLocked begins the turn of the initial prompt, read as
// prompt, unless there is none or it was sent already. It returns the turn
// to send, or nil.
func (c *Conversation) beginInitialPromptLocked(prompt Input) *pendingTurn {
	if c.cfg.InitialPrompt == "" || c.promptSent {
		return nil
	}
	c.promptSent = true
	t, err := c.beginTurnLocked(prompt, hold{})
	if err != nil {
		c.cfg.Emitter.EmitError(fmt.Sprintf("Failed to send the initial prompt: %v", err), conv.ErrorLevelError)
		return nil
	}
	if c.cfg.InitialPromptSent != nil {
		c.cfg.InitialPromptSent()
	}
	return &t
}

// sendInitialPrompt sends the initial prompt's turn.
func (c *Conversation) sendInitialPrompt(ctx context.Context, turn pendingTurn) {
	sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	if err := c.deliverTurn(sendCtx, turn); err != nil {
		c.cfg.Emitter.EmitError(fmt.Sprintf("Failed to send the initial prompt: %v", err), conv.ErrorLevelError)
	}
}

// applyChosen gives the new adapter of generation gen, started on run, the
// settings chosen for the session, and returns its settings. A setting it can't take is
// reported and left to the agent.
func (c *Conversation) applyChosen(ctx context.Context, gen int, adapter Adapter, caps agentstate.Capabilities, run *ProviderRun) agentstate.Settings {
	configurable, ok := adapter.(Configurable)
	if !ok || !caps.Settings {
		return agentstate.Settings{}
	}
	c.mu.Lock()
	chosen := c.chosen
	c.mu.Unlock()
	if p := chosen.Provider; p != "" && p != provider.Default && (run == nil || run.Provider.ID != p) {
		// The agent started on its own provider while the chosen one isn't
		// known: the model chosen is that provider's.
		chosen.Model = ""
	}
	current := configurable.Settings()
	// One at a time, so that one failure doesn't stop the others; the
	// model goes first, as the effort depends on it.
	for _, change := range []agentstate.Settings{
		{Model: chosen.Model},
		{Effort: chosen.Effort},
		{PermissionMode: chosen.PermissionMode},
	} {
		if change.IsZero() || current.Merge(change) == current {
			continue
		}
		applyCtx, cancel := context.WithTimeout(ctx, sendTimeout)
		err := configurable.ApplySettings(applyCtx, change)
		cancel()
		if err != nil && !c.current(gen) {
			// Restart or Close stopped the adapter meanwhile.
			break
		}
		if err != nil {
			c.cfg.Logger.Warn("Failed to restore a setting of the session", "setting", change, "error", err)
			c.cfg.Emitter.EmitError(fmt.Sprintf("The agent didn't take the session's %s: %v", settingName(change), err), conv.ErrorLevelWarning)
		}
	}
	return configurable.Settings()
}

// settingName names the setting that is set in s.
func settingName(s agentstate.Settings) string {
	switch {
	case s.PermissionMode != "":
		return fmt.Sprintf("permission mode %s", s.PermissionMode)
	case s.Model != "":
		return fmt.Sprintf("model %s", s.Model)
	default:
		return fmt.Sprintf("reasoning effort %s", s.Effort)
	}
}

// current reports whether attempt is the one the conversation is on.
func (c *Conversation) current(attempt int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.currentLocked(attempt)
}

// AgentExit is an agent that exited on its own or failed to start, and
// what the conversation does about it.
type AgentExit struct {
	// Err is why: the exit's error (nil for a clean exit), or the start's.
	Err error
	// Attempt is the start the conversation makes after Delay, from 1 to
	// Attempts; 0 once it gave up: no agent runs until a restart (Restart,
	// Switch).
	Attempt  int
	Attempts int
	Delay    time.Duration
}

// sentence ends s with a full stop, unless it ends with one already.
func sentence(s string) string {
	if strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") {
		return s
	}
	return s + "."
}

// downLocked records that the agent is gone, as it exited or failed to
// start: no turn runs, and its requests expire. The next agent gets a
// generation of its own, so the old one's events are ignored.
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

// gaveUpText says that AgentAPI stopped starting the agent after attempts.
func gaveUpText(attempts int) string {
	if attempts == 0 {
		return "Restart the agent to go on."
	}
	return fmt.Sprintf("AgentAPI gave up after %d attempts to start it again; restart the agent to go on.", attempts)
}

// restartResumeLocked is the session the agent opens when it is started
// again after an exit: its own, unless the last agent couldn't resume it.
func (c *Conversation) restartResumeLocked() Resume {
	if !c.ran || c.caps.Resume {
		return c.resumeLocked()
	}
	return Resume{}
}

// Replacement replaces the conversation's agent with a new one, in two
// steps, so that a caller can make the change at once and wait for the new
// agent without holding up anything else. The first step (BeginRestart,
// BeginSwitch) retires the agent: from then on its events are ignored, its
// requests can't be answered and no turn starts. Start, the second, closes
// the retired agent and starts the new one. A Replacement must be started,
// or the retired agent stays open. The supervisor counts it as one
// replacement (rec), from its first step until the new agent runs or fails.
type Replacement struct {
	c       *Conversation
	rec     *replacementRecord
	attempt int
	resume  Resume
	old     Adapter
	once    sync.Once
}

// replaceLocked begins a replacement for reason with the supervisor, which
// may refuse it (Supervisor.Refused), and retires the agent for one that
// opens the session resume says. The new agent's exits count from the
// first restart delay.
func (c *Conversation) replaceLocked(resume Resume, reason ReplaceReason) (*Replacement, error) {
	rec, err := c.sup.beginLocked(reason)
	if err != nil {
		return nil, err
	}
	old := c.retireAdapterLocked()
	c.life.restarts = 0
	c.life.phase = phaseReplacing
	return &Replacement{c: c, rec: rec, attempt: c.life.attempt, resume: resume, old: old}, nil
}

// CloseOld closes the agent that was retired, once. Start closes it too;
// calling CloseOld first stops the old agent before something that waits
// for it (an update of the agent's CLI).
func (r *Replacement) CloseOld() {
	r.once.Do(func() {
		if r.old != nil {
			_ = r.old.Close()
		}
	})
}

// Start closes the retired agent and starts the new one, whose status is
// initializing until it accepts turns. It returns once the new agent
// accepts turns or waits for a login, or with the error it failed to start
// with, which the Observer gets too (AgentExited): the conversation
// doesn't start it again by itself. If ctx ends first, Start returns
// ctx.Err() and the agent goes on starting in the background. A
// conversation that was closed or replaced again meanwhile starts nothing,
// and Start returns ErrStopping or ErrSuperseded.
func (r *Replacement) Start(ctx context.Context) error {
	r.CloseOld()
	done := make(chan error, 1)
	r.c.step(evLaunch{r: r, done: done})
	select {
	case err := <-done:
		if err != nil {
			return err
		}
		return r.superseded()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// superseded says whether another replacement, or Close, took the place of
// r: ErrSuperseded or ErrStopping; nil otherwise.
func (r *Replacement) superseded() error {
	r.c.mu.Lock()
	defer r.c.mu.Unlock()
	switch r.rec.end {
	case endSuperseded:
		return ErrSuperseded
	case endStopped:
		return ErrStopping
	case "", endDone, endFailed:
	}
	return nil
}

// Restart replaces the agent with a new one in a new session and clears the
// conversation; the initial prompt is sent again. It returns like
// Replacement.Start.
func (c *Conversation) Restart(ctx context.Context) error {
	return c.sup.Replace(ctx, func() (*Replacement, error) { return c.BeginRestart(nil) })
}

// BeginRestart is the first step of Restart: it retires the agent and
// clears the conversation, and returns what starts the new agent. The
// status stays as it was until Start reports the new agent's. reset, if
// set, runs once the agent is retired, before the cleared conversation is
// reported, with the conversation's lock held: like an Observer, it must
// not call back into the conversation. The supervisor may refuse it
// (Supervisor.Refused), which changes nothing.
func (c *Conversation) BeginRestart(reset func()) (*Replacement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, err := c.replaceLocked(Resume{}, ReasonRestart)
	if err != nil {
		return nil, err
	}
	if reset != nil {
		reset()
	}
	c.sessionRef = ""
	c.forking = false
	c.promptSent = false
	c.messages.reset()
	c.setHoldLocked(hold{})
	c.clearSessionUsageLocked()
	c.cfg.Emitter.EmitMessages(nil)
	return r, nil
}

// BeginRelaunch retires the agent for a new one that opens its session, as
// one started again after an exit does: the conversation stays as it is,
// and the initial prompt isn't sent again. Unlike BeginSwitch it doesn't
// wait for a turn, which retiring the agent cuts short: the caller checks
// that the agent is idle first, unless it is meant to interrupt it (an
// update of the agent's CLI that restarts it now). The supervisor may
// refuse it, as BeginRestart.
func (c *Conversation) BeginRelaunch() (*Replacement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.replaceLocked(c.restartResumeLocked(), ReasonRelaunch)
}

// Switch replaces the agent with a new one that opens the session resume
// says (an earlier one, or a copy of it), and the conversation with
// messages, that session's so far; the initial prompt is not sent. It
// returns like Replacement.Start, and ErrTurnActive while the agent works
// on a turn or compacts its context, which a switch would cut short.
func (c *Conversation) Switch(ctx context.Context, resume Resume, messages []conv.Message) error {
	return c.sup.Replace(ctx, func() (*Replacement, error) { return c.BeginSwitch(resume, messages, nil) })
}

// BeginSwitch is the first step of Switch. Checking that no turn runs and
// retiring the agent are one step: while the agent works on a turn or
// compacts its context, BeginSwitch returns ErrTurnActive and changes
// nothing, reset included. reset runs as BeginRestart's does; the
// supervisor may refuse it, as BeginRestart.
func (c *Conversation) BeginSwitch(resume Resume, messages []conv.Message, reset func()) (*Replacement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turnActive || c.compacting {
		return nil, ErrTurnActive
	}
	r, err := c.replaceLocked(resume, ReasonSwitch)
	if err != nil {
		return nil, err
	}
	if reset != nil {
		reset()
	}
	c.sessionRef, c.forking = resume.Ref, resume.Fork
	c.promptSent = true
	c.messages = newMessageLog(c.cfg.Clock, messages)
	c.setHoldLocked(hold{})
	// The agent reports the session's usage once it ran a turn.
	c.clearSessionUsageLocked()
	// Until the agent reports a fork's own ref, AgentAPI would resume the
	// session it forked after a restart.
	c.cfg.Observer.SessionRef(resume.Ref)
	c.cfg.Emitter.EmitMessages(c.messages.snapshot())
	return r, nil
}

// clearSessionUsageLocked forgets the usage that belongs to the session: a
// new one starts with an empty context, and nothing cached. The rate limits
// are the account's and stay.
func (c *Conversation) clearSessionUsageLocked() {
	if c.usage.Context != nil || c.usage.PromptCache != nil {
		usage := c.usage
		usage.Context = nil
		usage.PromptCache = nil
		c.setUsageLocked(usage)
	}
}

// Close stops the agent. Its exit isn't reported to the Observer, and no
// replacement begins any more.
func (c *Conversation) Close() error {
	c.mu.Lock()
	c.sup.stopLocked()
	old := c.retireAdapterLocked()
	c.life.phase = phaseClosed
	c.mu.Unlock()
	if old == nil {
		return nil
	}
	return old.Close()
}

// retireAdapterLocked stops using the current adapter and returns it for the
// caller to close once it unlocked. The adapter's events are ignored from now
// on, its requests can't be answered any more, and a wait to start the agent
// again (for a login, after an exit) ends.
func (c *Conversation) retireAdapterLocked() Adapter {
	old := c.adapter
	c.life.loginCheck = false
	c.startErrors = nil
	c.endWaitLocked()
	c.downLocked()
	return old
}
