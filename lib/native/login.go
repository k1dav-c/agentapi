package native

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"sync"

	"github.com/coder/agentapi/lib/agentstate"
)

// setLoginLocked records that the agent waits for login and reports whether
// that is news. Observers only hear about changes.
func (c *Conversation) setLoginLocked(login agentstate.LoginRequired) bool {
	if c.login != nil && *c.login == login {
		return false
	}
	c.login = &login
	c.stateChangedLocked()
	return true
}

// clearLoginLocked records that the agent no longer waits for a login,
// and tells the observer if it did.
func (c *Conversation) clearLoginLocked() {
	if c.login != nil {
		c.login = nil
		c.stateChangedLocked()
	}
}

// localAccount returns the machine AgentAPI runs on and the user it runs
// as, which is where the user has to log the agent in.
var localAccount = sync.OnceValues(func() (host, username string) {
	host, _ = os.Hostname()
	if u, err := user.Current(); err == nil {
		username = u.Username
	}
	return host, username
})

// withLocalAccount fills in where to log in, unless the adapter said.
func withLocalAccount(login agentstate.LoginRequired) agentstate.LoginRequired {
	host, username := localAccount()
	if login.Host == "" {
		login.Host = host
	}
	if login.User == "" {
		login.User = username
	}
	return login
}

func loginErrorText(login agentstate.LoginRequired) string {
	where := ""
	if login.Host != "" && login.User != "" {
		where = fmt.Sprintf(" on %s as %s", login.Host, login.User)
	}
	return fmt.Sprintf("%s Run `%s` in a terminal%s; AgentAPI picks up the login by itself.", login.Message, login.Command, where)
}

// LoginRequired returns what the agent waits for to log in, or nil.
func (c *Conversation) LoginRequired() *agentstate.LoginRequired {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.login == nil {
		return nil
	}
	login := *c.login
	return &login
}

// RetryLogin checks again whether the user logged in. While the agent waits
// to start again it is started now; a start that is under way already is
// that check. If the agent lost its login while running, it is replaced by
// a new process that resumes the session.
func (c *Conversation) RetryLogin(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.login == nil {
		return ErrNoLoginRequired
	}
	if !c.runningLocked() {
		if c.life.phase.waiting() {
			c.endWaitLocked()
			c.stepLocked(evTimer{attempt: c.life.attempt})
		}
		return nil
	}
	return c.autoReplaceLocked(ReasonLogin, c.resumeLocked(), nil)
}
