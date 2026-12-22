package native

import (
	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/transcript"
)

// sink is the Sink handed to the adapter of one attempt.
type sink struct {
	c       *Conversation
	attempt int
}

var (
	_ Sink         = (*sink)(nil)
	_ SettingsSink = (*sink)(nil)
	_ UsageSink    = (*sink)(nil)
)

// update runs f with the conversation locked, unless the sink's adapter was
// replaced.
func (s *sink) update(f func(c *Conversation)) {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	if s.attempt == s.c.life.attempt {
		f(s.c)
	}
}

func (s *sink) TurnStarted() {
	s.update(func(c *Conversation) {
		c.turnActive = true
		c.unconfirmedTurn = false
		c.cfg.Emitter.EmitStatus(c.statusLocked())
	})
}

func (s *sink) TurnCompleted(result TurnResult) {
	s.update(func(c *Conversation) { c.turnCompletedLocked(result) })
}

// turnCompletedLocked ends the turn with result.
func (c *Conversation) turnCompletedLocked(result TurnResult) {
	c.turnActive = false
	c.unconfirmedTurn = false
	c.messages.endAgentMessage()
	c.expireRequestsLocked(false)
	continued := c.continues
	c.continues = hold{}
	switch {
	case result.StopReason == StopReasonLimited:
		// The limit stop shows what the agent said.
		c.limitStoppedLocked(result, continued.kind() == HoldLimit && !continued.switched)
		c.accountLimitedLocked(result.AccountID)
	case result.StopReason == StopReasonTransient && c.retryLocked(result, continued.retried()+1):
		// The retry wait warns of the failure.
	case result.StopReason == StopReasonTransient:
		c.cfg.Emitter.EmitError(retriesOutText(result, continued.retried()), conv.ErrorLevelError)
	case result.Error != "":
		c.cfg.Emitter.EmitError(result.Error, conv.ErrorLevelError)
	}
	if provesLogin(result) {
		c.clearLoginLocked()
		c.accountWorksLocked()
	}
	c.cfg.Emitter.EmitStatus(c.statusLocked())
	// A switch that failed during the turn recovers now.
	c.stepLocked(evRecover{})
}

// provesLogin reports whether a turn that ended with result shows that the
// agent is logged in: the model answered. An interrupted turn may not have
// got that far, and a message the agent handled itself didn't need it.
func provesLogin(result TurnResult) bool {
	if result.Error != "" {
		return false
	}
	switch result.StopReason {
	case StopReasonEndTurn, StopReasonMaxTokens:
		return true
	case StopReasonInterrupted, StopReasonHandled, StopReasonError, StopReasonLimited, StopReasonTransient:
	}
	return false
}

func (s *sink) RichMessage(msg transcript.RichMessage) {
	// The adapter may change its message once the call returns; the
	// observer keeps (and changes) this copy.
	msg = msg.Clone()
	if prepare := s.c.cfg.PrepareRichMessage; prepare != nil {
		prepare(&msg)
	}
	s.update(func(c *Conversation) {
		c.cfg.Observer.RichMessage(msg)
		if msg.Role == "assistant" && c.messages.addRich(msg) {
			c.cfg.Emitter.EmitMessages(c.messages.snapshot())
		}
	})
}

func (s *sink) SessionEvents(events []transcript.SessionEvent) {
	s.update(func(c *Conversation) { c.cfg.Observer.SessionEvents(events) })
}

func (s *sink) RequestOpened(req agentstate.Request) {
	s.update(func(c *Conversation) {
		c.cfg.Observer.RequestUpdated(c.requests.open(req))
		c.cfg.Emitter.EmitStatus(c.statusLocked())
	})
}

func (s *sink) RequestClosed(id string) {
	s.update(func(c *Conversation) {
		if r := c.requests.find(id); r != nil {
			c.closeRequestLocked(r, agentstate.RequestStatusWithdrawn, closedCapability(r.Kind))
			c.cfg.Emitter.EmitStatus(c.statusLocked())
		}
	})
}

func (s *sink) LoginRequired(login agentstate.LoginRequired) {
	login = withLocalAccount(login)
	s.update(func(c *Conversation) {
		if c.setLoginLocked(login) {
			c.cfg.Emitter.EmitError(loginErrorText(login), conv.ErrorLevelError)
		}
	})
}

func (s *sink) UsageChanged(usage agentstate.AgentUsage) {
	s.update(func(c *Conversation) { c.setUsageLocked(usage) })
}

func (s *sink) SettingsChanged(settings agentstate.Settings) {
	s.update(func(c *Conversation) { c.agentSettingsLocked(settings) })
}

func (s *sink) SessionName(name string) {
	s.update(func(c *Conversation) { c.cfg.Observer.SessionName(name) })
}

func (s *sink) SessionRef(ref string) {
	s.update(func(c *Conversation) {
		c.sessionRef = ref
		c.forking = false
		c.cfg.Observer.SessionRef(ref)
		c.reportProviderLocked()
	})
}

func (s *sink) Error(message string, level conv.ErrorLevel) {
	s.update(func(c *Conversation) {
		if !c.runningLocked() {
			// While the agent waits for a login it is started again every
			// few seconds; what a start reports again was shown already.
			if c.life.loginCheck && c.startErrors[message] {
				c.cfg.Logger.Debug("Agent message while it waits for a login", "message", message)
				return
			}
			if c.startErrors == nil {
				c.startErrors = make(map[string]bool)
			}
			c.startErrors[message] = true
		}
		c.cfg.Emitter.EmitError(message, level)
	})
}
