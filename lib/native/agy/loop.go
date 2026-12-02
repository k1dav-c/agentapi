package agy

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/coder/agentapi/lib/agentlog"
	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agentio"
	"github.com/coder/agentapi/lib/native/jsonrpc"
	"github.com/coder/agentapi/lib/transcript"
)

// loopState is what the event loop keeps between lines.
type loopState struct {
	sink native.Sink
	cwd  string
	// loading is set while session/load replays the session.
	loading bool
	// sessionID is the session the events belong to.
	sessionID string

	// turn is the turn reported started, or 0 between turns.
	turn int
	// msg is the assistant message being streamed, nil before the first
	// chunk of the turn and after a tool call ended it.
	msg *assistantMessage
	// tools are the turn's tool calls, by ID.
	tools map[string]*toolCall
	// nextMsg numbers the messages the adapter made (newID).
	nextMsg int
	// throttle holds back the snapshots of messages that stream.
	throttle *agentio.Throttle[string]
	// interrupt runs from when the adapter sent session/cancel.
	interrupt agentio.InterruptDeadline
	// loginReported: the sink was told the login is missing, this turn.
	loginReported bool
	// usage is what the adapter reported last: the context, and the
	// account's limits (quota.go).
	usage agentstate.AgentUsage
}

func (a *Adapter) newLoopState(sink native.Sink) loopState {
	return loopState{
		sink:      sink,
		cwd:       a.cfg.CWD,
		tools:     make(map[string]*toolCall),
		throttle:  agentio.NewThrottle[string](a.clock, snapshotInterval),
		interrupt: agentio.NewInterruptDeadline(a.clock, a.interruptTimeout),
	}
}

// handleRecord handles a line of Antigravity CLI's output on the event loop.
func (a *Adapter) handleRecord(line []byte) {
	a.handleLine(line)
	if a.lineHandled != nil {
		a.lineHandled()
	}
}

// nextWake returns when the loop has to act without output: to send a
// snapshot the throttle held back, or to end an interrupted turn
// Antigravity CLI didn't end.
func (a *Adapter) nextWake() time.Time {
	return agentio.Earliest(a.loop.throttle.Next(), a.loop.interrupt.Next())
}

// wake sends the snapshots the throttle held back, and ends an interrupted
// turn Antigravity CLI didn't end in time.
func (a *Adapter) wake() {
	a.flushThrottled(false)
	if a.loop.interrupt.Due() {
		a.loop.interrupt.Stop()
		a.log.Warn("Antigravity CLI didn't end the cancelled turn; ending it here")
		a.endTurn(native.TurnResult{StopReason: native.StopReasonInterrupted})
	}
}

// post runs fn on the event loop, unless the loop has stopped.
func (a *Adapter) post(fn func()) {
	_ = a.host.Post(context.Background(), fn)
}

// runOnLoop runs fn on the event loop and waits for it. It returns false
// if the loop stopped without running it.
func (a *Adapter) runOnLoop(fn func()) bool {
	return a.host.RunOnLoop(fn)
}

// handleExit fails what waits on Antigravity CLI once its stdout closed,
// and finishes the messages of a running turn. The turn isn't reported
// ended: the conversation ends it when Wait returns, and reports the exit.
func (a *Adapter) handleExit() {
	a.mu.Lock()
	a.exited = true
	a.permissions = make(map[string]*permission)
	a.mu.Unlock()
	a.rpc.Close(errExited)
	if _, _, ok := a.stopTurn(); ok {
		a.finishMessage()
		a.finishTools()
		a.loop.turn = 0
	}
	a.flushThrottled(true)
	a.log.Info("Antigravity CLI closed its output")
}

func (a *Adapter) handleLine(line []byte) {
	var msg jsonrpc.Message
	if _, err := agentio.Decode(line, &msg); err != nil {
		a.log.Warn("Antigravity CLI wrote a line that is not JSON", "error", err)
		return
	}
	switch {
	case msg.Method != "" && len(msg.ID) > 0:
		a.handleRequest(msg)
	case msg.Method != "":
		a.handleNotification(msg)
	case len(msg.ID) > 0:
		a.handleResponse(msg)
	default:
		a.drift.Unexpected("a message that is neither request nor response")
	}
}

