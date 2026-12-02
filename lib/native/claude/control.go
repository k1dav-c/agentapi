package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native/agentio"
)

type controlResult struct {
	response json.RawMessage
	err      error
}

// write sends one frame to the CLI, unless ctx ends first (see
// agentio.Writer.Write).
func (a *Adapter) write(ctx context.Context, v any) error {
	return a.writer.Write(ctx, v)
}

// sendControl writes a control request. onResponse, if set, gets a
// successful answer in the read loop; the answer comes on the returned
// call.
func (a *Adapter) sendControl(ctx context.Context, subtype string, fields map[string]any, onResponse func(json.RawMessage)) (string, *agentio.Call[controlResult], error) {
	if a.host.Closing() {
		return "", nil, errors.New("claude is shutting down")
	}
	return a.issueControl(ctx, subtype, fields, onResponse)
}

// issueControl is sendControl also while the adapter closes.
func (a *Adapter) issueControl(ctx context.Context, subtype string, fields map[string]any, onResponse func(json.RawMessage)) (string, *agentio.Call[controlResult], error) {
	a.mu.Lock()
	a.controlSeq++
	id := fmt.Sprintf("agentapi_%d", a.controlSeq)
	a.mu.Unlock()
	var then func(controlResult, error)
	if onResponse != nil {
		then = func(r controlResult, _ error) {
			if r.err == nil {
				onResponse(r.response)
			}
		}
	}
	call, err := a.calls.Add(id, then)
	if err != nil {
		return "", nil, err
	}
	request := map[string]any{"subtype": subtype}
	for k, v := range fields {
		request[k] = v
	}
	if err := a.write(ctx, map[string]any{"type": "control_request", "request_id": id, "request": request}); err != nil {
		a.calls.WriteFailed(id, err)
		return "", nil, err
	}
	return id, call, nil
}

// request sends a control request and waits for its answer. onResponse, if
// set, gets a successful answer in the read loop first. A request that was
// sent and got no answer fails with native.ErrUnconfirmed: the CLI may
// carry it out all the same.
func (a *Adapter) request(ctx context.Context, subtype string, fields map[string]any, onResponse func(json.RawMessage)) (json.RawMessage, error) {
	id, call, err := a.sendControl(ctx, subtype, fields, onResponse)
	if err != nil {
		return nil, err
	}
	res, err := a.calls.Await(ctx, id, call)
	if err != nil {
		return nil, err
	}
	return res.response, res.err
}

func (a *Adapter) handleControlResponse(f *frame) {
	var r struct {
		Subtype   string          `json:"subtype"`
		RequestID string          `json:"request_id"`
		Response  json.RawMessage `json:"response"`
		Error     string          `json:"error"`
	}
	if a.drift.Decode("control_response", f.Response, &r) != nil {
		return
	}
	var err error
	if r.Subtype == "error" {
		err = fmt.Errorf("claude: %s", r.Error)
	}
	a.calls.Resolve(r.RequestID, controlResult{response: r.Response, err: err}, nil)
}

func (a *Adapter) handleControlRequest(f *frame) {
	var head struct {
		Subtype string `json:"subtype"`
	}
	_ = json.Unmarshal(f.Request, &head)
	if head.Subtype != "can_use_tool" {
		// Hooks, SDK MCP servers and elicitations are not offered by this
		// adapter; answer so the CLI doesn't wait.
		a.refuse(f.RequestID, "AgentAPI does not support "+head.Subtype)
		return
	}
	var r canUseTool
	if err := a.drift.Decode("can_use_tool", f.Request, &r); err != nil || r.ToolName == "" {
		a.log.Warn("Refusing a permission request from Claude Code that AgentAPI can't read", "request_id", f.RequestID)
		a.refuse(f.RequestID, "AgentAPI could not read the permission request")
		return
	}
	p := newPendingRequest(f.RequestID, r, a.args.allowBypass)
	p.req.CreatedAt = a.cfg.Clock.Now()
	a.mu.Lock()
	a.requests[f.RequestID] = p
	a.mu.Unlock()
	if p.req.Kind == agentstate.RequestKindPlan {
		// The ExitPlanMode call can come without its input; the plan is
		// added to the permission request.
		a.sendRich(a.parser.patchToolInput(r.ToolUseID, r.Input))
	}
	a.sink.RequestOpened(p.req)
}

// refuse answers a control request with an error, so the CLI doesn't wait,
// without blocking the read loop.
func (a *Adapter) refuse(requestID, message string) {
	a.writer.WriteAsync(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "error", "request_id": requestID, "error": message,
	}}, a.log)
}
