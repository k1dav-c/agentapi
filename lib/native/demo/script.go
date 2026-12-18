package demo

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/transcript"
)

// script plays one turn. Sink calls only happen on this goroutine, one
// turn at a time.
type script struct {
	a    *Adapter
	t    *turn
	n    int
	sink native.Sink
	text string
	// outcomes lists what happened, for the reply.
	outcomes []string
	tools    int
}

// errLoginLost ends a turn whose login is gone.
var errLoginLost = errors.New("login lost")

// errInterrupted ends a turn that was interrupted.
var errInterrupted = errors.New("interrupted")

// errLimited ends a turn the 5-hour limit stopped.
var errLimited = errors.New("usage limit reached")

// errBadGateway ends a turn the API's gateway failed.
var errBadGateway = errors.New("bad gateway")

// badGateway is how Claude Code words a 502 from an inference gateway.
const badGateway = "API Error: 502 Bad Gateway. This is a server-side issue, usually temporary — try again in a moment. If it persists, check your inference gateway (simulated)."

// errCrashed ends a turn whose agent crashed: no turn end follows.
var errCrashed = errors.New("crashed")

func (a *Adapter) run(t *turn, n int, input native.Input) {
	a.mu.Lock()
	sink := a.sink
	a.mu.Unlock()
	s := &script{a: a, t: t, n: n, sink: sink, text: input.Text}
	sink.TurnStarted()
	if len(input.Images) > 0 {
		s.outcomes = append(s.outcomes, fmt.Sprintf("Looked at %d attached image(s)", len(input.Images)))
	}
	if err := s.play(); err != nil {
		if errors.Is(err, errCrashed) {
			return
		}
		if errors.Is(err, errLoginLost) {
			a.finish(t, native.TurnResult{StopReason: native.StopReasonError, Error: "Native demo: the API answered 401 Unauthorized (simulated)"})
			return
		}
		if errors.Is(err, errLimited) {
			a.finish(t, native.TurnResult{StopReason: native.StopReasonLimited, Error: "You've hit your 5-hour limit · resets in 3 hours (simulated)"})
			return
		}
		if errors.Is(err, errBadGateway) {
			a.finish(t, native.TurnResult{StopReason: native.StopReasonTransient, Error: "Native demo: the turn failed, API status 502: " + badGateway, APIStatus: 502})
			return
		}
		a.finish(t, native.TurnResult{StopReason: native.StopReasonInterrupted})
		return
	}
	a.finish(t, native.TurnResult{StopReason: native.StopReasonEndTurn})
}

func (s *script) play() error {
	words := keywords(s.text)
	mode := s.a.Settings().PermissionMode
	work := &message{id: s.id("work"), role: "assistant", at: s.a.now()}
	thinking := fmt.Sprintf("**Reading the request**\n\nThe user wrote %q. I'll look around the workspace first, then answer.", excerpt(s.text, 80))
	if err := s.streamThinking(work, thinking); err != nil {
		return err
	}
	var ask decide
	if mode == agentstate.PermissionModeAsk {
		ask = s.askToRun("ls", "Lists the workspace.")
	}
	if err := s.tool(work, "Bash", map[string]any{"command": "ls", "description": "List the workspace"}, ask); err != nil {
		return err
	}
	if words["login"] {
		return s.loseLogin()
	}
	if words["crash"] || words["crashloop"] {
		return s.crash(words["crashloop"])
	}
	if words["drift"] {
		s.a.drift.SetVersion(DriftVersion)
		s.a.drift.Unknown("demo/unknown_notification")
		s.a.drift.Changed("demo/result", &json.UnmarshalTypeError{Field: "usage.tokens", Value: "string"})
	}
	if words["cold"] {
		s.a.cold.Store(true)
	}
	if words["delegate"] {
		agent := map[string]any{
			"description":   "Check the release notes",
			"subagent_type": "general-purpose",
			"prompt":        "Read docs/notes.md and list what the 1.1.0 notes are missing.",
		}
		answer := func(string, json.RawMessage) (string, bool, error) {
			return "The 1.1.0 notes miss the release date and the download links.", false, nil
		}
		if err := s.tool(work, "Agent", agent, answer); err != nil {
			return err
		}
	}
	if words["approve"] {
		if err := s.tool(work, "Bash", map[string]any{"command": "rm -rf ./build && make release", "description": "Rebuild the release"}, s.approval); err != nil {
			return err
		}
	}
	if words["ask"] {
		questions := demoQuestions[:len(demoQuestions)-1]
		if words["secret"] {
			questions = demoQuestions
		}
		if err := s.tool(work, "AskUserQuestion", askInput(questions), s.question(questions)); err != nil {
			return err
		}
	}
	if words["plan"] || mode == agentstate.PermissionModePlan {
		if err := s.tool(work, "ExitPlanMode", map[string]any{"plan": demoPlan}, s.plan); err != nil {
			return err
		}
	}
	// After the requests, so a message can wait in the queue while one is
	// open.
	if words["limit"] {
		s.a.limited.Store(true)
		return errLimited
	}
	if words["gateway"] {
		return errBadGateway
	}
	return s.reply(words["long"])
}

