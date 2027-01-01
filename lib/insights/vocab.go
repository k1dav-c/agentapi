package insights

import (
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/util"
)

// Surface is where an event happened: the chat, the hub's page, or the
// instance itself (what it saw of its agent, not of a page). The receiver
// sets it; a page never says.
type Surface string

const (
	SurfaceChat     Surface = "chat"
	SurfaceHub      Surface = "hub"
	SurfaceInstance Surface = "instance"
)

var SurfaceValues = []Surface{SurfaceChat, SurfaceHub, SurfaceInstance}

func (s Surface) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "InsightsSurface", SurfaceValues)
}

// Device is the kind of screen a page ran on: phone (narrow, or a coarse
// pointer) or desktop.
type Device string

const (
	DevicePhone   Device = "phone"
	DeviceDesktop Device = "desktop"
)

var DeviceValues = []Device{DevicePhone, DeviceDesktop}

func (d Device) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "InsightsDevice", DeviceValues)
}

// Result is how something ended: a dialog done or cancelled, a call that
// failed, a request approved, denied or answered.
type Result string

const (
	ResultDone    Result = "done"
	ResultCancel  Result = "cancel"
	ResultError   Result = "error"
	ResultApprove Result = "approve"
	ResultDeny    Result = "deny"
	ResultAnswer  Result = "answer"
)

var ResultValues = []Result{ResultDone, ResultCancel, ResultError, ResultApprove, ResultDeny, ResultAnswer}

func (v Result) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "InsightsResult", ResultValues)
}

// ErrorCode is a short code for an error a page showed, or the instance
// saw. It is never the error's text.
type ErrorCode string

const (
	ErrorNetwork     ErrorCode = "network"       // the request got no answer
	ErrorRefused     ErrorCode = "refused"       // the server answered 4xx
	ErrorServer      ErrorCode = "server"        // the server answered 5xx
	ErrorConflict    ErrorCode = "conflict"      // 409: the state changed meanwhile
	ErrorNotSignedIn ErrorCode = "not_signed_in" // 401
	ErrorTooLarge    ErrorCode = "too_large"     // a file or body too large
	ErrorBusy        ErrorCode = "busy"          // the agent works on a turn
	ErrorLogin       ErrorCode = "login"         // the agent needs a login
	ErrorDownload    ErrorCode = "download"      // an update's download failed
	ErrorVerify      ErrorCode = "verify"        // an update's checksum didn't match
	ErrorInstall     ErrorCode = "install"       // an update couldn't be put in place
	ErrorRestart     ErrorCode = "restart"       // the restart after it failed
	ErrorUnsupported ErrorCode = "unsupported"   // the agent can't
	ErrorOther       ErrorCode = "other"
)

var ErrorCodeValues = []ErrorCode{
	ErrorNetwork, ErrorRefused, ErrorServer, ErrorConflict, ErrorNotSignedIn, ErrorTooLarge, ErrorBusy,
	ErrorLogin, ErrorDownload, ErrorVerify, ErrorInstall, ErrorRestart, ErrorUnsupported, ErrorOther,
}

func (e ErrorCode) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "InsightsErrorCode", ErrorCodeValues)
}

// Agent is the agent type an event is about, as instanceapi.AgentType
// names it.
type Agent string

var AgentValues = []Agent{"claude", "codex", "pi", "agy", "custom"}

func (a Agent) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "InsightsAgent", AgentValues)
}

// Prop is a property an event may carry besides its name.
type Prop string

const (
	PropAgent    Prop = "agent"
	PropResult   Prop = "result"
	PropVariant  Prop = "variant"
	PropError    Prop = "error"
	PropDuration Prop = "duration_ms"
)

// Def is an event of the vocabulary: its name, where it is sent from, what
// it means, and the properties it may carry. Every event may carry device
// and framed (a page's); the others only as the definition says, and
// variant only one of Variants.
type Def struct {
	Name     string
	Surfaces []Surface
	Doc      string
	// Results are the results it may carry; none when empty.
	Results []Result
	// Variants are the values variant may take; none when empty.
	Variants []string
	// Errors says it may carry an error code; Duration a duration_ms;
	// Agent the agent type.
	Errors, Duration, Agent bool
	// Dialog marks the open event of a dialog whose end is Name's
	// "<dialog>.end" pair: the card's funnels.
	Dialog bool
}

