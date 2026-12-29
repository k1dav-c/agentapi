package hub

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/coder/agentapi/lib/hub/repos"
	hubtasks "github.com/coder/agentapi/lib/hub/tasks"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

const (
	// agentQueryLimit is how many cards a search of an agent's gets at once.
	agentQueryLimit = 20
	// agentReply is how much of a card's reply an agent gets, in bytes: the
	// whole 64 KiB would fill its context.
	agentReply = 16 << 10
)

// queryAgents answers a joined machine's agents what they ask through
// agentapi mcp (POST /api/agents/query): the task cards and who the agents
// are, never changing anything. The request is signed with the machine's
// own key: the shared secret, which can't be taken back from one machine,
// doesn't do. It answers only while the user lets agents look tasks up,
// since a machine then reads what was said on all the others.
func (h *Hub) queryAgents(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<10))
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "unreadable request")
		return
	}
	var query instanceapi.AgentQuery
	if err := json.Unmarshal(body, &query); err != nil || query.Machine == "" {
		jsonapi.WriteStatus(w, http.StatusBadRequest, `send {"machine": ..., "tool": ...}`)
		return
	}
	signer, err := h.machines.Verify(query.Machine, r.Header, body)
	if err != nil {
		h.refusedSignature(r, err)
		jsonapi.WriteStatus(w, http.StatusUnauthorized, "invalid signature: "+err.Error())
		return
	}
	if signer.Shared {
		jsonapi.WriteStatus(w, http.StatusForbidden, "the machine signs with the hub's shared secret: join it again with a join code, so it has a key of its own")
		return
	}
	if !h.tasks.AgentsMayAsk() {
		jsonapi.WriteStatus(w, http.StatusForbidden, "the hub doesn't let agents look tasks up: turn it on in Hub settings → Tasks")
		return
	}
	switch query.Tool {
	case instanceapi.ToolSearchTasks:
		q, err := hubtasks.NewQuery(query.Query, query.Status, agentQueryLimit, query.Offset)
		if err != nil {
			jsonapi.WriteStatus(w, http.StatusBadRequest, err.Error())
			return
		}
		q.Kept = true
		found := hubtasks.TasksBody{Enabled: h.tasks.Enabled(), Agents: true}
		if found.Tasks, found.HasMore, err = h.tasks.List(q); err != nil {
			hubtasks.WriteError(w, err)
			return
		}
		for i := range found.Tasks {
			found.Tasks[i].MarkGone(h.taskInstances(), h.clock.Now())
		}
		jsonapi.Write(w, http.StatusOK, found)
	case instanceapi.ToolGetTask:
		card, err := h.tasks.Get(query.ID)
		if err == nil && card.DeletedAt != nil {
			err = errors.New("the user deleted this task")
			jsonapi.WriteStatus(w, http.StatusGone, err.Error())
			return
		}
		if err != nil {
			hubtasks.WriteError(w, err)
			return
		}
		card.MarkGone(h.taskInstances(), h.clock.Now())
		card.CutReply(agentReply)
		jsonapi.Write(w, http.StatusOK, card)
	case instanceapi.ToolListAgents:
		list := instanceapi.AgentList{Agents: []instanceapi.AgentInfo{}}
		found := h.repos.List(h.machineOf)
		if query.Repo != "" {
			found = repos.Find(found, query.Repo)
		}
		// Where each agent has the repository asked for.
		directory := map[string]string{}
		for _, repo := range found {
			list.Repos = append(list.Repos, instanceapi.MachineRepo{Name: repo.Name, Machine: repo.Machine, Directory: repo.Path, Branch: repo.Branch, UsedAt: repo.UsedAt})
			for _, id := range repo.Instances {
				if query.Repo != "" && directory[id] == "" {
					directory[id] = repo.Path
				}
			}
		}
		for _, i := range h.store.list() {
			if query.Repo != "" && directory[i.ID] == "" {
				continue
			}
			info := instanceapi.AgentInfo{
				ID: i.ID, Name: i.Name, Agent: i.AgentType, Machine: i.Hostname, Directory: i.CWD, Group: i.Group,
				State: i.State, ChangedAt: i.ChangedAt, RepoDirectory: directory[i.ID],
			}
			if i.Summary != nil {
				info.Title = i.Summary.Title
			}
			list.Agents = append(list.Agents, info)
		}
		jsonapi.Write(w, http.StatusOK, list)
	default:
		jsonapi.WriteStatus(w, http.StatusBadRequest, "tool must be search_tasks, get_task or list_agents")
	}
}
