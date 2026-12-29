package hub_test

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub"
	"github.com/coder/agentapi/lib/hub/repos"
	"github.com/coder/agentapi/lib/instanceapi"
)

// reposEvent is a git.repos of the instance id on machine.
func reposEvent(delivery, id, machine string, list ...instanceapi.GitRepo) map[string]any {
	return map[string]any{
		"id": delivery, "type": instanceapi.EventGitRepos, "created_at": time.Now(),
		"instance": map[string]any{"id": id, "hostname": machine, "server_id": "s1", "agent_type": "claude"},
		"data":     instanceapi.GitReposReport{Repos: list},
	}
}

// The hub keeps which repositories each instance has, puts those of a
// machine together, and an agent finds who has one.
func TestHubKeepsGitRepos(t *testing.T) {
	config := hub.Config{StatePath: filepath.Join(t.TempDir(), "hub.json")}
	hubURL := startHubWith(t, config, false).URL
	keyA, _ := joinMachine(t, hubURL, "", "dev-a")
	keyB, _ := joinMachine(t, hubURL, "", "dev-b")
	now := time.Now()
	at := now.UTC().Truncate(time.Second)
	api := instanceapi.GitRepo{Name: "acme/api", Host: "github.com", Path: "/home/me/api", Branch: "main", UsedAt: at.Add(-time.Hour)}
	assert.Equal(t, http.StatusNotFound, postEvent(t, hubURL, reposEvent("r0", "dev-a:1", "dev-a", api), keyA, now), "sent again once the hub knows it")
	for _, e := range [][3]string{{"a1", "dev-a:1", "dev-a"}, {"a2", "dev-a:2", "dev-a"}} {
		require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, machineEvent(e[0], e[1], e[2]), keyA, now))
	}
	require.Equal(t, http.StatusNoContent, postEvent(t, hubURL, machineEvent("b1", "dev-b:1", "dev-b"), keyB, now))

	later := api
	later.Branch, later.UsedAt = "fix/cart", at
	docs := instanceapi.GitRepo{Name: "acme/api-docs", Path: "/srv/docs", UsedAt: at.Add(-2 * time.Hour)}
	bad := instanceapi.GitRepo{Name: "https://me:secret@github.com/acme/x", Path: "/x"}
	require.Equal(t, http.StatusOK, postEvent(t, hubURL, reposEvent("r1", "dev-a:1", "dev-a", api, bad), keyA, now))
	require.Equal(t, http.StatusOK, postEvent(t, hubURL, reposEvent("r2", "dev-a:2", "dev-a", later), keyA, now))
	require.Equal(t, http.StatusOK, postEvent(t, hubURL, reposEvent("r3", "dev-b:1", "dev-b", docs), keyB, now))
	assert.Equal(t, http.StatusForbidden, postEvent(t, hubURL, reposEvent("r4", "dev-a:1", "dev-b", docs), keyB, now), "another machine's instance")

	list := func() []repos.Repo {
		var body repos.ReposBody
		require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubURL+"/api/repos", hubToken, nil, &body))
		return body.Repos
	}
	assert.Equal(t, []repos.Repo{
		{GitRepo: later, Machine: "dev-a", Instances: []string{"dev-a:1", "dev-a:2"}},
		{GitRepo: docs, Machine: "dev-b", Instances: []string{"dev-b:1"}},
	}, list())
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodGet, hubURL+"/api/repos", "", nil, nil))

	require.Equal(t, http.StatusOK, request(t, http.MethodPut, hubURL+"/api/tasks/settings", hubToken, map[string]bool{"agents": true}, nil))
	var found instanceapi.AgentList
	status, _ := ask(t, hubURL, keyB, instanceapi.AgentQuery{Machine: "dev-b", Tool: instanceapi.ToolListAgents, Repo: "API"}, &found)
	require.Equal(t, http.StatusOK, status)
	require.Len(t, found.Agents, 2, "the name whole, before the names it is in")
	assert.Equal(t, "/home/me/api", found.Agents[0].RepoDirectory)
	assert.Equal(t, []instanceapi.MachineRepo{{Name: "acme/api", Machine: "dev-a", Directory: "/home/me/api", Branch: "fix/cart", UsedAt: at}}, found.Repos)
	found = instanceapi.AgentList{}
	status, _ = ask(t, hubURL, keyB, instanceapi.AgentQuery{Machine: "dev-b", Tool: instanceapi.ToolListAgents}, &found)
	require.Equal(t, http.StatusOK, status)
	assert.Len(t, found.Agents, 3)
	assert.Len(t, found.Repos, 2)

	// One that no longer says, and one the hub forgets.
	require.Equal(t, http.StatusOK, postEvent(t, hubURL, reposEvent("r5", "dev-a:2", "dev-a"), keyA, now))
	assert.Equal(t, []string{"dev-a:1"}, list()[0].Instances)
	require.Less(t, request(t, http.MethodDelete, hubURL+"/api/instances/dev-a:1", hubToken, nil, nil), 300)
	assert.Len(t, list(), 1)
}
