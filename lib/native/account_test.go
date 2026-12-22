package native_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/nativetest"
)

// fakeAccounts are accounts in memory: each but default is pointed at by
// CLAUDE_CONFIG_DIR=/accounts/<name>.
type fakeAccounts struct {
	mu   sync.Mutex
	list []accounts.Account
}

func newFakeAccounts(list ...accounts.Account) *fakeAccounts {
	return &fakeAccounts{list: list}
}

func (f *fakeAccounts) List() ([]accounts.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]accounts.Account(nil), f.list...), nil
}

func (f *fakeAccounts) Env(name string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.list {
		if a.Name != name {
			continue
		}
		if name == accounts.Default {
			return nil, nil
		}
		return []string{"CLAUDE_CONFIG_DIR=/accounts/" + name}, nil
	}
	return nil, fmt.Errorf("%w: %s", accounts.ErrNotFound, name)
}

func (f *fakeAccounts) remove(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, a := range f.list {
		if a.Name == name {
			f.list = append(f.list[:i], f.list[i+1:]...)
			return
		}
	}
}

// threeAccounts: default and work signed in, spare not.
func threeAccounts() *fakeAccounts {
	return newFakeAccounts(
		accounts.Account{Name: "default", SignedIn: true},
		accounts.Account{Name: "spare"},
		accounts.Account{Name: "work", SignedIn: true},
	)
}

// startOnAccounts starts a conversation with accounts, whose agents report
// session-1.
func startOnAccounts(t *testing.T, acc native.Accounts, cfg native.Config) (*native.Conversation, *nativetest.Factory, *recorder) {
	t.Helper()
	cfg.Accounts = acc
	c, factory, rec := start(t, func(a *nativetest.Adapter) {
		configurable(agentstate.Settings{PermissionMode: agentstate.PermissionModeBypass, Model: "fast", Effort: "low"})(a)
		a.Ref = "session-1"
	}, cfg)
	require.Eventually(t, func() bool { return c.SessionRef() == "session-1" }, 5*time.Second, time.Millisecond)
	return c, factory, rec
}

// relaunchPrepare begins and starts the relaunch, as the server's prepare
// does.
func relaunchPrepare(ctx context.Context) native.RelaunchPrepare {
	return func(begin native.ProviderRelaunch) (func() error, error) {
		r, err := begin()
		if err != nil {
			return nil, err
		}
		return func() error { return r.Start(ctx) }, nil
	}
}

func TestAccountSettingAndOptions(t *testing.T) {
	clock := quartz.NewMock(t)
	resets := clock.Now().Add(time.Hour)
	c, factory, _ := startOnAccounts(t, threeAccounts(), native.Config{
		Clock: clock,
		State: agentstate.StoredState{AccountLimits: map[string]time.Time{"work": resets, "spare": clock.Now().Add(-time.Minute)}},
	})
	a := factory.Last()
	require.NotNil(t, a.Account)
	assert.Equal(t, "default", a.Account.Name)
	assert.Empty(t, a.Account.Env, "default runs with the agent's own environment")
	assert.Equal(t, "default", c.Settings().Account)

	options, err := c.SettingOptions(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []native.AccountOption{
		{Name: "default", Title: "default", SignedIn: true},
		{Name: "spare", Title: "spare", SignedIn: false},
		{Name: "work", Title: "work", SignedIn: true, LimitedUntil: &resets},
	}, options.Accounts, "a limit that reset is no longer shown")

	// Without accounts there are none, and no account setting.
	plain, _, _ := start(t, configurable(agentstate.Settings{Model: "fast"}), native.Config{})
	options, err = plain.SettingOptions(context.Background())
	require.NoError(t, err)
	assert.Nil(t, options.Accounts)
	assert.Empty(t, plain.Settings().Account)
	assert.ErrorIs(t, plain.ApplySettings(context.Background(), agentstate.Settings{Account: "work"}), native.ErrInvalidSetting)
}

