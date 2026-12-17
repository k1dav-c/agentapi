package native

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
)

// Accounts are the subscription accounts an agent can run on
// (lib/accounts): one directory each, which the agent is pointed at
// through its environment.
type Accounts interface {
	// List returns the accounts: default first, then by name.
	List() ([]accounts.Account, error)
	// Env readies the account's directory and returns the variables that
	// start the agent on it; none for default.
	Env(name string) ([]string, error)
}

// unknownLimitWait is how long an account a usage limit stopped counts as
// limited when the agent didn't say when the limit resets.
const unknownLimitWait = time.Hour

// accountState is the account of the conversation's agent. The
// conversation's mu guards it.
type accountState struct {
	// name is the account the last agent started on; "" until one
	// started, or without accounts.
	name string
	// limited are the accounts a usage limit stopped, until it resets
	// (StoredState.AccountLimits). The map is replaced, never changed.
	limited map[string]time.Time
}

// accountLocked is the account the agent runs on, default until one
// started.
func (c *Conversation) accountLocked() string {
	if c.acct.name == "" {
		return accounts.Default
	}
	return c.acct.name
}

// launchAccount is the account the next agent starts on, from the one
// chosen: nil without accounts. One that can't be used (removed since) is
// dropped, with a warning: the agent starts on default.
func (c *Conversation) launchAccount(name string) *AccountRun {
	if c.cfg.Accounts == nil {
		return nil
	}
	if name == "" {
		name = accounts.Default
	}
	env, err := c.cfg.Accounts.Env(name)
	if err == nil {
		return &AccountRun{Name: name, Env: env}
	}
	c.cfg.Logger.Warn("The account chosen for the session can't be used; the agent starts on default", "account", name, "error", err)
	c.mu.Lock()
	c.cfg.Emitter.EmitError(fmt.Sprintf("The account %s can't be used (%v); the agent starts on the default account.", name, err), conv.ErrorLevelWarning)
	if c.chosen.Account == name {
		c.chosen.Account = accounts.Default
		c.stateChangedLocked()
	}
	c.mu.Unlock()
	return &AccountRun{Name: accounts.Default}
}

// startedOnAccountLocked records the account the agent of a launch
// started on.
func (c *Conversation) startedOnAccountLocked(run *AccountRun) {
	if run != nil {
		c.acct.name = run.Name
	}
}

// withAccountLocked is settings with the account the agent runs on, for a
// conversation with accounts.
func (c *Conversation) withAccountLocked(settings agentstate.Settings) agentstate.Settings {
	settings.Account = ""
	if c.cfg.Accounts != nil {
		settings.Account = c.accountLocked()
	}
	return settings
}

// AccountOptions are the accounts the agent can switch to, nil without
// accounts. Unlike SettingOptions, it needs no running agent.
func (c *Conversation) AccountOptions() []AccountOption {
	if c.cfg.Accounts == nil {
		return nil
	}
	list, err := c.cfg.Accounts.List()
	if err != nil {
		c.cfg.Logger.Warn("Failed to list the accounts", "error", err)
	}
	c.mu.Lock()
	limited := c.acct.limited
	now := c.cfg.Clock.Now()
	c.mu.Unlock()
	options := make([]AccountOption, 0, len(list))
	for _, a := range list {
		option := AccountOption{Name: a.Name, SignedIn: a.SignedIn}
		if until, ok := limited[a.Name]; ok && until.After(now) {
			option.LimitedUntil = &until
		}
		options = append(options, option)
	}
	return options
}

// checkAccountChange checks the account change s asks for, with the agent
// on the provider running: relaunch is set when it takes another agent
// (ErrProviderRelaunch), and false when the agent runs on the account
// already.
func (c *Conversation) checkAccountChange(s agentstate.Settings, running string) (relaunch bool, err error) {
	if c.cfg.Accounts == nil {
		return false, fmt.Errorf("%w: the agent has no accounts", ErrInvalidSetting)
	}
	c.mu.Lock()
	current := c.accountLocked()
	c.mu.Unlock()
	if s.Account == current {
		return false, nil
	}
	if s.Provider != "" && s.Provider != running {
		return false, fmt.Errorf("%w: switch the account and the provider one at a time", ErrInvalidSetting)
	}
	list, err := c.cfg.Accounts.List()
	if err != nil {
		return false, err
	}
	if !slices.ContainsFunc(list, func(a accounts.Account) bool { return a.Name == s.Account }) {
		return false, fmt.Errorf("%w: account %q isn't one AgentAPI has (agentapi account list)", ErrInvalidSetting, s.Account)
	}
	return true, fmt.Errorf("%w: %w", ErrProviderRelaunch, &RelaunchError{})
}

// beginAccountSwitch retires the agent for one on the account change
// chooses, which continues the session; the other settings of change are
// chosen too. A turn a usage limit stopped holds the queue no more: the
// new account's limits are its own. The settings lock is held.
func (c *Conversation) beginAccountSwitch(change agentstate.Settings) (*Replacement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.cfg.Accounts == nil:
		return nil, fmt.Errorf("%w: the agent has no accounts", ErrInvalidSetting)
	case !c.started || c.adapter == nil:
		return nil, ErrNotStarted
	case c.turnActive || c.compacting:
		return nil, ErrTurnActive
	}
	from := c.accountLocked()
	resume := c.restartResumeLocked()
	r, err := c.replaceLocked(resume, ReasonAccount)
	if err != nil {
		return nil, err
	}
	c.cfg.Logger.Info("Switching accounts", "from", from, "to", change.Account)
	c.chosen = c.chosen.Merge(change)
	c.sessionRef, c.forking = resume.Ref, resume.Fork
	c.hold = hold{}
	c.leaveAccountLocked()
	return r, nil
}

