package agy

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/coder/agentapi/lib/agentlog"
	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agentio"
	"github.com/coder/agentapi/lib/native/jsonrpc"
	"github.com/coder/agentapi/lib/transcript"
)

// loopState is what the event loop keeps between lines.
type loopState struct {
	cwd string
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
	// loginReported: the sink was told the login is missing, this turn.
	loginReported bool
	// usage is what the adapter reported last: the context, and the
	// account's limits (quota.go).
	usage agentstate.AgentUsage
}

func (a *Adapter) newLoopState() loopState {
	return loopState{
		cwd:   a.cfg.CWD,
		tools: make(map[string]*toolCall),
	}
}

// exitLocked drops the approvals Antigravity CLI waited on once its
// stdout closed, under the lock.
func (a *Adapter) exitLocked() {
	a.permissions = make(map[string]*permission)
}

// exited fails the requests waiting on Antigravity CLI and finishes the
// messages of a running turn; the session sends the snapshots held back
// after it. The turn isn't reported ended: the conversation ends it when
// Wait returns, and reports the exit.
func (a *Adapter) exited() {
	a.rpc.Close(errExited)
	if _, _, ok := a.stopTurn(); ok {
		a.finishMessage()
		a.finishTools()
		a.loop.turn = 0
	}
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
			native.ReportUsage(a.sess.Sink(), a.loop.usage)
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
		native.ReportSettings(a.sess.Sink(), a.Settings())
	case "config_option_update":
		if u.ConfigOptions != nil {
			a.mu.Lock()
			a.setConfig(u.ConfigOptions)
			a.mu.Unlock()
			native.ReportSettings(a.sess.Sink(), a.Settings())
		}
	case "session_info_update":
		if u.Title != nil && *u.Title != "" {
			a.sess.Sink().SessionName(*u.Title)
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
	a.sess.Sink().SessionRef(sessionID)
	content := fmt.Sprintf("session started: %s (agy)", a.loop.cwd)
	a.sess.Sink().SessionEvents([]transcript.SessionEvent{
		agentlog.NewEvent("system", agentlog.Ptr("system"), &content, a.clock.Now(), agentlog.Ptr(sessionID), agentlog.Ptr(sessionID)),
	})
	native.ReportSettings(a.sess.Sink(), a.Settings())
	a.readQuota()
}

// ensureTurn reports the running turn started, with its user message, if
// it wasn't: Antigravity CLI may stream before StartTurn's post ran.
func (a *Adapter) ensureTurn() {
	a.mu.Lock()
	turn, active, input := a.sess.Turn.Seq(), a.sess.Turn.Active(), a.prompt
	a.mu.Unlock()
	if active {
		a.startTurn(turn, input)
	}
}

// beginTurn reports turn started, unless it ended or was reported.
func (a *Adapter) beginTurn(turn int) {
	a.mu.Lock()
	current, input := a.sess.Turn.Current(turn), a.prompt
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
	a.sess.Sink().TurnStarted()
	a.emitFinal(userMessage(a.newID("user"), input.Text, a.clock.Now()))
}

// promptDone handles the response to prompt, of turn: the end of the
// turn, unless a steer took over the turn (steerDone).
func (a *Adapter) promptDone(turn, prompt int, r jsonrpc.Reply, _ error) {
	if !a.sess.CurrentTurn(turn) {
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
	a.sess.Sink().TurnCompleted(result)
	a.readQuota()
}

// stopTurn ends the running turn on the adapter's side: the steers that
// wait fail and Close stops waiting. It returns the turn and whether it
// was interrupted, and false without a running turn.
func (a *Adapter) stopTurn() (turn int, interrupted, ok bool) {
	a.mu.Lock()
	turn, interrupted, ok = a.sess.Turn.End()
	if !ok {
		a.mu.Unlock()
		return 0, false, false
	}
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
	a.sess.InterruptDeadline().Stop()
	return turn, interrupted, true
}

// reportLogin tells the sink the login is missing, once per turn.
func (a *Adapter) reportLogin() {
	if a.loop.loginReported {
		return
	}
	a.loop.loginReported = true
	a.sess.Sink().LoginRequired(loginHint)
}

// newID returns a message ID no earlier adapter gave out.
func (a *Adapter) newID(kind string) string {
	a.loop.nextMsg++
	return fmt.Sprintf("%s-%s-%d", a.idPrefix, kind, a.loop.nextMsg)
}

// emitFinal sends the final state of a message and its timeline events,
// dropping any snapshot still waiting.
func (a *Adapter) emitFinal(msg transcript.RichMessage) {
	a.sess.EmitFinal(msg)
	if events := agentlog.MessageEvents(a.loop.sessionID, msg); len(events) > 0 {
		a.sess.Sink().SessionEvents(events)
	}
}