// loseLogin reports a lost login the way a real agent does: the login
// first, then the failed turn. The next start of the factory's adapters
// still finds no login.
func (s *script) loseLogin() error {
	s.a.login.lose()
	s.sink.LoginRequired(LoginHint)
	return errLoginLost
}

// crash ends the simulated process mid-turn, the way a crash does: Wait
// returns an exit error, and the turn never ends. With broken, the session
// can't be resumed any more.
func (s *script) crash(broken bool) error {
	if broken {
		s.a.mu.Lock()
		ref := s.a.ref
		s.a.mu.Unlock()
		s.a.broken.add(ref)
	}
	s.a.exit(errors.New("exit status 1 (simulated crash)"))
	return errCrashed
}

// id returns the ID of a rich message or tool call of the turn.
func (s *script) id(name string) string {
	return fmt.Sprintf("%s-%d-%s", s.a.prefix, s.n, name)
}

// message is a rich message being built; send reports its current state.
type message struct {
	id     string
	role   string
	at     time.Time
	blocks []transcript.RichContentBlock
	stop   string
	usage  *transcript.Usage
}

func (s *script) send(m *message) {
	s.sink.RichMessage(transcript.RichMessage{
		MessageID:  m.id,
		Role:       m.role,
		Content:    append([]transcript.RichContentBlock(nil), m.blocks...),
		Model:      s.a.Settings().Model,
		StopReason: m.stop,
		Usage:      m.usage,
		Timestamp:  m.at,
	})
}

// pause waits the given number of steps. It fails once the turn is
// interrupted.
func (s *script) pause(steps int) error {
	timer := time.NewTimer(time.Duration(steps) * s.a.step)
	defer timer.Stop()
	select {
	case <-s.t.ctx.Done():
		return errInterrupted
	case <-timer.C:
		return nil
	}
}

func (s *script) streamThinking(m *message, thinking string) error {
	m.blocks = append(m.blocks, transcript.RichContentBlock{Type: "thinking"})
	idx := len(m.blocks) - 1
	for _, chunk := range chunks(thinking, 4) {
		m.blocks[idx].Thinking += chunk
		s.send(m)
		if err := s.pause(1); err != nil {
			return err
		}
	}
	return nil
}

// decide asks the user about a tool call and returns the tool result.
type decide func(toolUseID string, input json.RawMessage) (result string, failed bool, err error)

// tool adds a tool call to m, asks with ask if it is set, and reports the
// result.
func (s *script) tool(m *message, name string, input any, ask decide) error {
	s.tools++
	id := "toolu_" + s.id(fmt.Sprint("tool-", s.tools))
	raw, _ := json.Marshal(input)
	m.blocks = append(m.blocks, transcript.RichContentBlock{
		Type: "tool_use", ToolUseID: id, ToolName: name, ToolInput: raw, Status: "running",
	})
	idx := len(m.blocks) - 1
	s.send(m)
	result, failed := demoListing, false
	err := s.pause(3)
	if err == nil && ask != nil {
		result, failed, err = ask(id, raw)
	}
	if err != nil {
		// Interrupted: the tool call ends without running.
		result, failed = "Interrupted by the user", true
	}
	if failed {
		m.blocks[idx].Status = "failed"
	} else {
		m.blocks[idx].Status = "completed"
	}
	s.send(m)
	isErr := failed
	s.send(&message{
		id: s.id(fmt.Sprint("result-", s.tools)), role: "user", at: s.a.now(),
		blocks: []transcript.RichContentBlock{{
			Type: "tool_result", ToolUseID: id, ToolName: name, Text: result, IsError: &isErr, Status: m.blocks[idx].Status,
		}},
	})
	if err != nil {
		return err
	}
	return s.pause(1)
}

// wait opens req and waits for its answer.
func (s *script) wait(req agentstate.Request) (agentstate.Response, error) {
	id, ch := s.a.open(s.t)
	req.ID = id
	req.CreatedAt = s.a.now()
	s.sink.RequestOpened(req)
	select {
	case resp := <-ch:
		return resp, nil
	case <-s.t.ctx.Done():
		return agentstate.Response{}, errInterrupted
	}
}

