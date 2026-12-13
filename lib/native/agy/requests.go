package agy

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agentio"
)

// permission is an approval Antigravity CLI waits on: a session/request_permission
// request, answered with one of its options.
type permission struct {
	// rpcID is the id of Antigravity CLI's request.
	rpcID   json.RawMessage
	options []string
	// allow is the option that approves the call, for bypass and
	// accept-edits.
	allow  string
	answer agentio.Answer
}

// optionKinds maps ACP's permission option kinds.
var optionKinds = map[string]agentstate.OptionKind{
	"allow_once":    agentstate.OptionKindAllow,
	"allow_always":  agentstate.OptionKindAllowAlways,
	"reject_once":   agentstate.OptionKindDeny,
	"reject_always": agentstate.OptionKindDeny,
}

// openPermission reports an approval Antigravity CLI asks for.
func (a *Adapter) openPermission(rpcID json.RawMessage, p permissionParams) {
	if !a.sess.TurnActive() {
		// Nothing can answer it: ACP has the agent ask during a prompt.
		a.answer(rpcID, permissionResult{Outcome: permissionOutcome{Outcome: "cancelled"}}, nil)
		return
	}
	a.ensureTurn()
	// The call shows with the request.
	a.updateTool(p.ToolCall)
	// agy's request ids are strings ("2"): the ID goes in URLs unquoted.
	id := fmt.Sprintf("%s-perm-%s", a.idPrefix, strings.Trim(string(rpcID), `"`))
	req := agentstate.Request{
		ID:         id,
		Kind:       agentstate.RequestKindApproval,
		Title:      deref(p.ToolCall.Title),
		ToolUseID:  p.ToolCall.ToolCallID,
		Capability: agentstate.ResponseLive,
		CreatedAt:  a.clock.Now(),
	}
	if t := a.loop.tools[p.ToolCall.ToolCallID]; t != nil {
		req.ToolName, req.Input = t.name, t.input()
		if req.Title == "" {
			req.Title = t.title
		}
		req.Detail = t.output
	}
	if req.Title == "" {
		req.Title = "Antigravity CLI asks to run a tool"
	}
	perm := &permission{rpcID: rpcID, allow: allowOption(p.Options)}
	for _, o := range p.Options {
		kind, ok := optionKinds[o.Kind]
		if !ok {
			kind = agentstate.OptionKindOther
		}
		req.Options = append(req.Options, agentstate.RequestOption{ID: o.OptionID, Label: o.Name, Kind: kind})
		perm.options = append(perm.options, o.OptionID)
	}
	t := a.loop.tools[p.ToolCall.ToolCallID]
	a.mu.Lock()
	bypass, acceptEdits := a.bypass, a.modeID == acceptEditsMode
	a.mu.Unlock()
	// isEdit reads the file system, so not under a.mu.
	approve := perm.allow != "" && (bypass || acceptEdits && t != nil && a.isEdit(t))
	if !approve {
		a.mu.Lock()
		a.permissions[id] = perm
		a.mu.Unlock()
	}
	if approve {
		// Bypass, or an edit in accept-edits: the adapter approves, once,
		// as the user would. Like a call the agent runs without asking,
		// it shows as a tool call with no request.
		a.log.Debug("Approved an Antigravity CLI request", "title", req.Title, "tool", req.ToolName)
		a.answer(rpcID, permissionResult{Outcome: permissionOutcome{Outcome: "selected", OptionID: perm.allow}}, nil)
		return
	}
	a.sess.Sink().RequestOpened(req)
}

// editKinds are the ACP tool kinds that change files: what accept-edits
// approves when they stay in the working directory.
var editKinds = map[string]bool{"edit": true, "delete": true, "move": true}

// isEdit reports whether the call is one accept-edits approves: it
// changes files (editKinds), all of which it names are in the working
// directory. A call that names no file isn't.
func (a *Adapter) isEdit(t *toolCall) bool {
	if !editKinds[t.kind] {
		return false
	}
	paths := slices.Concat(t.paths, t.edited)
	if len(paths) == 0 {
		return false
	}
	dir := a.cfg.CWD
	if dir == "" {
		var err error
		if dir, err = os.Getwd(); err != nil {
			return false
		}
	}
	for _, p := range paths {
		if !inDir(dir, p) {
			return false
		}
	}
	return true
}

// inDir reports whether path, relative to dir unless absolute, is in dir
// once the symlinks of both that exist are resolved.
func inDir(dir, path string) bool {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	rel, err := filepath.Rel(realPath(dir), realPath(filepath.Clean(path)))
	return err == nil && filepath.IsLocal(rel)
}

// realPath resolves the symlinks of path's longest part that exists: a
// file to be created doesn't yet, its directory may be a symlink.
func realPath(path string) string {
	rest := ""
	for p := path; ; {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return path
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

// allowOption is the option that approves the call once, else always.
func allowOption(options []permissionOption) string {
	for _, kind := range []string{"allow_once", "allow_always"} {
		for _, o := range options {
			if o.Kind == kind {
				return o.OptionID
			}
		}
	}
	return ""
}

// approvePermissions approves the requests still open, after a switch to
// bypass.
func (a *Adapter) approvePermissions() {
	type approval struct {
		id    string
		rpcID json.RawMessage
		allow string
	}
	var approve []approval
	a.mu.Lock()
	for id, p := range a.permissions {
		if p.answer.Answering || p.allow == "" {
			continue
		}
		delete(a.permissions, id)
		approve = append(approve, approval{id, p.rpcID, p.allow})
	}
	a.mu.Unlock()
	for _, p := range approve {
		a.sess.Sink().RequestClosed(p.id)
		a.answer(p.rpcID, permissionResult{Outcome: permissionOutcome{Outcome: "selected", OptionID: p.allow}}, nil)
	}
}

// Respond answers an approval with the option the response picks.
func (a *Adapter) Respond(ctx context.Context, requestID string, response agentstate.Response) error {
	a.mu.Lock()
	p := a.permissions[requestID]
	if a.sess.ExitedLocked() || p == nil || p.answer.Answering {
		a.mu.Unlock()
		return native.ErrRequestNotFound
	}
	if !slices.Contains(p.options, response.OptionID) {
		a.mu.Unlock()
		return fmt.Errorf("%w: %q is not an option", native.ErrInvalidResponse, response.OptionID)
	}
	p.answer.Begin()
	a.mu.Unlock()
	err := a.rpc.Respond(ctx, p.rpcID, permissionResult{
		Outcome: permissionOutcome{Outcome: "selected", OptionID: response.OptionID},
	}, nil)
	a.mu.Lock()
	p.answer.Written(err)
	if err == nil && a.permissions[requestID] == p {
		delete(a.permissions, requestID)
	}
	a.mu.Unlock()
	return err
}

// cancelPermissions answers the approvals still open as cancelled, as
// ACP asks once the turn is cancelled. withdraw reports them closed; at
// the end of the turn the conversation expires them instead.
func (a *Adapter) cancelPermissions(withdraw bool) {
	var cancel []string
	var ids []json.RawMessage
	a.mu.Lock()
	for id, p := range a.permissions {
		if p.answer.Answering {
			// It has its answer, or may have.
			if p.answer.Unconfirmed {
				delete(a.permissions, id)
			}
			continue
		}
		delete(a.permissions, id)
		cancel = append(cancel, id)
		ids = append(ids, p.rpcID)
	}
	a.mu.Unlock()
	for i, id := range cancel {
		if withdraw {
			a.sess.Sink().RequestClosed(id)
		}
		a.answer(ids[i], permissionResult{Outcome: permissionOutcome{Outcome: "cancelled"}}, nil)
	}
}
