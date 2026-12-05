package instanceapi

import (
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/util"
)

// AgentCLI is the agent's CLI (Claude Code, Codex, ...): its version, and
// how far an update of it through the API (POST /agent/update) is.
type AgentCLI struct {
	Version string `json:"version" doc:"The version of the agent's CLI, as its --version says, read when AgentAPI starts and after an update or a restart that updates it; empty when unknown (native-demo, a wrapper that doesn't say)."`
	// Updatable: the agent has an update command and the program is that
	// CLI, not a wrapper.
	Updatable bool `json:"updatable" doc:"The agent's CLI has a command that updates it (Claude Code: claude update, Codex: codex update, Pi: pi update --self) and AgentAPI runs that CLI itself, not a wrapper, so POST /agent/update can update it. Whether updates through the API are on is the summary's update.allowed."`
	// Update is the last update asked for since AgentAPI started.
	Update *AgentCLIUpdate `json:"update,omitempty" doc:"The last update of the agent's CLI asked for (POST /agent/update) since AgentAPI started; missing before any."`
}

// Clone returns a copy of a that shares nothing with it.
func (a *AgentCLI) Clone() *AgentCLI {
	if a == nil {
		return nil
	}
	c := *a
	if a.Update != nil {
		update := *a.Update
		c.Update = &update
	}
	return &c
}

// AgentUpdateState is where an update of the agent's CLI is.
type AgentUpdateState string

const (
	// AgentUpdateStateUpdating: the CLI's update command runs.
	AgentUpdateStateUpdating AgentUpdateState = "updating"
	// AgentUpdateStateWaiting: it waits for the agent to be idle to
	// restart it.
	AgentUpdateStateWaiting    AgentUpdateState = "waiting"
	AgentUpdateStateRestarting AgentUpdateState = "restarting"
	AgentUpdateStateDone       AgentUpdateState = "done"
	AgentUpdateStateFailed     AgentUpdateState = "failed"
)

var AgentUpdateStateValues = []AgentUpdateState{
	AgentUpdateStateUpdating, AgentUpdateStateWaiting, AgentUpdateStateRestarting,
	AgentUpdateStateDone, AgentUpdateStateFailed,
}

func (s AgentUpdateState) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "AgentUpdateState", AgentUpdateStateValues)
}

// AgentUpdateWhen is when an update of the agent's CLI restarts the agent.
type AgentUpdateWhen string

const (
	AgentUpdateWhenIdle AgentUpdateWhen = "idle"
	AgentUpdateWhenNow  AgentUpdateWhen = "now"
)

var AgentUpdateWhenValues = []AgentUpdateWhen{AgentUpdateWhenIdle, AgentUpdateWhenNow}

func (w AgentUpdateWhen) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "AgentUpdateWhen", AgentUpdateWhenValues)
}

// AgentCLIUpdate is how far an update of the agent's CLI is.
type AgentCLIUpdate struct {
	State AgentUpdateState `json:"state" doc:"updating (the CLI's update command runs), waiting (for the agent to be idle to restart it), restarting (the agent, on its session), done or failed. done with from equal to to: the CLI was up to date, and the agent wasn't restarted."`
	When  AgentUpdateWhen  `json:"when" doc:"When the update restarts the agent: idle (once no turn runs and no request is open) or now (interrupting it)."`
	From  string           `json:"from" doc:"The version before the update; empty when unknown."`
	To    string           `json:"to" doc:"The version the update installed; empty until it is known."`
	Error string           `json:"error" doc:"Why the update failed (state failed): the end of the update command's output, or why the agent didn't restart; empty otherwise."`
	At    time.Time        `json:"at" doc:"When the state last changed."`
}