func (s *script) approval(toolUseID string, input json.RawMessage) (string, bool, error) {
	resp, err := s.wait(agentstate.Request{
		Kind:      agentstate.RequestKindApproval,
		Title:     "Run rm -rf ./build && make release",
		Detail:    "Rebuilds the release artifacts from scratch. This **deletes** `./build` first.",
		ToolName:  "Bash",
		ToolUseID: toolUseID,
		Input:     input,
		Options: []agentstate.RequestOption{
			{ID: "allow", Label: "Allow", Kind: agentstate.OptionKindAllow},
			{ID: "allow_always", Label: "Always allow Bash in this session", Kind: agentstate.OptionKindAllowAlways},
			{ID: "deny", Label: "Deny", Description: "Tell the agent what to do instead", Kind: agentstate.OptionKindDeny},
		},
		Feedback: true,
	})
	if err != nil {
		return "", false, err
	}
	switch resp.OptionID {
	case "deny":
		s.outcomes = append(s.outcomes, "You **denied** the release build"+feedback(resp.Text))
		return "The user denied this command" + feedback(resp.Text), true, nil
	case "allow_always":
		s.outcomes = append(s.outcomes, "You allowed Bash for the rest of the session; the release was rebuilt")
	default:
		s.outcomes = append(s.outcomes, "You allowed the release build; it finished")
	}
	return "build/\n  agentapi-linux-amd64\n  agentapi-darwin-arm64\nRelease built.", false, nil
}

// demoQuestions are what "ask" asks; the last one, a secret, only with
// "secret".
var demoQuestions = []agentstate.Question{
	{ID: "pm", Header: "Package manager", Question: "Which package manager should I use?", Options: []agentstate.QuestionOption{
		{Label: "bun", Description: "Fast, what the chat uses"},
		{Label: "pnpm", Description: "Strict and disk-efficient"},
		{Label: "npm", Description: "Comes with Node.js"},
	}},
	{ID: "checks", Header: "Checks", Question: "Which checks should run before I commit?", MultiSelect: true, Options: []agentstate.QuestionOption{
		{Label: "Lint"}, {Label: "Unit tests"}, {Label: "Type check"},
	}},
	{ID: "notes", Header: "Notes", Question: "Anything else I should know?", FreeText: true},
	{ID: "token", Header: "Token", Question: "Paste the deploy token", FreeText: true, Secret: true},
}

// askInput is the AskUserQuestion input that asks questions.
func askInput(questions []agentstate.Question) map[string]any {
	var entries []map[string]any
	for _, q := range questions {
		entry := map[string]any{"header": q.Header, "question": q.Question}
		if len(q.Options) > 0 {
			var options []map[string]string
			for _, o := range q.Options {
				option := map[string]string{"label": o.Label}
				if o.Description != "" {
					option["description"] = o.Description
				}
				options = append(options, option)
			}
			entry["multiSelect"] = q.MultiSelect
			entry["options"] = options
		}
		entries = append(entries, entry)
	}
	return map[string]any{"questions": entries}
}

// question asks questions and reports the answers.
func (s *script) question(questions []agentstate.Question) decide {
	return func(toolUseID string, input json.RawMessage) (string, bool, error) {
		resp, err := s.wait(agentstate.Request{
			Kind: agentstate.RequestKindQuestion, Title: "A few questions before I start",
			ToolName: "AskUserQuestion", ToolUseID: toolUseID, Input: input, Questions: questions,
		})
		if err != nil {
			return "", false, err
		}
		var parts []string
		for _, q := range questions {
			answer := strings.Join(resp.Answers[q.ID], ", ")
			if q.Secret && answer != "" {
				answer = "(" + fmt.Sprint(len(answer)) + " characters, hidden)"
			}
			parts = append(parts, fmt.Sprintf("%s: %s", q.Header, answer))
		}
		s.outcomes = append(s.outcomes, "You answered: "+strings.Join(parts, "; "))
		return "User answered.\n" + strings.Join(parts, "\n"), false, nil
	}
}

func (s *script) plan(toolUseID string, input json.RawMessage) (string, bool, error) {
	resp, err := s.wait(agentstate.Request{
		Kind: agentstate.RequestKindPlan, Title: "Ready to code?", Detail: demoPlan,
		ToolName: "ExitPlanMode", ToolUseID: toolUseID, Input: input,
		Options: []agentstate.RequestOption{
			{ID: "approve", Label: "Approve the plan", Kind: agentstate.OptionKindAllow},
			{ID: "reject", Label: "Keep planning", Kind: agentstate.OptionKindDeny},
		},
		Feedback: true,
	})
	if err != nil {
		return "", false, err
	}
	if resp.OptionID == "reject" {
		s.outcomes = append(s.outcomes, "You sent the plan back"+feedback(resp.Text))
		return "The user rejected the plan" + feedback(resp.Text), true, nil
	}
	s.outcomes = append(s.outcomes, "You approved the plan")
	s.leavePlanMode()
	return "The user approved the plan.", false, nil
}