var (
	chat     = []Surface{SurfaceChat}
	hub      = []Surface{SurfaceHub}
	instance = []Surface{SurfaceInstance}
	pages    = []Surface{SurfaceChat, SurfaceHub}
	doneErr  = []Result{ResultDone, ResultError}
	funnel   = []Result{ResultDone, ResultCancel, ResultError}
)

// Dialogs are the dialogs whose funnel the card shows: each is a variant
// of dialog.open and dialog.end.
var Dialogs = []string{
	"add_account", "join_hub", "webhook", "earlier_sessions", "terminal_paste",
	"hub_add_instance", "hub_dispatch", "hub_settings", "hub_wrapped", "hub_agent_update", "hub_update",
}

// Vocabulary is every event Tendyard records, the one source of truth:
// the server refuses any other name or property, make gen exports the
// names (openapi.json, hub-schema.json) and docs/hub.md links here.
var Vocabulary = []Def{
	// The chat.
	{Name: "composer.send", Surfaces: chat, Doc: "A message sent from the composer: at once (direct) or into the queue (queued).", Variants: []string{"direct", "queued"}, Results: doneErr, Errors: true},
	{Name: "composer.steer", Surfaces: chat, Doc: "A queued message added to the running turn.", Results: doneErr, Errors: true},
	{Name: "composer.attach", Surfaces: chat, Doc: "A file attached to a message.", Variants: []string{"image", "file"}, Results: doneErr, Errors: true},
	{Name: "file.open", Surfaces: chat, Doc: "A file opened in the file viewer, by how it shows.", Variants: []string{"text", "markdown", "image", "pdf", "html", "diff", "other"}},
	{Name: "file.tab_pin", Surfaces: chat, Doc: "A file viewer tab pinned, from an instance of v6.7 or older."},
	{Name: "file.tab_close", Surfaces: chat, Doc: "A file viewer tab closed, from an instance of v6.7 or older."},
	{Name: "preview.open", Surfaces: chat, Doc: "A rendered preview shown: a PDF, an HTML page, a Mermaid diagram.", Variants: []string{"pdf", "html", "mermaid"}},
	{Name: "changes.open", Surfaces: chat, Doc: "The Changes tab opened."},
	{Name: "changes.draft", Surfaces: chat, Doc: "A commit message or pull request description drafted.", Variants: []string{"commit", "pr"}, Results: doneErr, Errors: true},
	{Name: "changes.commit", Surfaces: chat, Doc: "The agent asked to commit, or to open the PR, with a draft.", Variants: []string{"commit", "pr"}},
	{Name: "diff.note_add", Surfaces: chat, Doc: "A note added to a line of a diff."},
	{Name: "terminal.open", Surfaces: chat, Doc: "The shell terminal opened."},
	{Name: "terminal.paste", Surfaces: chat, Doc: "Text pasted into the terminal with the paste key, or its fallback dialog.", Variants: []string{"key", "dialog"}},
	{Name: "settings.change", Surfaces: chat, Doc: "One of the agent's settings changed from its menu.", Variants: []string{"model", "effort", "permission_mode", "provider", "account"}, Results: doneErr, Errors: true},
	{Name: "sessions.resume", Surfaces: chat, Doc: "An earlier session opened, or a copy of it (fork).", Variants: []string{"resume", "fork"}, Results: doneErr, Errors: true},
	{Name: "copy.markdown", Surfaces: chat, Doc: "Rendered Markdown copied as its source."},
	{Name: "usage.open", Surfaces: chat, Doc: "The usage meter's details opened."},
	{Name: "request.answer", Surfaces: chat, Doc: "An approval, question or plan answered from the chat.", Variants: []string{"approval", "question", "plan"}, Results: []Result{ResultApprove, ResultDeny, ResultAnswer, ResultError}, Errors: true},
	// The hub's page.
	{Name: "hub.open_agent", Surfaces: hub, Doc: "An instance's chat opened in the hub.", Agent: true},
	{Name: "hub.update", Surfaces: hub, Doc: "Tendyard updated on one instance or on all.", Variants: []string{"one", "all"}, Results: doneErr, Errors: true},
	{Name: "hub.agent_update", Surfaces: hub, Doc: "An agent CLI updated from the hub.", Agent: true, Results: doneErr, Errors: true},
	{Name: "hub.dispatch_start", Surfaces: hub, Doc: "A GitHub issue dispatched to a machine, from a hub before 7.0.", Agent: true, Results: doneErr, Errors: true},
	{Name: "hub.filter", Surfaces: hub, Doc: "A filter chip of the instance list chosen.", Variants: []string{"all", "needs-you", "working", "unread", "offline", "agent"}},
	{Name: "hub.group", Surfaces: hub, Doc: "An instance put in a group, or taken out.", Variants: []string{"set", "clear"}},
	{Name: "hub.pin", Surfaces: hub, Doc: "An instance pinned or unpinned.", Variants: []string{"pin", "unpin"}},
	{Name: "hub.trends_range", Surfaces: hub, Doc: "The Trends card's range changed.", Variants: []string{"7d", "30d", "90d", "month", "year"}},
	{Name: "hub.trends_by", Surfaces: hub, Doc: "What splits the Trends card's bars changed.", Variants: []string{"agent", "machine", "provider", "model", "group"}},
	{Name: "hub.limits_expand", Surfaces: hub, Doc: "An account's history opened on the Usage limits card."},
	{Name: "hub.card_fold", Surfaces: hub, Doc: "A card of the Usage page folded or unfolded.", Variants: []string{"fold", "unfold"}},
	{Name: "hub.push_enable", Surfaces: hub, Doc: "Push notifications turned on in this browser.", Results: funnel, Errors: true},
	{Name: "hub.settings_tab", Surfaces: hub, Doc: "A tab of the hub's settings shown.", Variants: []string{"favorites", "providers", "github", "machines", "devices", "insights", "tasks", "accounts", "organization"}},
	{Name: "hub.insights_range", Surfaces: hub, Doc: "The Insights card's range changed.", Variants: []string{"7d", "30d", "90d"}},
	{Name: "hub.assign", Surfaces: hub, Doc: "A task handed to an agent from the hub's page: in the conversation it has (same) or a new one.", Agent: true, Variants: []string{"same", "new"}, Results: doneErr, Errors: true},
	{Name: "hub.inbox_open", Surfaces: hub, Doc: "The Inbox opened from another page."},
	{Name: "hub.inbox_answer", Surfaces: hub, Doc: "A request answered on the hub's page, without opening its agent.", Variants: []string{"approval", "question", "plan"}, Results: doneErr, Errors: true},
	{Name: "hub.tasks_open", Surfaces: hub, Doc: "The Tasks page opened."},
	{Name: "hub.issues_open", Surfaces: hub, Doc: "The Issues page opened."},
	{Name: "hub.issue_hand", Surfaces: hub, Doc: "An issue taken to the hand-out box, for an agent."},
	{Name: "hub.issue_comment", Surfaces: hub, Doc: "A comment added to an issue: from the Issues page (issue) or a task's panel (task); never what it says.", Variants: []string{"issue", "task"}, Results: doneErr, Errors: true},
	{Name: "hub.usage_open", Surfaces: hub, Doc: "The Usage page opened."},
	{Name: "hub.tasks_search", Surfaces: hub, Doc: "The task cards searched, or filtered by how they ended or to those handed out; never what for.", Variants: []string{"text", "status", "handed"}},
	{Name: "hub.task_open", Surfaces: hub, Doc: "A task card opened.", Agent: true},
	{Name: "hub.task_show", Surfaces: hub, Doc: "A task shown in its agent's conversation, from its card.", Agent: true},
	{Name: "hub.task_review", Surfaces: hub, Doc: "A task card reviewed, or its review taken back.", Variants: []string{"accepted", "redo", "abandoned", "clear"}, Results: doneErr, Errors: true},
	{Name: "hub.task_delete", Surfaces: hub, Doc: "A task card's content deleted.", Results: doneErr, Errors: true},
	// Both pages.
	{Name: "dialog.open", Surfaces: pages, Doc: "A dialog opened; with dialog.end, the card's funnels.", Variants: Dialogs, Dialog: true},
	{Name: "dialog.end", Surfaces: pages, Doc: "A dialog closed: done (it did what it is for), or cancelled.", Variants: Dialogs, Results: funnel, Errors: true},
	{Name: "error.shown", Surfaces: pages, Doc: "An error the page showed the user (a toast or banner), by code.", Variants: []string{"toast", "banner"}, Errors: true},
	// The instance, of its agent: friction no page sees.
	{Name: "request.wait", Surfaces: instance, Doc: "How long an approval, question or plan waited for its answer, and how it ended; device and framed when the chat that answered said.", Variants: []string{"approval", "question", "plan"}, Results: []Result{ResultApprove, ResultDeny, ResultAnswer, ResultCancel}, Duration: true, Agent: true},
	{Name: "agent.limit_stop", Surfaces: instance, Doc: "A usage limit stopped the agent's turn.", Agent: true},
	{Name: "agent.turn_failed", Surfaces: instance, Doc: "A turn ended in an error (not a usage limit).", Agent: true},
	{Name: "agent.error", Surfaces: instance, Doc: "The agent reported an error or a warning.", Variants: []string{"error", "warning"}, Agent: true},
	{Name: "agent.restart", Surfaces: instance, Doc: "The agent restarted, or exited or failed.", Variants: []string{"restarting", "exited", "failed"}, Agent: true},
	{Name: "agent.login_required", Surfaces: instance, Doc: "The agent stopped for a login.", Agent: true},
	{Name: "instance.update", Surfaces: instance, Doc: "Tendyard updated itself in place (POST /update), and how that went.", Results: doneErr, Errors: true, Agent: true},
	{Name: "agent_cli.update", Surfaces: instance, Doc: "The agent's CLI updated (POST /agent/update), and how that went.", Results: doneErr, Errors: true, Agent: true},
}

