package native

import (
	"fmt"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/hublogin"
)

// HubLogin is the hub's login token an agent without a login of its own
// starts on, from source: nil without one, and for an account other than
// default, whose own login the user makes. refused is the one the agent's
// service refused lately, which it isn't started on again yet.
func (r *AccountRun) HubLogin(source *hublogin.Source) (login, refused *hublogin.Login) {
	if r != nil && r.Name != accounts.Default {
		return nil, nil
	}
	return source.Take()
}

// RefusedHubLogin is l for an agent whose service refused the hub's login
// token.
func RefusedHubLogin(l agentstate.LoginRequired, login *hublogin.Login) agentstate.LoginRequired {
	l.Message = fmt.Sprintf("%s didn't accept the login token %q this machine got from the hub.", l.Agent, login.Name)
	l.Detail = "Replace the token in the hub's settings, under Accounts, or log in on this machine: its own login comes first."
	return l
}

// HubLoginIdentity is the account of an agent on the hub's login token
// whose CLI doesn't say whose it is: the token's name.
func HubLoginIdentity(agent string, login *hublogin.Login) *agentstate.AccountIdentity {
	if login == nil {
		return nil
	}
	return agentstate.NewAccountIdentity(agent, agentstate.AccountID(agent, "hub-login", login.ID), "", login.Name, "")
}
