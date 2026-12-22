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
	// limitedIDs are who (TurnResult.AccountID) the limited accounts were signed in to when the limit stopped them, by the
	// accounts' names. They aren't stored.
	limitedIDs map[string]string
}

// accountLocked is the account the agent runs on, or waits for the login
// of: the one a switch was accepted to, or the last launch started on;
// default until then.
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

// duplicateLogin checks the login the user just made for the account name,
// which the agent waited for: the error asks for another when it is the
// same user of the same workspace as another account, which would share its
// usage limit. The agent doesn't start on it. default is never refused.
func (c *Conversation) duplicateLogin(name string) error {
	c.mu.Lock()
	check := c.cfg.Accounts != nil && c.life.loginCheck && c.login != nil && name != "" && name != accounts.Default
	var login agentstate.LoginRequired
	if check {
		login = *c.login
	}
	c.mu.Unlock()
	if !check {
		return nil
	}
	list, err := c.cfg.Accounts.List()
	if err != nil {
		return nil
	}
	i := slices.IndexFunc(list, func(a accounts.Account) bool { return a.Name == name })
	if i < 0 || list[i].ID() == "" {
		return nil
	}
	for _, a := range list {
		if a.Name == name || a.ID() != list[i].ID() {
			continue
		}
		title := accounts.Title(list, a.Name)
		login.Message = fmt.Sprintf("You signed in as %s, the same login as the %s account: the two would share one usage limit.", list[i].Identity.Label, title)
		login.Detail = fmt.Sprintf("Sign in again as another user, or to another workspace. A browser signs in as whoever it is signed in as already, so open the link in a **private window**. To go on without this account, pick %s in the model menu.", title)
		return &LoginRequiredError{Login: login}
	}
	return nil
}

// onAccountLocked records that the agent runs on the account name, or is
// about to (an accepted switch, a launch on it), and puts it in the
// settings the status reports.
func (c *Conversation) onAccountLocked(name string) {
	c.acct.name = name
	if c.cfg.Accounts != nil {
		c.settings.Account = c.accountLocked()
	}
	c.stateChangedLocked()
}

// awaitingLoginLocked reports whether the agent waits for a login with no
// agent running: the only time an account switch needs none.
func (c *Conversation) awaitingLoginLocked() bool {
	return !c.runningLocked() && c.login != nil && c.sup.active == nil
}