func TestSwitchAccountRelaunchesOnTheSession(t *testing.T) {
	messages := []conversation.Message{{Id: 0, Role: conversation.RoleUser, Message: "remember 7"}, {Id: 1, Role: conversation.RoleAgent, Message: "ok"}}
	c, factory, rec := startOnAccounts(t, threeAccounts(), native.Config{ResumeRef: "session-1", InitialMessages: messages})
	ctx := context.Background()
	full := 100.0
	identity := agentstate.NewAccountIdentity("claude", "id-1", "dev@example.com", "", "max")
	native.ReportUsage(factory.Last().Sink(), agentstate.AgentUsage{RateLimits: []agentstate.RateLimit{{ID: "five_hour", UsedPercent: &full}}, Account: identity})
	require.Eventually(t, func() bool { return c.Usage().Account != nil }, 5*time.Second, time.Millisecond)
	assert.Equal(t, "default", c.Usage().Account.Name, "the conversation names the account it runs on")
	assert.Empty(t, identity.Name, "the agent's copy is its own")

	assert.ErrorIs(t, c.ApplySettings(ctx, agentstate.Settings{Account: "nope"}), native.ErrInvalidSetting)
	assert.ErrorIs(t, c.ApplySettings(ctx, agentstate.Settings{Account: "work", Provider: "kimi"}), native.ErrInvalidSetting, "one at a time")
	require.NoError(t, c.ApplySettings(ctx, agentstate.Settings{Account: "default", Model: "plain"}), "the account it runs on: no relaunch")
	require.Len(t, factory.Adapters(), 1)
	assert.ErrorIs(t, c.ApplySettings(ctx, agentstate.Settings{Account: "work"}), native.ErrProviderRelaunch)

	require.NoError(t, c.ApplySettingsAndRelaunch(ctx, agentstate.Settings{Account: "work"}, relaunchPrepare(ctx)))
	require.Len(t, factory.Adapters(), 2)
	a := factory.Last()
	require.NotNil(t, a.Account)
	assert.Equal(t, "work", a.Account.Name)
	assert.Equal(t, []string{"CLAUDE_CONFIG_DIR=/accounts/work"}, a.Account.Env)
	assert.Equal(t, "session-1", a.ResumeRef, "the same session")
	assert.Equal(t, messages[0], c.Messages()[0], "the conversation stays")
	assert.Equal(t, "work", c.Settings().Account)
	assert.Equal(t, "plain", c.Settings().Model, "the settings chosen go along")
	chosen := rec.get().chosen
	assert.Equal(t, "work", chosen[len(chosen)-1].Account, "stored")
	assert.Nil(t, c.Usage().RateLimits, "the rate limits were the other account's")
	assert.Nil(t, c.Usage().Account, "and so was the account")

	// A restart stays on the account.
	require.NoError(t, c.Restart(ctx))
	assert.Equal(t, "work", factory.Last().Account.Name)
}

func TestAccountRestoredAndRemoved(t *testing.T) {
	acc := threeAccounts()
	c, factory, _ := startOnAccounts(t, acc, native.Config{State: agentstate.StoredState{Settings: agentstate.Settings{Account: "work"}}})
	assert.Equal(t, "work", factory.Last().Account.Name, "the account chosen before the restart")
	assert.Equal(t, "work", c.Settings().Account)

	// Once the account is gone, the agent starts on default.
	acc.remove("work")
	require.NoError(t, c.Restart(context.Background()))
	assert.Equal(t, "default", factory.Last().Account.Name)
	assert.Equal(t, "default", c.Settings().Account)
}

func TestAutoSwitchOnLimit(t *testing.T) {
	clock := quartz.NewMock(t)
	c, factory, rec := startOnAccounts(t, threeAccounts(), native.Config{Clock: clock, Policy: native.Policy{AccountAutoSwitch: true}})
	first := factory.Last()
	resets := clock.Now().Add(3 * time.Hour)

	limitTurn(t, c, first.Sink(), native.TurnResult{Error: "You've hit your limit", ResetsAt: &resets})
	require.Eventually(t, func() bool { return len(factory.Adapters()) == 2 && c.Idle() }, 5*time.Second, time.Millisecond)
	second := factory.Last()
	assert.Equal(t, "work", second.Account.Name, "spare isn't signed in")
	assert.Equal(t, "session-1", second.ResumeRef)
	assert.Equal(t, "work", c.Settings().Account)
	assert.Equal(t, map[string]time.Time{"default": resets}, c.AccountLimits())
	errs := rec.get().errors
	require.NotEmpty(t, errs)
	assert.Contains(t, errs[len(errs)-1], "AgentAPI switched to the work account and continues the turn")

	// The continuation is due now, on the new account.
	ls := c.LimitStop()
	require.NotNil(t, ls)
	require.NotNil(t, ls.ContinueAt)
	kind, err := c.ContinueIfDue(context.Background(), clock.Now())
	require.NoError(t, err)
	assert.Equal(t, native.HoldLimit, kind)
	require.Len(t, second.Turns(), 1)
	assert.Equal(t, native.ContinuePrompt, second.Turns()[0].Text)

	// work is limited too, and no other account is free: the stop stays,
	// with nothing scheduled without --auto-continue.
	second.Sink().TurnCompleted(native.TurnResult{StopReason: native.StopReasonLimited, Error: "limit again"})
	ls = c.LimitStop()
	require.NotNil(t, ls)
	assert.Nil(t, ls.ContinueAt)
	assert.Never(t, func() bool { return len(factory.Adapters()) > 2 }, 50*time.Millisecond, time.Millisecond)
	assert.Contains(t, c.AccountLimits(), "work")
	assert.Contains(t, c.AccountLimits(), "default")
}

