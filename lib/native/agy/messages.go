package agy

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/transcript"
)

// assistantMessage is the assistant message being streamed: text and
// thinking from the chunks, then the tool calls the model made.
type assistantMessage struct {
	id     string
	at     time.Time
	blocks []transcript.RichContentBlock
	// tools: a tool call is in the message, so the next chunk starts
	// another message.
	tools bool
	usage *transcript.Usage
}

func (m *assistantMessage) build() (transcript.RichMessage, bool) {
	msg := transcript.RichMessage{MessageID: m.id, Role: "assistant", Timestamp: m.at, Usage: m.usage}
	for _, b := range m.blocks {
		if (b.Type == "text" && strings.TrimSpace(b.Text) == "") || (b.Type == "thinking" && strings.TrimSpace(b.Thinking) == "") {
			continue
		}
		msg.Content = append(msg.Content, b)
	}
	return msg, len(msg.Content) > 0
}

// toolCall is a tool call of the turn.
type toolCall struct {
	id    string
	name  string
	title string
	kind  string
	paths []string
	// status is Antigravity CLI's: pending (waiting for an approval),
	// in_progress, completed or failed.
	status string
	// output is the text of its content; edited the files it changed.
	output string
	edited []string
	// done: its result was sent.
	done bool
}

// toolName is the tool's kind (read, edit, execute...): ACP doesn't name
// the tool.
func toolName(kind string) string {
	if kind != "" {
		return kind
	}
	return "tool"
}

// input is what the tool_use block shows of the call: ACP gives the title
// Antigravity CLI shows (the command, the file), the kind of tool and the files.
func (t *toolCall) input() json.RawMessage {
	in := map[string]any{"title": t.title}
	if t.kind != "" {
		in["kind"] = t.kind
	}
	if t.kind == "execute" && t.title != "" {
		// The title of a command is the command line, which the chat
		// shows from command, as it does Claude Code's Bash.
		in["command"] = t.title
	}
	switch len(t.paths) {
	case 0:
	case 1:
		in["path"] = t.paths[0]
	default:
		in["paths"] = t.paths
	}
	raw, _ := json.Marshal(in)
	return raw
}

func (t *toolCall) useBlock() transcript.RichContentBlock {
	return transcript.RichContentBlock{Type: "tool_use", ToolUseID: t.id, ToolName: t.name, ToolInput: t.input()}
}

// result is the tool's result as a user message, like Claude Code's.
func (t *toolCall) result(prefix string, at time.Time) transcript.RichMessage {
	text := t.output
	for _, path := range t.edited {
		if !strings.Contains(text, path) {
			text = strings.TrimSpace(text + "\nEdited " + path)
		}
	}
	block := transcript.RichContentBlock{Type: "tool_result", ToolUseID: t.id, Text: text}
	switch t.status {
	case "completed":
		block.Status = "completed"
		block.IsError = new(bool)
	case "failed":
		block.Status = "failed"
		failed := true
		block.IsError = &failed
	default:
		block.Status = "running"
	}
	return transcript.RichMessage{MessageID: prefix + "-result-" + t.id, Role: "user", Timestamp: at, Content: []transcript.RichContentBlock{block}}
}

// userMessage is the user's message of a turn.
func userMessage(id, text string, at time.Time) transcript.RichMessage {
	return transcript.RichMessage{MessageID: id, Role: "user", Timestamp: at, Content: []transcript.RichContentBlock{{Type: "text", Text: text}}}
}

// addChunk adds a chunk of the reply, or of its thinking, to the message
// being streamed. reset starts the reply's text over: the agent tries a
// stream that broke off again.
func (a *Adapter) addChunk(thought bool, text string, reset bool) {
	m := a.loop.msg
	if m == nil || m.tools {
		a.finishMessage()
		m = &assistantMessage{id: a.newID("assistant"), at: a.clock.Now()}
		a.loop.msg = m
	}
	if reset {
		kept := m.blocks[:0]
		for _, b := range m.blocks {
			if b.Type != "text" {
				kept = append(kept, b)
			}
		}
		m.blocks = kept
	}
	kind := "text"
	if thought {
		kind = "thinking"
	}
	var last *transcript.RichContentBlock
	if n := len(m.blocks); n > 0 && m.blocks[n-1].Type == kind {
		last = &m.blocks[n-1]
	} else {
		m.blocks = append(m.blocks, transcript.RichContentBlock{Type: kind})
		last = &m.blocks[len(m.blocks)-1]
	}
	if thought {
		// A thought may come whole, "**Subject**\ndescription": keep them apart.
		if last.Thinking != "" && strings.HasPrefix(text, "**") && !strings.HasSuffix(last.Thinking, "\n") {
			last.Thinking += "\n\n"
		}
		last.Thinking += text
	} else {
		last.Text += text
	}
	a.sess.EmitThrottled(m.id, m.build)
}