// leavePlanMode switches from the plan mode to bypass once a plan is
// approved, as Claude Code does.
func (s *script) leavePlanMode() {
	s.a.mu.Lock()
	if s.a.settings.PermissionMode != agentstate.PermissionModePlan {
		s.a.mu.Unlock()
		return
	}
	s.a.settings.PermissionMode = agentstate.PermissionModeBypass
	settings := s.a.settings
	s.a.mu.Unlock()
	native.ReportSettings(s.sink, settings)
}

// askToRun returns a decide that asks to run command, for the ask mode.
func (s *script) askToRun(command, detail string) decide {
	return func(toolUseID string, input json.RawMessage) (string, bool, error) {
		resp, err := s.wait(agentstate.Request{
			Kind: agentstate.RequestKindApproval, Title: "Run " + command, Detail: detail,
			ToolName: "Bash", ToolUseID: toolUseID, Input: input,
			Options: []agentstate.RequestOption{
				{ID: "allow", Label: "Allow", Kind: agentstate.OptionKindAllow},
				{ID: "deny", Label: "Deny", Kind: agentstate.OptionKindDeny},
			},
			Feedback: true,
		})
		if err != nil {
			return "", false, err
		}
		if resp.OptionID == "deny" {
			s.outcomes = append(s.outcomes, "You **denied** `"+command+"`"+feedback(resp.Text))
			return "The user denied this command" + feedback(resp.Text), true, nil
		}
		return demoListing, false, nil
	}
}

func (s *script) reply(long bool) error {
	m := &message{id: s.id("reply"), role: "assistant", at: s.a.now()}
	m.blocks = []transcript.RichContentBlock{{Type: "text"}}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Here is what I did for **%s**:\n\n- Listed the workspace\n", excerpt(s.text, 60))
	for _, o := range s.outcomes {
		sb.WriteString("- " + o + "\n")
	}
	finish := func(stop native.StopReason) {
		m.stop = string(stop)
		m.usage = &transcript.Usage{InputTokens: 1200 + 40*len(s.text), OutputTokens: 4 * len(m.blocks[0].Text) / 3}
		s.send(m)
	}
	if err := s.streamReply(m, sb.String(), long); err != nil {
		finish(native.StopReasonInterrupted)
		return err
	}
	s.steer(m)
	finish(native.StopReasonEndTurn)
	return nil
}

// streamReply streams the reply m: the summary, the steps of a long one,
// and the hint. It returns the error of a pause the turn's end cut short.
func (s *script) streamReply(m *message, summary string, long bool) error {
	if err := s.stream(m, summary); err != nil {
		return err
	}
	if long {
		for i := 1; i <= 25; i++ {
			if err := s.stream(m, fmt.Sprintf("\nStep %d of 25: still working…", i)); err != nil {
				return err
			}
			if err := s.pause(8); err != nil {
				return err
			}
			s.steer(m)
		}
	}
	return s.stream(m, "\n\nThis is the native demo agent. Say *approve*, *ask*, *plan* or *long* to see more.")
}

// stream adds text to the reply m a few words at a time.
func (s *script) stream(m *message, text string) error {
	for _, chunk := range chunks(text, 6) {
		m.blocks[0].Text += chunk
		s.send(m)
		if err := s.pause(1); err != nil {
			return err
		}
	}
	// Steered messages are taken up between paragraphs.
	s.steer(m)
	return nil
}

// steer appends the messages steered into the turn to the reply.
func (s *script) steer(m *message) {
	for _, text := range s.a.takeSteers(s.t) {
		m.blocks[0].Text += fmt.Sprintf("\n\n> Steered: %s\n\nGot it, I'll take that into account.\n", text)
		s.send(m)
	}
}

// keywords returns the lowercased words of text.
func keywords(text string) map[string]bool {
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) }) {
		words[w] = true
	}
	return words
}

func feedback(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return ": " + strings.TrimSpace(text)
}

func excerpt(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return text
}

// chunks splits text into pieces of about n words, keeping the spacing.
func chunks(text string, n int) []string {
	var out []string
	var cur strings.Builder
	words := 0
	for _, r := range text {
		cur.WriteRune(r)
		if r != ' ' && r != '\n' {
			continue
		}
		if words++; words >= n {
			out = append(out, cur.String())
			cur.Reset()
			words = 0
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

const demoListing = "README.md\ncmd/\nchat/\nlib/\ngo.mod\nMakefile"

const demoPlan = `## Plan: add a dark mode toggle

1. Add a ` + "`theme`" + ` setting next to the notification preference
2. Read it in ` + "`ThemeProvider`" + ` and fall back to the system theme
3. Put a toggle in the header menu

| Step | Files | Risk |
| --- | --- | --- |
| Setting | ` + "`lib/settings.ts`" + ` | low |
| Provider | ` + "`theme-provider.tsx`" + ` | low |
| Toggle | ` + "`header.tsx`" + ` | low |

I won't touch the chat transcript styles.`
