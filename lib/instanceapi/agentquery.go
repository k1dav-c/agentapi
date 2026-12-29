package instanceapi

import "time"

// AgentQueryPath is the hub's route where an agent on a joined machine looks
// up the hub's task cards and agents (agentapi mcp): an [AgentQuery] signed
// with the machine's own key, as webhook events are. The hub answers only
// while its user lets agents look tasks up.
const AgentQueryPath = "/api/agents/query"

// AgentQueryEvent is the event header of a query.
const AgentQueryEvent = "agents.query"

// The tools of agentapi mcp, by the names agents call them.
const (
	ToolSearchTasks = "search_tasks"
	ToolGetTask     = "get_task"
	ToolListAgents  = "list_agents"
)

// AgentQuery is the body of a query: a tool and what it takes.
type AgentQuery struct {
	// Machine is the machine whose key signs it.
	Machine string `json:"machine"`
	Tool    string `json:"tool"`
	// Query, Status and Offset are search_tasks'.
	Query  string `json:"query,omitempty"`
	Status string `json:"status,omitempty"`
	Offset int    `json:"offset,omitempty"`
	// ID is get_task's.
	ID string `json:"id,omitempty"`
	// Repo is list_agents': only the agents that have the repository.
	Repo string `json:"repo,omitempty"`
}

// AgentInfo is an agent as list_agents says it: who and where it is, and
// what it does; no address or token.
type AgentInfo struct {
	ID        string    `json:"id"`
	Name      string    `json:"name,omitempty"`
	Agent     AgentType `json:"agent,omitempty"`
	Machine   string    `json:"machine,omitempty"`
	Directory string    `json:"directory,omitempty"`
	Group     string    `json:"group,omitempty"`
	State     State     `json:"state"`
	Title     string    `json:"title,omitempty"`
	ChangedAt time.Time `json:"changed_at,omitzero"`
	// RepoDirectory is where the agent has the repository asked for.
	RepoDirectory string `json:"repo_directory,omitempty"`
}

// MachineRepo is a git repository on a machine, as list_agents says it.
type MachineRepo struct {
	Name      string    `json:"name"`
	Machine   string    `json:"machine,omitempty"`
	Directory string    `json:"directory"`
	Branch    string    `json:"branch,omitempty"`
	UsedAt    time.Time `json:"used_at,omitzero"`
}

// AgentList is the answer to list_agents.
type AgentList struct {
	Agents []AgentInfo `json:"agents"`
	// Repos are the git repositories the agents' machines have, the last
	// used first; with a repository asked for, only that one.
	Repos []MachineRepo `json:"repos,omitempty"`
}