// handleResponse hands a response to the request with its id.
func (a *Adapter) handleResponse(msg jsonrpc.Message) {
	id, err := strconv.ParseInt(string(msg.ID), 10, 64)
	if err != nil {
		a.drift.Unexpected("a response to a request the adapter didn't make", "id", string(msg.ID))
		return
	}
	if !a.rpc.Resolve(id, jsonrpc.Reply{Result: msg.Result, Err: msg.Error}) {
		a.log.Debug("Antigravity CLI answered a request nobody waits for", "id", id)
	}
}

// handleRequest handles a request of Antigravity CLI. The adapter offers no
// file system or terminal, so only approvals are expected.
func (a *Adapter) handleRequest(msg jsonrpc.Message) {
	switch msg.Method {
	case "session/request_permission":
		if p, ok := decodeParams[permissionParams](a, msg.Method, msg.Params); ok {
			a.openPermission(msg.ID, p)
			return
		}
		a.answer(msg.ID, nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "invalid params"})
	default:
		a.drift.Unknown(msg.Method)
		a.answer(msg.ID, nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "method not found: " + msg.Method})
	}
}

// answer answers a request of Antigravity CLI, from the loop.
func (a *Adapter) answer(id json.RawMessage, result any, err *jsonrpc.Error) {
	a.rpc.RespondAsync(id, result, err, a.log)
}

func (a *Adapter) handleNotification(msg jsonrpc.Message) {
	if msg.Method != "session/update" {
		a.drift.Unknown(msg.Method)
		return
	}
	n, ok := decodeParams[sessionNotification](a, msg.Method, msg.Params)
	if !ok {
		return
	}
	if a.loop.loading {
		// A message of the session being loaded.
		return
	}
	u, ok := decodeParams[sessionUpdate](a, "session/update update", n.Update)
	if !ok {
		return
	}
	a.handleUpdate(u)
}

func (a *Adapter) handleUpdate(u sessionUpdate) {
	switch u.SessionUpdate {
	case "agent_message_chunk", "agent_thought_chunk":
		var block contentBlock
		if a.drift.Decode(u.SessionUpdate+" content", u.Content, &block) != nil || block.Type != "text" {
			return
		}
		a.ensureTurn()
		a.addChunk(u.SessionUpdate == "agent_thought_chunk", block.Text, u.Meta != nil && u.Meta.Reset)
	case "tool_call", "tool_call_update":
		a.ensureTurn()
		a.updateTool(u)
	case "usage_update":
		if u.Used != nil && u.Size != nil && *u.Size > 0 {
			a.loop.usage.Context = &agentstate.ContextUsage{Used: *u.Used, Size: *u.Size}
			native.ReportUsage(a.loop.sink, a.loop.usage)
		}
	case "current_mode_update":
		a.mu.Lock()
		a.modeID = u.CurrentModeID
		if !a.skipsPermissions && (u.CurrentModeID == "plan" || u.CurrentModeID == "auto") {
			// agy planning, or reviewing on its own: the adapter no longer
			// approves for it.
			a.bypass = false
		}
		a.mu.Unlock()
		native.ReportSettings(a.loop.sink, a.Settings())
	case "config_option_update":
		if u.ConfigOptions != nil {
			a.mu.Lock()
			a.setConfig(u.ConfigOptions)
			a.mu.Unlock()
			native.ReportSettings(a.loop.sink, a.Settings())
		}
	case "session_info_update":
		if u.Title != nil && *u.Title != "" {
			a.loop.sink.SessionName(*u.Title)
		}
	case "user_message_chunk", "available_commands_update", "plan":
		a.log.Debug("Antigravity CLI update", "type", u.SessionUpdate)
	default:
		a.drift.Unknown(u.SessionUpdate)
	}
}

// handleOpened reports the session that opened.
func (a *Adapter) handleOpened(sessionID string) {
	a.loop.sessionID = sessionID
	a.loop.sink.SessionRef(sessionID)
	content := fmt.Sprintf("session started: %s (agy)", a.loop.cwd)
	a.loop.sink.SessionEvents([]transcript.SessionEvent{
		agentlog.NewEvent("system", agentlog.Ptr("system"), &content, a.clock.Now(), agentlog.Ptr(sessionID), agentlog.Ptr(sessionID)),
	})
	native.ReportSettings(a.loop.sink, a.Settings())
	a.readQuota()
}

func (a *Adapter) isTurnActive() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.turnActive
}

// isCurrentTurn reports whether turn is the one running.
func (a *Adapter) isCurrentTurn(turn int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.turnActive && a.turnSeq == turn
}

