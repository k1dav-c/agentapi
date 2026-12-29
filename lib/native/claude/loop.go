package claude

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"time"

	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agentio"
	"github.com/coder/agentapi/lib/transcript"
)

// outputClosed sends the snapshots the throttle held back, fails the
// control requests still waiting for an answer and forgets the permission
// requests: the CLI is gone.
func (a *Adapter) outputClosed() {
	a.sendRich(a.parser.flushAll())
	a.mu.Lock()
	a.requests = make(map[string]*pendingRequest)
	a.mu.Unlock()
	a.calls.Close(errExited)
}

// nextWake returns when the read loop has to act without output from the
// CLI, or the zero time.
func (a *Adapter) nextWake() time.Time {
	return agentio.Earliest(a.parser.nextFlush(), a.interrupt.Next())
}

// wake sends the snapshots the throttle held back, and ends an interrupted
// turn the CLI didn't end in time: the CLI may never confirm an interrupt
// (no result, or no "idle").
func (a *Adapter) wake() {
	a.sendRich(a.parser.flush())
	if !a.interrupt.Due() {
		return
	}
	a.log.Warn("Claude Code did not end the interrupted turn; ending it here")
	a.sendRich(a.parser.endTurn())
	a.endTurn()
}

func (a *Adapter) handleLine(line []byte) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' {
		// Some builds print diagnostics on stdout.
		a.log.Debug("Ignoring non-JSON output from Claude Code", "line", string(line[:min(len(line), 200)]))
		return
	}
	var f frame
	changed, err := agentio.Decode(line, &f)
	if err != nil {
		// The line isn't logged: it can hold the user's prompt.
		a.log.Warn("Failed to parse Claude Code output", "error", err)
		return
	}
	a.drift.Changed(f.Type, changed)
	switch f.Type {
	case "control_response":
		a.handleControlResponse(&f)
	case "control_request":
		a.handleControlRequest(&f)
	case "control_cancel_request":
		a.mu.Lock()
		_, ok := a.requests[f.RequestID]
		delete(a.requests, f.RequestID)
		a.mu.Unlock()
		if ok {
			a.sink.RequestClosed(f.RequestID)
		}
	case "system":
		a.handleSystem(&f)
	case "stream_event":
		a.sendRich(a.parser.streamEvent(&f))
	case "assistant":
		a.turnActivity()
		if stringField(f.Error) == "authentication_failed" {
			a.mu.Lock()
			a.turn.authFailed = true
			a.mu.Unlock()
		}
		msgs, events := a.parser.assistant(&f)
		a.sendRich(msgs)
		a.sendEvents(events)
	case "user":
		msgs, events := a.parser.user(&f)
		a.sendRich(msgs)
		a.sendEvents(events)
	case "result":
		a.handleResult(&f)
	case "rate_limit_event":
		a.handleRateLimit(f.RateLimitInfo)
	default:
		if !ignoredFrames[f.Type] {
			a.drift.Unknown(f.Type)
		}
	}
}

// ignoredFrames are the frames Claude Code sends that the adapter has no
// use for.
var ignoredFrames = map[string]bool{
	"keep_alive":                   true,
	"command_lifecycle":            true,
	"tool_progress":                true,
	"tool_use_summary":             true,
	"auth_status":                  true,
	"prompt_suggestion":            true,
	"streamlined_text":             true,
	"streamlined_tool_use_summary": true,
}

func (a *Adapter) sendRich(msgs []transcript.RichMessage) {
	for _, m := range msgs {
		a.sink.RichMessage(m)
	}
}

func (a *Adapter) sendEvents(events []transcript.SessionEvent) {
	if len(events) > 0 {
		a.sink.SessionEvents(events)
	}
}