// A turn the limit stopped continues on the account the user switches to,
// even when that account has to be signed in first.
func TestSwitchAccountContinuesTheLimitedTurn(t *testing.T) {
	ctx := waitCtx(t)
	clock, retry := loginClock(t)
	var loggedIn atomic.Bool
	c, factory, _ := loginAccounts(t, clock, &loggedIn, nil)
	limitTurn(t, c, factory.Last().Sink(), native.TurnResult{Error: "out of credits"})
	require.Nil(t, c.LimitStop().ContinueAt)

	require.NoError(t, c.ApplySettingsAndRelaunch(ctx, agentstate.Settings{Account: "spare"}, relaunchPrepare(ctx)))
	retry.MustWait(ctx).Release()
	require.NotNil(t, c.LoginRequired())
	require.NotNil(t, c.LimitStop(), "the turn isn't forgotten while the account signs in")
	kind, err := c.ContinueIfDue(ctx, clock.Now())
	require.NoError(t, err)
	assert.Equal(t, native.HoldNone, kind, "no agent takes it yet")

	loggedIn.Store(true)
	clock.Advance(time.Minute).MustWait(ctx)
	require.Eventually(t, c.Idle, 5*time.Second, time.Millisecond)
	kind, err = c.ContinueIfDue(ctx, clock.Now())
	require.NoError(t, err)
	assert.Equal(t, native.HoldLimit, kind)
	last := factory.Last()
	assert.Equal(t, "spare", last.Account.Name)
	require.Len(t, last.Turns(), 1)
	assert.Equal(t, native.ContinuePrompt, last.Turns()[0].Text)
	assert.Nil(t, c.LimitStop())
}

// Back on an account that is limited too, the turn waits.
func TestSwitchToALimitedAccountKeepsTheStop(t *testing.T) {
	ctx := waitCtx(t)
	clock := quartz.NewMock(t)
	other := clock.Now().Add(5 * time.Hour)
	c, factory, _ := startOnAccounts(t, threeAccounts(), native.Config{
		Clock: clock, State: agentstate.StoredState{AccountLimits: map[string]time.Time{"work": other}},
	})
	resets := clock.Now().Add(time.Hour)
	limitTurn(t, c, factory.Last().Sink(), native.TurnResult{Error: "limit", ResetsAt: &resets})
	require.NoError(t, c.ApplySettingsAndRelaunch(ctx, agentstate.Settings{Account: "work"}, relaunchPrepare(ctx)))
	ls := c.LimitStop()
	require.NotNil(t, ls)
	assert.Nil(t, ls.ContinueAt)
	assert.Nil(t, ls.ResetsAt, "the reset was default's")
	assert.True(t, c.HoldsQueue(clock.Now()))
}

// An account that answers isn't limited, whatever its reset said: the user
// signed it in as another one, say.
func TestAnAccountThatAnswersIsNotLimited(t *testing.T) {
	clock := quartz.NewMock(t)
	c, factory, _ := startOnAccounts(t, threeAccounts(), native.Config{
		Clock: clock, State: agentstate.StoredState{AccountLimits: map[string]time.Time{"work": clock.Now().Add(time.Hour)}},
	})
	sink := factory.Last().Sink()
	limitTurn(t, c, sink, native.TurnResult{Error: "limit"})
	require.Contains(t, c.AccountLimits(), "default")
	require.NoError(t, c.StartTurn(waitCtx(t), native.Input{Text: "again"}))
	sink.TurnCompleted(native.TurnResult{StopReason: native.StopReasonEndTurn})
	assert.NotContains(t, c.AccountLimits(), "default")
	assert.Contains(t, c.AccountLimits(), "work", "the others stay")
}