// ensureTurn reports the running turn started, with its user message, if
// it wasn't: Antigravity CLI may stream before StartTurn's post ran.
func (a *Adapter) ensureTurn() {
	a.mu.Lock()
	turn, active, input := a.turnSeq, a.turnActive, a.prompt
	a.mu.Unlock()
	if active {
		a.startTurn(turn, input)
	}
}

// beginTurn reports turn started, unless it ended or was reported.
func (a *Adapter) beginTurn(turn int) {
	a.mu.Lock()
	current, input := a.turnActive && a.turnSeq == turn, a.prompt
	a.mu.Unlock()
	if current {
		a.startTurn(turn, input)
	}
}

func (a *Adapter) startTurn(turn int, input native.Input) {
	if a.loop.turn == turn {
		return
	}
	a.loop.turn = turn
	a.loop.msg = nil
	a.loop.tools = make(map[string]*toolCall)
	a.loop.loginReported = false
	a.loop.sink.TurnStarted()
	a.emitFinal(userMessage(a.newID("user"), input.Text, a.clock.Now()))
}

// promptDone handles the response to prompt, of turn: the end of the
// turn, unless a steer took over the turn (steerDone).
func (a *Adapter) promptDone(turn, prompt int, r jsonrpc.Reply, _ error) {
	if !a.isCurrentTurn(turn) {
		a.log.Debug("Antigravity CLI answered the prompt of a turn that ended")
		return
	}
	if a.steerDone(prompt, r) {
		return
	}
	a.startTurn(turn, a.currentPrompt())
	result := native.TurnResult{StopReason: native.StopReasonEndTurn}
	if r.Err != nil {
		result.StopReason = native.StopReasonError
		result.Error = r.Err.Message
		if result.Error == "" {
			result.Error = r.Err.Error()
		}
		auth := isLoginError(r.Err)
		if auth {
			a.reportLogin()
		}
		status := 0
		if r.Err.Code >= 400 && r.Err.Code < 600 {
			status = r.Err.Code
		}
		native.ClassifyFailure(&result, native.FailureHints{
			Limit:     isLimitError(result.Error),
			Auth:      auth,
			Transient: native.IsTransientStatus(status) || native.IsTransientError(result.Error),
			APIStatus: status,
		})
		a.endTurn(result)
		return
	}
	var res promptResult
	_ = a.drift.Decode("session/prompt result", r.Result, &res)
	switch res.StopReason {
	case "end_turn", "":
	case "cancelled":
		result.StopReason = native.StopReasonInterrupted
	case "max_tokens":
		result.StopReason = native.StopReasonMaxTokens
	case "max_turn_requests":
		result.StopReason = native.StopReasonError
		result.Error = "Antigravity CLI stopped the turn: it reached its limit of model calls, or saw the model repeat itself"
	case "refusal":
		result.StopReason = native.StopReasonError
		result.Error = "The model refused to continue"
	default:
		a.drift.Unexpected("an unknown stop reason", "stop_reason", res.StopReason)
	}
	if res.Usage != nil && a.loop.msg != nil {
		a.loop.msg.usage = &transcript.Usage{
			InputTokens:          max(res.Usage.InputTokens-res.Usage.CachedReadTokens, 0),
			OutputTokens:         res.Usage.OutputTokens,
			CacheReadInputTokens: res.Usage.CachedReadTokens,
		}
	}
	a.endTurn(result)
}

// steerDone handles the response to a prompt a steer follows or to a
// steer agy refused, and reports whether it was one. agy answers the
// prompt before a steer it took with end_turn: the steer's message joins
// the turn, whose end its own response brings.
func (a *Adapter) steerDone(prompt int, r jsonrpc.Reply) bool {
	a.mu.Lock()
	if s := a.steers[prompt]; s != nil && r.Err == nil {
		// agy took the steer.
		delete(a.steers, prompt)
		a.prompt = s.input
		a.mu.Unlock()
		a.finishMessage()
		a.emitFinal(userMessage(a.newID("user"), s.input.Text, a.clock.Now()))
		s.done <- nil
		return true
	}
	for before, s := range a.steers {
		if s.prompt == prompt && r.Err != nil {
			// agy refused the steer; the prompt before still runs.
			delete(a.steers, before)
			a.livePrompt = before
			a.mu.Unlock()
			s.done <- fmt.Errorf("agy didn't take the message: %w", r.Err)
			return true
		}
	}
	superseded := prompt != a.livePrompt
	a.mu.Unlock()
	if superseded {
		a.log.Debug("Antigravity CLI answered a prompt a steer followed", "prompt", prompt)
	}
	return superseded
}