// accountChangeAwaitingLogin checks the account change s asks for while
// the agent waits for a login, when no agent can take the other settings:
// handled is false in any other state. A change of another setting with it
// is ErrNotStarted; one to the account it waits on changes nothing; any
// other needs a new agent (ErrProviderRelaunch), as when it runs.
func (c *Conversation) accountChangeAwaitingLogin(s agentstate.Settings) (handled bool, err error) {
	c.mu.Lock()
	awaiting := c.cfg.Accounts != nil && c.awaitingLoginLocked()
	running := c.prov.id
	c.mu.Unlock()
	if !awaiting {
		return false, nil
	}
	other := s
	other.Account = ""
	if other.Provider == running {
		other.Provider = ""
	}
	if !other.IsZero() {
		return true, ErrNotStarted
	}
	if _, err := c.checkAccountChange(s, running); err != nil {
		return true, err
	}
	return true, nil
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

// accountOptions are the accounts the agent can switch to, nil without
// accounts. It needs no running agent.
func (c *Conversation) accountOptions() []AccountOption {
	if c.cfg.Accounts == nil {
		return nil
	}
	list, err := c.cfg.Accounts.List()
	if err != nil {
		c.cfg.Logger.Warn("Failed to list the accounts", "error", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	running := c.usage.Account
	options := make([]AccountOption, 0, len(list))
	for i, a := range list {
		option := AccountOption{Name: a.Name, Title: accounts.Title(list, a.Name), SignedIn: a.SignedIn, Identity: a.Identity, SameAs: sameLogin(list, i)}
		if running != nil && running.ID == a.ID() && running.Name == a.Name {
			// The agent says more than the files: the workspace, the plan.
			identity := *running
			option.Identity = &identity
		}
		if until, ok := c.limitedLocked(a); ok {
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
// chosen too. A turn a usage limit stopped continues on the new account,
// once its agent is ready (switchedHoldLocked). The settings lock is held.
func (c *Conversation) beginAccountSwitch(change agentstate.Settings) (*Replacement, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	awaiting := c.awaitingLoginLocked()
	switch {
	case c.cfg.Accounts == nil:
		return nil, fmt.Errorf("%w: the agent has no accounts", ErrInvalidSetting)
	case !awaiting && (!c.runningLocked() || c.adapter == nil):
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
	c.hold = c.switchedHoldLocked(change.Account)
	if awaiting {
		// The login was the account's the agent leaves; the new one's
		// agent says if it needs one. Retiring ended the wait and its
		// timer: the replacement's launch is the next start.
		c.clearLoginLocked()
	}
	c.leaveAccountLocked(change.Account)
	return r, nil
}

// switchedHoldLocked is the hold after the user switched to the account
// to: a turn a usage limit stopped is due to continue there now, as after
// an automatic switch. When to is known to be limited too, the turn keeps
// waiting instead, for the user or another switch. A failed turn's retry
// is dropped.
func (c *Conversation) switchedHoldLocked(to string) hold {
	if c.hold.limit == nil {
		return hold{}
	}
	stop := *c.hold.limit
	now := c.cfg.Clock.Now()
	if until, ok := c.acct.limited[to]; ok && until.After(now) {
		stop.ContinueAt = nil
		if stop.ResetsAt != nil && !stop.ResetsAt.Equal(until) {
			// The reset was the other account's.
			stop.ResetsAt = nil
		}
		return hold{limit: &stop}
	}
	stop.ContinueAt = &now
	return hold{limit: &stop, switched: true}
}

// leaveAccountLocked forgets the rate limits and the identity of the
// account the agent leaves for the account to: the next one's are its own,
// which its agent reports. The status says to from now on.
func (c *Conversation) leaveAccountLocked(to string) {
	if c.usageReported && (c.usage.RateLimits != nil || c.usage.Account != nil) {
		usage := c.usage
		usage.RateLimits = nil
		usage.Account = nil
		c.usage = usage
	}
	c.onAccountLocked(to)
}

// runsOnAccount checks, after a relaunch on the account name, that the new
// agent runs on it: it starts on default when the account can't be used.
func (c *Conversation) runsOnAccount(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if name == "" || !c.runningLocked() || c.accountLocked() == name {
		return nil
	}
	return fmt.Errorf("%w: account %q can't be used; the agent started on the default account", ErrInvalidSetting, name)
}

// accountLimitedLocked records that the account the agent runs on reached
// a usage limit, the turn's limit stop (c.hold.limit), until it resets. id
// is who it is signed in as, if known. With AccountAutoSwitch it has the
// accounts listed (fxAccounts), to switch to the next one (evAccounts).
func (c *Conversation) accountLimitedLocked(id string) {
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
	ids := map[string]string{from: id}
	for name, at := range c.acct.limited {
		if name != from && at.After(now) {
			limited[name] = at
			ids[name] = c.acct.limitedIDs[name]
		}
	}
	c.acct.limited, c.acct.limitedIDs = limited, ids
	c.stateChangedLocked()
	if c.cfg.AccountAutoSwitch {
		// The accounts are listed without the lock: it reads files.
		c.spawnLocked(fxAccounts{attempt: c.life.attempt, stop: ls, from: from})
	}
}

// accountWorksLocked forgets the usage limit of the account the agent runs
// on, whose model just answered: the limit reset early, its reset was a
// guess (unknownLimitWait), or the account was signed in as another user.
func (c *Conversation) accountWorksLocked() {
	name := c.accountLocked()
	if _, ok := c.acct.limited[name]; !ok {
		return
	}
	limited := maps.Clone(c.acct.limited)
	delete(limited, name)
	c.acct.limited = limited
	c.stateChangedLocked()
}

// limitedLocked returns when the usage limit that holds a resets; false
// when none is known to. A limit is the login's: it holds every account
// signed in as the same one, and no longer the account that reached it
// once that is signed in as another.
func (c *Conversation) limitedLocked(a accounts.Account) (time.Time, bool) {
	now := c.cfg.Clock.Now()
	var latest time.Time
	for name, until := range c.acct.limited {
		id := c.acct.limitedIDs[name]
		same := name == a.Name
		if id != "" && a.ID() != "" {
			same = id == a.ID()
		}
		if same && until.After(now) && until.After(latest) {
			latest = until
		}
	}
	return latest, !latest.IsZero()
}

// nextAccountLocked is the account after from in list that is signed in
// and not limited, for an automatic switch; false without one.
func (c *Conversation) nextAccountLocked(list []accounts.Account, from string) (string, bool) {
	return accounts.Next(list, from, func(a accounts.Account) bool {
		_, limited := c.limitedLocked(a)
		return limited
	})
}

// sameLogin is the first account before the i-th of list that is signed in
// as the same user of the same workspace, "" without one.
func sameLogin(list []accounts.Account, i int) string {
	if list[i].ID() == "" {
		return ""
	}
	for _, a := range list[:i] {
		if a.ID() == list[i].ID() {
			return a.Name
		}
	}
	return ""
}

// warnSameLoginLocked warns that no account could take over from the
// limited one, from, when another is signed in as the same login.
func (c *Conversation) warnSameLoginLocked(list []accounts.Account, from string) {
	id := c.acct.limitedIDs[from]
	if id == "" {
		return
	}
	for _, a := range list {
		if a.Name != from && a.ID() == id {
			c.cfg.Emitter.EmitError(fmt.Sprintf("The %s and %s accounts are signed in as the same user of the same workspace, so they share one usage limit. Sign one of them in as another user, or to another workspace, to go on when the limit is reached.", accounts.Title(list, from), accounts.Title(list, a.Name)), conv.ErrorLevelWarning)
			return
		}
	}
}

// switchedForLimitLocked records the automatic switch between two accounts
// of list, from the one whose limit stop is ls to next, on the session resume says: the
// continuation of the turn is due now, and goes out once the new agent is
// ready.
func (c *Conversation) switchedForLimitLocked(list []accounts.Account, ls *agentstate.LimitStop, from, next string, resume Resume) {
	c.cfg.Logger.Info("A usage limit stopped the turn; switching accounts and continuing", "from", from, "to", next)
	reset := ""
	if ls.ResetsAt != nil {
		reset = fmt.Sprintf(" (it resets at %s)", ls.ResetsAt.Local().Format("Jan 2 15:04 MST"))
	}
	c.cfg.Emitter.EmitError(fmt.Sprintf("The %s account reached its usage limit%s. AgentAPI switched to the %s account and continues the turn.", accounts.Title(list, from), reset, accounts.Title(list, next)), conv.ErrorLevelWarning)
	c.chosen.Account = next
	c.sessionRef, c.forking = resume.Ref, resume.Fork
	now := c.cfg.Clock.Now()
	stop := *ls
	stop.ContinueAt = &now
	c.hold = hold{limit: &stop, switched: true}
	c.leaveAccountLocked(next)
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