// finishMessage sends the final state of the message being streamed.
func (a *Adapter) finishMessage() {
	m := a.loop.msg
	if m == nil {
		return
	}
	a.loop.msg = nil
	if msg, ok := m.build(); ok {
		a.emitFinal(msg)
	} else if a.sess.Throttle().Sent(m.id) {
		// Replace what was streamed, e.g. whitespace-only text.
		msg.Content = []transcript.RichContentBlock{}
		a.emitFinal(msg)
	}
}

// updateTool handles tool_call and tool_call_update: the call goes in the
// message being streamed, its result in a message of its own once the
// tool ran.
func (a *Adapter) updateTool(u sessionUpdate) {
	if u.ToolCallID == "" {
		a.drift.Unexpected("a tool call without an ID")
		return
	}
	t := a.loop.tools[u.ToolCallID]
	if t == nil {
		kind := deref(u.Kind)
		t = &toolCall{id: u.ToolCallID, kind: kind, name: toolName(kind)}
		a.loop.tools[u.ToolCallID] = t
		t.apply(u)
		m := a.loop.msg
		if m == nil {
			m = &assistantMessage{id: a.newID("assistant"), at: a.clock.Now()}
			a.loop.msg = m
		}
		m.blocks = append(m.blocks, t.useBlock())
		m.tools = true
		a.sess.EmitThrottled(m.id, m.build)
	} else {
		t.apply(u)
		a.refreshUse(t)
	}
	if t.done {
		return
	}
	switch t.status {
	case "completed", "failed":
		t.done = true
		// The call shows before its result.
		a.finishMessage()
		a.emitFinal(t.result(a.idPrefix, a.clock.Now()))
	case "in_progress":
		if t.output != "" {
			a.sess.EmitThrottled(a.idPrefix+"-result-"+t.id, func() (transcript.RichMessage, bool) {
				return t.result(a.idPrefix, a.clock.Now()), true
			})
		}
	}
}

// refreshUse updates the tool_use block of t in the message being
// streamed, if it is still there.
func (a *Adapter) refreshUse(t *toolCall) {
	m := a.loop.msg
	if m == nil {
		return
	}
	for i := range m.blocks {
		if m.blocks[i].Type == "tool_use" && m.blocks[i].ToolUseID == t.id {
			m.blocks[i] = t.useBlock()
			a.sess.EmitThrottled(m.id, m.build)
			return
		}
	}
}

// apply takes in what an update says of the call.
func (t *toolCall) apply(u sessionUpdate) {
	if u.Title != nil && *u.Title != "" {
		t.title = *u.Title
	}
	if u.Kind != nil && *u.Kind != "" {
		t.kind = *u.Kind
	}
	if u.Status != nil {
		t.status = *u.Status
	}
	if u.Locations != nil {
		t.paths = t.paths[:0]
		for _, l := range u.Locations {
			if l.Path != "" {
				t.paths = append(t.paths, l.Path)
			}
		}
	}
	var content []toolCallContent
	if len(u.Content) > 0 && json.Unmarshal(u.Content, &content) == nil && len(content) > 0 {
		var texts []string
		t.edited = t.edited[:0]
		for _, c := range content {
			switch {
			case c.Type == "content" && c.Content != nil && c.Content.Type == "text":
				texts = append(texts, c.Content.Text)
			case c.Type == "diff" && c.Path != "":
				t.edited = append(t.edited, c.Path)
			}
		}
		t.output = trimTimes(strings.Join(texts, "\n"))
	}
}

// finishTools sends the results of the calls that didn't end, as failed:
// the turn ended without them.
func (a *Adapter) finishTools() {
	for _, t := range a.loop.tools {
		if t.done {
			continue
		}
		t.done = true
		if t.status != "failed" {
			t.status = "failed"
			if t.output == "" {
				t.output = "The tool didn't finish."
			}
		}
		a.emitFinal(t.result(a.idPrefix, a.clock.Now()))
	}
	a.loop.tools = make(map[string]*toolCall)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// trimTimes drops the "Created At:" and "Completed At:" lines agy starts a
// command's output with: the chat shows how long the call took.
func trimTimes(text string) string {
	for _, prefix := range []string{"Created At: ", "Completed At: "} {
		if strings.HasPrefix(text, prefix) {
			_, rest, _ := strings.Cut(text, "\n")
			text = rest
		}
	}
	return text
}
