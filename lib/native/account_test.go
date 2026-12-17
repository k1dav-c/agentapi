package native_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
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
		{Name: "default", SignedIn: true},
		{Name: "spare", SignedIn: false},
		{Name: "work", SignedIn: true, LimitedUntil: &resets},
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
	native.ReportUsage(factory.Last().Sink(), agentstate.AgentUsage{RateLimits: []agentstate.RateLimit{{ID: "five_hour", UsedPercent: &full}}})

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