// byName is the vocabulary by event name.
var byName = func() map[string]*Def {
	m := make(map[string]*Def, len(Vocabulary))
	for i := range Vocabulary {
		m[Vocabulary[i].Name] = &Vocabulary[i]
	}
	return m
}()

// Lookup returns the definition of the event name.
func Lookup(name string) (Def, bool) {
	d, ok := byName[name]
	if !ok {
		return Def{}, false
	}
	return *d, true
}

// Names are the events from surface, in the vocabulary's order.
func Names(surface Surface) []string {
	var names []string
	for _, d := range Vocabulary {
		if slices.Contains(d.Surfaces, surface) {
			names = append(names, d.Name)
		}
	}
	return names
}

// EventName is an event's name, which the schemas list as an enum.
type EventName string

func (n EventName) Schema(r huma.Registry) *huma.Schema {
	values := make([]EventName, len(Vocabulary))
	for i, d := range Vocabulary {
		values[i] = EventName(d.Name)
	}
	return util.OpenAPISchema(r, "InsightsEventName", values)
}

// Feature is an event of a page that says it was used for something.
type Feature struct {
	Name    string
	Surface Surface
}

// IsFeature reports whether the event name from surface says a page was
// used for something: not a dialog's funnel, nor an error, nor what an
// instance saw of its agent.
func IsFeature(name string, surface Surface) bool {
	return surface != SurfaceInstance && name != "dialog.open" && name != "dialog.end" && name != "error.shown"
}

// Features are the vocabulary's features, in its order.
func Features() []Feature {
	var all []Feature
	for _, d := range Vocabulary {
		for _, s := range d.Surfaces {
			if IsFeature(d.Name, s) {
				all = append(all, Feature{d.Name, s})
			}
		}
	}
	return all
}