func (a *Adapter) handleSystem(f *frame) {
	switch f.Subtype {
	case "init":
		// The CLI starts a turn.
		a.turnActivity()
		if f.SessionID != "" {
			a.parser.sessionID = f.SessionID
		}
		if modeChanged, modelChanged := a.modeChanged(f.PermissionMode), a.modelRan(f.Model); modeChanged || modelChanged {
			a.reportSettings()
		}
		a.mu.Lock()
		prompt := a.prompt
		a.prompt = ""
		a.mu.Unlock()
		if f.SessionID == "" {
			break
		}
		newSession := f.SessionID != a.reportedRef
		if newSession {
			// A session started by AgentAPI or /clear can be resumed once
			// it has a turn.
			a.titles.Invalidate()
			a.topic.Reset("")
			a.reportedRef = f.SessionID
			a.sink.SessionRef(f.SessionID)
		}
		if title := a.topic.Observe(prompt); title != "" {
			a.renameSession(title)
		} else if newSession && prompt != "" {
			revision := a.titles.Revision()
			go a.requestTitle(prompt, func(title string) {
				if a.titles.Revision() == revision {
					a.sink.SessionName(title)
				}
			})
		}
	case "session_state_changed":
		a.mu.Lock()
		a.sessionStates = true
		a.mu.Unlock()
		switch f.State {
		case "running":
			a.turnActivity()
		case "idle":
			a.endTurn()
		}
	case "status":
		// Also sent when the permission mode changed: by a switch, or by
		// an approved plan.
		if a.modeChanged(f.PermissionMode) {
			a.reportSettings()
		}
	case "session_title_changed":
		if f.Title != "" && (a.reportedRef == "" || f.SessionID == "" || f.SessionID == a.reportedRef) {
			a.sink.SessionName(f.Title)
		}
	case "task_started":
		a.sendRich(a.parser.taskStarted(f))
	case "task_notification":
		a.sendRich(a.parser.taskNotification(f))
	case "api_retry":
		a.sink.Error("Claude Code is retrying a failed API request", conv.ErrorLevelWarning)
	}
}

// turnActivity starts a turn if none is reported yet: the CLI works on a
// prompt it was sent or on one it started itself (after a background task
// finished).
func (a *Adapter) turnActivity() {
	a.mu.Lock()
	start := a.turn.phase != turnRunning
	a.beginTurnLocked(turnRunning)
	a.mu.Unlock()
	if start {
		a.sink.TurnStarted()
	}
}

// beginTurnLocked moves the turn to phase; a turn that begins gets the
// channel endTurnLocked closes. Caller holds a.mu.
func (a *Adapter) beginTurnLocked(phase turnPhase) {
	if a.turn.phase == turnIdle {
		a.turn.ended = make(chan struct{})
	}
	a.turn.phase = phase
}

// endTurnLocked clears the turn and returns what it was. Caller holds
// a.mu.
func (a *Adapter) endTurnLocked() turnState {
	turn := a.turn
	if turn.ended != nil {
		close(turn.ended)
	}
	a.turn = turnState{}
	return turn
}

func (a *Adapter) handleResult(f *frame) {
	a.sendRich(a.parser.endTurn())
	a.cacheUsed(f.Usage)
	limited := a.limitReached()
	a.mu.Lock()
	result := turnResult(f, a.turn.interrupted)
	inTurn := a.turn.phase != turnIdle
	started := a.started
	byResult := !a.sessionStates
	authFailed := a.turn.authFailed
	status, transient := transientFailure(f)
	native.ClassifyFailure(&result, native.FailureHints{
		Limit:     limited || native.IsLimitError(result.Error),
		Auth:      authFailed || authFailure(f),
		Transient: transient,
		APIStatus: status,
	})
	if result.StopReason == native.StopReasonLimited {
		if a.identity != nil {
			result.AccountID = a.identity.ID
		}
		if text := stringField(f.Result); text != "" {
			// Claude Code's own words, e.g. You've hit your limit ·
			// resets 3pm.
			result.Error = text
		}
	}
	var replaced *native.TurnResult
	if inTurn {
		replaced, a.turn.result = a.turn.result, &result
	}
	a.mu.Unlock()
	if result.Error != "" && (authFailed || authFailure(f)) {
		// Reported before the turn ends, so the failed turn doesn't look
		// like the end of the problem.
		a.cfg.HubLogin.Refused(a.hubLogin)
		a.sink.LoginRequired(a.loginHint())
	}
	switch {
	case !inTurn:
		// A result outside a turn ends nothing; an error in it is still
		// worth showing.
		if result.Error != "" && started {
			a.sink.Error(result.Error, conv.ErrorLevelError)
		}
		return
	case replaced != nil && replaced.Error != "":
		// With session state events a turn can have several results, and
		// only the last one ends it: an earlier failure is shown now.
		a.sink.Error(replaced.Error, conv.ErrorLevelError)
	}
	if byResult {
		a.endTurn()
	}
}