// loginOf is a signed-in account whose login has the ID id.
func loginOf(name, id string) accounts.Account {
	return accounts.Account{Name: name, SignedIn: true, Identity: &agentstate.AccountIdentity{ID: id, Agent: "codex", Label: id + "@example.com"}}
}

// An automatic switch passes over an account that is the same login: it
// shares the limit.
func TestAutoSwitchSkipsTheSameLogin(t *testing.T) {
	limited := native.TurnResult{Error: "out of credits", AccountID: "a"}
	auto := native.Config{Policy: native.Policy{AccountAutoSwitch: true}}
	t.Run("another login is there", func(t *testing.T) {
		c, factory, _ := startOnAccounts(t, newFakeAccounts(loginOf("default", "a"), loginOf("same", "a"), loginOf("work", "b")), auto)
		options, err := c.SettingOptions(context.Background())
		require.NoError(t, err)
		assert.Empty(t, options.Accounts[0].SameAs)
		assert.Equal(t, "default", options.Accounts[1].SameAs)
		assert.Empty(t, options.Accounts[2].SameAs)
		assert.Equal(t, "b@example.com", options.Accounts[2].Identity.Label)

		limitTurn(t, c, factory.Last().Sink(), limited)
		require.Eventually(t, func() bool { return len(factory.Adapters()) == 2 && c.Idle() }, 5*time.Second, time.Millisecond)
		assert.Equal(t, "work", factory.Last().Account.Name)
		options, err = c.SettingOptions(context.Background())
		require.NoError(t, err)
		assert.NotNil(t, options.Accounts[1].LimitedUntil, "the limit is the login's")
		assert.Nil(t, options.Accounts[2].LimitedUntil)
	})
	t.Run("none is", func(t *testing.T) {
		c, factory, rec := startOnAccounts(t, newFakeAccounts(loginOf("default", "a"), loginOf("same", "a")), auto)
		limitTurn(t, c, factory.Last().Sink(), limited)
		require.Eventually(t, func() bool {
			return strings.Contains(strings.Join(rec.get().errors, "\n"), "The default and same accounts are signed in as the same user")
		}, 5*time.Second, time.Millisecond)
		assert.Len(t, factory.Adapters(), 1)
		assert.NotNil(t, c.LimitStop())
	})
}

// A login the agent waited for that is another account's isn't taken: the
// card asks for another at once, and the agent starts on that.
func TestDuplicateLoginIsAskedForAgain(t *testing.T) {
	ctx := waitCtx(t)
	clock, retry := loginClock(t)
	acc := newFakeAccounts(loginOf("default", "a"), accounts.Account{Name: "account-2"})
	login := func(a accounts.Account) {
		acc.mu.Lock()
		defer acc.mu.Unlock()
		acc.list[1] = a
	}
	c, factory, _ := start(t, func(a *nativetest.Adapter) {
		configurable(agentstate.Settings{Model: "fast"})(a)
		a.Ref = "session-1"
		if a.Account == nil || a.Account.Name == "default" {
			return
		}
		if list, _ := acc.List(); !list[1].SignedIn {
			a.StartErr = needsLogin("Codex", "codex login")
		}
	}, native.Config{Clock: clock, Accounts: acc, LoginRetryInterval: time.Minute})
	require.Eventually(t, func() bool { return c.SessionRef() == "session-1" }, 5*time.Second, time.Millisecond)
	require.NoError(t, c.ApplySettingsAndRelaunch(ctx, agentstate.Settings{Account: "account-2"}, relaunchPrepare(ctx)))
	retry.MustWait(ctx).Release()
	require.NotNil(t, c.LoginRequired())
	waiting := len(factory.Adapters())

	login(loginOf("account-2", "a"))
	clock.Advance(time.Minute).MustWait(ctx)
	retry.MustWait(ctx).Release()
	l := c.LoginRequired()
	require.NotNil(t, l)
	assert.Contains(t, l.Message, "You signed in as a@example.com, the same login as the default account")
	assert.Contains(t, l.Detail, "private window")
	assert.Equal(t, "codex login", l.Command)
	assert.Len(t, factory.Adapters(), waiting, "no agent starts on it")

	login(loginOf("account-2", "b"))
	clock.Advance(time.Minute).MustWait(ctx)
	require.Eventually(t, c.Idle, 5*time.Second, time.Millisecond)
	assert.Nil(t, c.LoginRequired())
	assert.Equal(t, "account-2", factory.Last().Account.Name)
	options, err := c.SettingOptions(ctx)
	require.NoError(t, err)
	assert.Equal(t, "b@example.com", options.Accounts[1].Title)
}