func (a *Adapter) currentPrompt() native.Input {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.prompt
}

// endTurn reports the end of the running turn, once.
func (a *Adapter) endTurn(result native.TurnResult) {
	turn, interrupted, ok := a.stopTurn()
	if !ok {
		return
	}
	if interrupted && result.StopReason != native.StopReasonError {
		result = native.TurnResult{StopReason: native.StopReasonInterrupted}
	}
	// A turn that ended before anything showed it began.
	a.startTurn(turn, a.currentPrompt())
	a.finishMessage()
	a.finishTools()
	// The conversation expires the requests of the turn.
	a.cancelPermissions(false)
	a.loop.turn = 0
	a.loop.sink.TurnCompleted(result)
	a.readQuota()
}

// stopTurn ends the running turn on the adapter's side: the steers that
// wait fail and Close stops waiting. It returns the turn and whether it
// was interrupted, and false without a running turn.
func (a *Adapter) stopTurn() (turn int, interrupted, ok bool) {
	a.mu.Lock()
	if !a.turnActive {
		a.mu.Unlock()
		return 0, false, false
	}
	turn, interrupted = a.turnSeq, a.interrupted
	a.turnActive = false
	a.interrupted = false
	ended := a.turnEnded
	steers := a.steers
	a.steers = nil
	a.mu.Unlock()
	for _, s := range steers {
		s.done <- native.ErrNoActiveTurn
	}
	if ended != nil {
		close(ended)
	}
	a.loop.interrupt.Stop()
	return turn, interrupted, true
}

// reportLogin tells the sink the login is missing, once per turn.
func (a *Adapter) reportLogin() {
	if a.loop.loginReported {
		return
	}
	a.loop.loginReported = true
	a.loop.sink.LoginRequired(loginHint)
}

// newID returns a message ID no earlier adapter gave out.
func (a *Adapter) newID(kind string) string {
	a.loop.nextMsg++
	return fmt.Sprintf("%s-%s-%d", a.idPrefix, kind, a.loop.nextMsg)
}

// emitThrottled sends message id, which is still changing, at most once
// per interval; its latest state is sent when the interval ends (see
// wake).
func (a *Adapter) emitThrottled(id string, build func() (transcript.RichMessage, bool)) {
	if msg, ok := a.loop.throttle.Changed(id, build); ok {
		a.loop.sink.RichMessage(msg)
	}
}

// flushThrottled sends the states that waited for the end of their
// interval: those whose interval is over, or all of them with force.
func (a *Adapter) flushThrottled(force bool) {
	for _, msg := range a.loop.throttle.Flush(force) {
		a.loop.sink.RichMessage(msg)
	}
}

// emitFinal sends the final state of a message and its timeline events,
// dropping any snapshot still waiting.
func (a *Adapter) emitFinal(msg transcript.RichMessage) {
	a.loop.throttle.Forget(msg.MessageID)
	a.loop.sink.RichMessage(msg)
	if events := messageEvents(a.loop.sessionID, msg); len(events) > 0 {
		a.loop.sink.SessionEvents(events)
	}
}

// messageEvents returns the timeline events of a message.
func messageEvents(sessionID string, msg transcript.RichMessage) []transcript.SessionEvent {
	session := agentlog.Optional(sessionID)
	role := agentlog.Ptr(msg.Role)
	source := agentlog.Optional(msg.MessageID)
	var events []transcript.SessionEvent
	for _, block := range msg.Content {
		switch block.Type {
		case "text":
			events = append(events, agentlog.NewEvent("text", role, agentlog.Ptr(block.Text), msg.Timestamp, session, source))
		case "thinking":
			events = append(events, agentlog.NewEvent("thinking", role, agentlog.Ptr(block.Thinking), msg.Timestamp, session, source))
		case "tool_use":
			event := agentlog.NewEvent("tool_call", role, nil, msg.Timestamp, session, source)
			event.ToolName = agentlog.Optional(block.ToolName)
			event.ToolInput = agentlog.NormalizeJSON(block.ToolInput)
			event.ToolUseID = agentlog.Optional(block.ToolUseID)
			events = append(events, event)
		case "tool_result":
			event := agentlog.NewEvent("tool_result", role, agentlog.Ptr(block.Text), msg.Timestamp, session, source)
			event.ToolUseID = agentlog.Optional(block.ToolUseID)
			events = append(events, event)
		}
	}
	return events
}