// turnResult classifies a result frame. interrupted says the user
// interrupted the turn.
func turnResult(f *frame, interrupted bool) native.TurnResult {
	switch {
	case f.TerminalReason == "aborted_streaming" || f.TerminalReason == "aborted_tools":
		return native.TurnResult{StopReason: native.StopReasonInterrupted}
	case f.Subtype == "success" && !f.IsError:
		if f.StopReason != nil && native.StopReason(*f.StopReason) == native.StopReasonMaxTokens {
			return native.TurnResult{StopReason: native.StopReasonMaxTokens}
		}
		return native.TurnResult{StopReason: native.StopReasonEndTurn}
	case interrupted && f.Subtype == "error_during_execution":
		return native.TurnResult{StopReason: native.StopReasonInterrupted}
	}
	var details []string
	for _, e := range f.Errors {
		if e != "" && !strings.HasPrefix(e, "[ede_diagnostic]") {
			details = append(details, e)
		}
	}
	if text := stringField(f.Result); text != "" && len(details) == 0 {
		details = append(details, text)
	}
	reason := f.Subtype
	if reason == "success" {
		// A "success" with is_error: the terminal reason (e.g. api_error)
		// says what failed.
		reason = f.TerminalReason
	}
	msg := "Claude Code: the turn failed"
	if reason != "" {
		msg += " (" + reason + ")"
	}
	if status := strings.TrimSpace(string(f.APIErrorStatus)); status != "" && status != "null" {
		msg += ", API status " + status
	}
	if len(details) > 0 {
		msg += ": " + strings.Join(details, "; ")
	}
	return native.TurnResult{StopReason: native.StopReasonError, Error: msg}
}

// transientFailure reports whether a failed result is an upstream error
// that may pass, which AgentAPI tries again (Claude Code retried it
// already): an HTTP 5xx or 429, or an error worded as one (Claude Code's
// "API Error: 502 … server-side issue", overloaded, a timeout). status is
// the API's, 0 when the result doesn't say.
func transientFailure(f *frame) (status int, ok bool) {
	status, _ = strconv.Atoi(strings.TrimSpace(string(f.APIErrorStatus)))
	switch {
	case native.IsTransientStatus(status):
		return status, true
	case status != 0:
		// A 400, say: the same request fails again.
		return status, false
	}
	if text := stringField(f.Result); native.IsTransientError(text) {
		return status, true
	}
	return status, slices.ContainsFunc(f.Errors, native.IsTransientError)
}

// endTurn reports the end of the current turn, if one was sent or started.
// It runs in the read loop.
func (a *Adapter) endTurn() {
	a.interrupt.Stop()
	a.mu.Lock()
	turn := a.endTurnLocked()
	active := turn.phase != turnIdle
	result := native.TurnResult{StopReason: native.StopReasonEndTurn}
	if turn.interrupted {
		result.StopReason = native.StopReasonInterrupted
	}
	if turn.result != nil {
		result = *turn.result
	}
	// The CLI withdraws its requests when a turn ends.
	a.requests = make(map[string]*pendingRequest)
	a.mu.Unlock()
	if active {
		a.sink.TurnCompleted(result)
		// Not in the read loop: a write can wait for the CLI.
		go a.readContextUsage()
		go a.readRateLimits()
	}
}