// An account signed in as someone else since its limit isn't limited.
func TestLimitGoesWithTheLogin(t *testing.T) {
	acc := newFakeAccounts(loginOf("default", "a"), loginOf("work", "b"))
	c, factory, _ := startOnAccounts(t, acc, native.Config{})
	limitTurn(t, c, factory.Last().Sink(), native.TurnResult{Error: "limit", AccountID: "a"})
	limited := func() bool {
		options, err := c.SettingOptions(context.Background())
		require.NoError(t, err)
		return options.Accounts[0].LimitedUntil != nil
	}
	assert.True(t, limited())
	acc.mu.Lock()
	acc.list[0] = loginOf("default", "c")
	acc.mu.Unlock()
	assert.False(t, limited())
}

func TestNoAutoSwitchWithoutThePolicy(t *testing.T) {
	clock := quartz.NewMock(t)
	c, factory, _ := startOnAccounts(t, threeAccounts(), native.Config{Clock: clock})
	limitTurn(t, c, factory.Last().Sink(), native.TurnResult{Error: "limit"})
	assert.Never(t, func() bool { return len(factory.Adapters()) > 1 }, 50*time.Millisecond, time.Millisecond)
	assert.Equal(t, map[string]time.Time{"default": clock.Now().Add(time.Hour)}, c.AccountLimits(), "an unknown reset counts an hour")
}

func TestAccountLogin(t *testing.T) {
	run := &native.AccountRun{Name: "work", Env: []string{"CLAUDE_CONFIG_DIR=/a b/work"}}
	login := run.Login(agentstate.LoginRequired{Message: "Not logged in.", Command: "claude auth login"}, "CLAUDE_CONFIG_DIR")
	assert.Equal(t, "CLAUDE_CONFIG_DIR='/a b/work' claude auth login", login.Command)
	assert.True(t, strings.HasSuffix(login.Message, "(account work)"))
	var none *native.AccountRun
	assert.Equal(t, "claude auth login", none.Login(agentstate.LoginRequired{Command: "claude auth login"}, "CLAUDE_CONFIG_DIR").Command)
}

// loginAccounts starts a conversation on default whose agent finds no
// login on spare unless loggedIn says so; block, if set, holds the start
// of an agent on work until it is closed.
func loginAccounts(t *testing.T, clock quartz.Clock, loggedIn *atomic.Bool, block chan struct{}) (*native.Conversation, *nativetest.Factory, *recorder) {
	t.Helper()
	c, factory, rec := start(t, func(a *nativetest.Adapter) {
		configurable(agentstate.Settings{PermissionMode: agentstate.PermissionModeBypass, Model: "fast", Effort: "low"})(a)
		a.Ref = "session-1"
		switch {
		case a.Account == nil:
		case a.Account.Name == "spare" && !loggedIn.Load():
			a.StartErr = needsLogin("Claude Code", "claude auth login")
		case a.Account.Name == "work" && block != nil:
			a.StartBlock = block
		}
	}, native.Config{Clock: clock, Accounts: threeAccounts(), LoginRetryInterval: time.Minute})
	require.Eventually(t, func() bool { return c.SessionRef() == "session-1" }, 5*time.Second, time.Millisecond)
	return c, factory, rec
}

// statusAccount is the account in the settings the observer was told last.
func statusAccount(rec *recorder) string {
	return rec.get().state.Settings.Account
}