// leaveAccountLocked forgets the rate limits of the account the agent
// leaves: the next one's are its own, which its agent reports. It reports
// the state, which changed with the switch.
func (c *Conversation) leaveAccountLocked() {
	if c.usageReported && c.usage.RateLimits != nil {
		usage := c.usage
		usage.RateLimits = nil
		c.usage = usage
	}
	c.stateChangedLocked()
}

// runsOnAccount checks, after a relaunch on the account name, that the new
// agent runs on it: it starts on default when the account can't be used.
func (c *Conversation) runsOnAccount(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if name == "" || !c.started || c.accountLocked() == name {
		return nil
	}
	return fmt.Errorf("%w: account %q can't be used; the agent started on the default account", ErrInvalidSetting, name)
}

// accountLimitedLocked records that the account the agent runs on reached
// a usage limit, the turn's limit stop (c.hold.limit), until it resets,
// and with AccountAutoSwitch switches to the next account
// (autoSwitchAccount).
func (c *Conversation) accountLimitedLocked() {
	ls := c.hold.limit
	if c.cfg.Accounts == nil || ls == nil {
		return
	}
	now := c.cfg.Clock.Now()
	until := now.Add(unknownLimitWait)
	if ls.ResetsAt != nil {
		until = *ls.ResetsAt
	}
	from := c.accountLocked()
	limited := map[string]time.Time{from: until}
	for name, at := range c.acct.limited {
		if name != from && at.After(now) {
			limited[name] = at
		}
	}
	c.acct.limited = limited
	c.stateChangedLocked()
	if c.cfg.AccountAutoSwitch {
		// The accounts are listed without the lock: it reads files.
		go c.autoSwitchAccount(c.generation, ls, from)
	}
}

// autoSwitchAccount switches the agent of generation gen, whose turn the
// limit stop ls ended on the account from, to the next account that is
// signed in and not limited, on the same session, and schedules the
// continuation of the turn for now: it goes out once the new agent is
// ready. Without such an account, or once anything changed meanwhile (a
// turn started, the stop was dismissed, the agent was replaced), it does
// nothing: the limit stop stays as it is.
func (c *Conversation) autoSwitchAccount(gen int, ls *agentstate.LimitStop, from string) {
	list, err := c.cfg.Accounts.List()
	if err != nil {
		c.cfg.Logger.Warn("Failed to list the accounts to switch to", "error", err)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.generation || c.hold.limit != ls || c.turnActive || !c.started {
		return
	}
	now := c.cfg.Clock.Now()
	limited := c.acct.limited
	next, ok := accounts.Next(list, from, func(name string) bool {
		until, ok := limited[name]
		return ok && until.After(now)
	})
	if !ok {
		c.cfg.Logger.Info("A usage limit stopped the turn; no other account is signed in and free", "account", from)
		return
	}
	resume := c.restartResumeLocked()
	r, err := c.replaceLocked(resume, ReasonAccountLimit)
	if err != nil {
		// AgentAPI stops.
		return
	}
	c.cfg.Logger.Info("A usage limit stopped the turn; switching accounts and continuing", "from", from, "to", next)
	reset := ""
	if ls.ResetsAt != nil {
		reset = fmt.Sprintf(" (it resets at %s)", ls.ResetsAt.Local().Format("Jan 2 15:04 MST"))
	}
	c.cfg.Emitter.EmitError(fmt.Sprintf("The %s account reached its usage limit%s. AgentAPI switched to the %s account and continues the turn.", from, reset, next), conv.ErrorLevelWarning)
	c.chosen.Account = next
	c.sessionRef, c.forking = resume.Ref, resume.Fork
	stop := *ls
	stop.ContinueAt = &now
	c.hold = hold{limit: &stop, switched: true}
	c.leaveAccountLocked()
	r.rec.launched = true
	newGen, ctx := r.gen, c.ctx
	c.cfg.Emitter.EmitStatus(conv.StatusInitializing)
	go func() {
		// Closed first, as Replacement.Start does: the new agent opens the
		// same session.
		r.CloseOld()
		if !c.current(newGen) {
			return
		}
		if err := c.launch(ctx, newGen, resume); err != nil {
			c.failStart(newGen, err, true)
		}
	}()
}

// AccountLimits returns the accounts a usage limit stopped, with when it
// resets.
func (c *Conversation) AccountLimits() map[string]time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.acct.limited)
}

// Login is the login hint l for an agent on the account r: its command
// runs with the account's variable named variable, so it signs that
// account in. It is l for default, or nil r.
func (r *AccountRun) Login(l agentstate.LoginRequired, variable string) agentstate.LoginRequired {
	if r == nil {
		return l
	}
	if dir := EnvValue(r.Env, variable); dir != "" {
		l.Command = variable + "=" + accounts.ShellQuote(dir) + " " + l.Command
		l.Message = fmt.Sprintf("%s (account %s)", l.Message, r.Name)
	}
	return l
}