func TestSwitchAccountAwayWhileWaitingForLogin(t *testing.T) {
	for _, to := range []string{"default", "work"} {
		t.Run(to, func(t *testing.T) {
			ctx := waitCtx(t)
			clock, retry := loginClock(t)
			var loggedIn atomic.Bool
			c, factory, rec := loginAccounts(t, clock, &loggedIn, nil)

			// To spare, which isn't signed in: the agent waits for its login.
			require.NoError(t, c.ApplySettingsAndRelaunch(ctx, agentstate.Settings{Account: "spare"}, relaunchPrepare(ctx)))
			retry.MustWait(ctx).Release()
			require.NotNil(t, c.LoginRequired())
			assert.Equal(t, "spare", c.Settings().Account, "the account it waits on")
			assert.Equal(t, "spare", statusAccount(rec))
			waiting := len(factory.Adapters())

			// Only the accounts can change now.
			options, err := c.SettingOptions(ctx)
			require.NoError(t, err)
			assert.Empty(t, options.Models)
			assert.Len(t, options.Accounts, 3)
			assert.ErrorIs(t, c.ApplySettings(ctx, agentstate.Settings{Model: "plain"}), native.ErrNotStarted)
			assert.ErrorIs(t, c.ApplySettings(ctx, agentstate.Settings{Account: to, Model: "plain"}), native.ErrNotStarted)
			require.NoError(t, c.ApplySettings(ctx, agentstate.Settings{Account: "spare"}), "the account it waits on")
			assert.Len(t, factory.Adapters(), waiting)

			require.NoError(t, c.ApplySettingsAndRelaunch(ctx, agentstate.Settings{Account: to}, relaunchPrepare(ctx)))
			assert.Nil(t, c.LoginRequired(), "the login was spare's")
			require.Eventually(t, c.Idle, 5*time.Second, time.Millisecond)
			last := factory.Last()
			assert.Equal(t, to, last.Account.Name)
			assert.Equal(t, "session-1", last.ResumeRef, "the same session")
			assert.Equal(t, to, c.Settings().Account)
			assert.Equal(t, to, statusAccount(rec))
			assert.Equal(t, to, rec.get().state.Stored.Settings.Account, "chosen")

			// The wait for spare's login ended with its timer: no start of it
			// follows.
			count := len(factory.Adapters())
			clock.Advance(time.Minute)
			assert.Never(t, func() bool { return len(factory.Adapters()) != count }, 100*time.Millisecond, 5*time.Millisecond)
			assert.Nil(t, c.LoginRequired())
		})
	}
}

func TestAccountSwitchShowsInTheStatusOnceAccepted(t *testing.T) {
	ctx := waitCtx(t)
	block := make(chan struct{})
	var loggedIn atomic.Bool
	c, factory, rec := loginAccounts(t, quartz.NewMock(t), &loggedIn, block)
	done := make(chan error, 1)
	go func() {
		done <- c.ApplySettingsAndRelaunch(ctx, agentstate.Settings{Account: "work"}, relaunchPrepare(ctx))
	}()
	// While the agent on work starts, the status says work already.
	require.Eventually(t, func() bool { return len(factory.Adapters()) == 2 && factory.Last().Sink() != nil }, 5*time.Second, time.Millisecond)
	assert.Equal(t, "work", statusAccount(rec))
	assert.Equal(t, "work", c.Settings().Account)
	close(block)
	require.NoError(t, <-done)
	assert.Equal(t, "work", statusAccount(rec))
}

func TestAccountSwitchRacesTheLoginWhileWaiting(t *testing.T) {
	for i := range 20 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			ctx := waitCtx(t)
			clock, retry := loginClock(t)
			var loggedIn atomic.Bool
			c, factory, rec := loginAccounts(t, clock, &loggedIn, nil)
			require.NoError(t, c.ApplySettingsAndRelaunch(ctx, agentstate.Settings{Account: "spare"}, relaunchPrepare(ctx)))
			retry.MustWait(ctx).Release()
			require.NotNil(t, c.LoginRequired())

			// The user signs spare in, and switches to work, at once.
			loggedIn.Store(true)
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				err := c.RetryLogin(ctx)
				if err != nil {
					assert.ErrorIs(t, err, native.ErrNoLoginRequired)
				}
			}()
			go func() {
				defer wg.Done()
				assert.NoError(t, c.ApplySettingsAndRelaunch(ctx, agentstate.Settings{Account: "work"}, relaunchPrepare(ctx)))
			}()
			wg.Wait()

			// Whichever came first, one agent is left open, on work, and
			// the status says so. The start RetryLogin began may have
			// created its adapter before the switch retired it, so the open
			// one needn't be the last made; a start the switch overtook
			// creates none.
			var live *nativetest.Adapter
			require.Eventually(t, func() bool {
				live = nil
				for _, a := range factory.Adapters() {
					if a.Closed() {
						continue
					}
					if live != nil {
						return false
					}
					live = a
				}
				return c.Idle() && live != nil && live.Sink() != nil
			}, 5*time.Second, time.Millisecond)
			assert.Equal(t, "work", live.Account.Name)
			assert.Nil(t, c.LoginRequired())
			assert.Equal(t, "work", c.Settings().Account)
			assert.Equal(t, "work", statusAccount(rec))
			// It is the agent the conversation uses.
			require.NoError(t, c.StartTurn(ctx, native.Input{Text: "hello"}))
			assert.Equal(t, []native.Input{{Text: "hello"}}, live.Turns())
		})
	}
}
