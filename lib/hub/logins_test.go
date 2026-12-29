package hub_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub"
	"github.com/coder/agentapi/lib/hub/logins"
	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/hubsync"
	"github.com/coder/agentapi/lib/instanceapi"
)

// loginsOf asks the hub for machine's login tokens, signed with key.
func loginsOf(t *testing.T, hubURL, key, machine string) (int, []hublogin.Login) {
	t.Helper()
	body, err := json.Marshal(hubsync.Request{Nonce: "n-" + machine, Machine: machine})
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, hubURL+hublogin.SyncPath, bytes.NewReader(body))
	require.NoError(t, err)
	instanceapi.SignRequest(req, key, body)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}
	assert.NotContains(t, string(data), "oat01", "the answer is sealed")
	var answer hubsync.Response
	require.NoError(t, json.Unmarshal(data, &answer))
	got, err := hublogin.Open(key, answer.Sealed)
	require.NoError(t, err)
	return resp.StatusCode, got
}

func readLogins(t *testing.T, hubURL string) []logins.LoginView {
	t.Helper()
	var raw json.RawMessage
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubURL+"/api/logins", hubToken, nil, &raw))
	assert.NotContains(t, string(raw), "oat01", "no answer has a token")
	var body logins.LoginsBody
	require.NoError(t, json.Unmarshal(raw, &body))
	return body.Logins
}

type m = map[string]any

func TestHubLogins(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "hub.json")
	clock := quartz.NewMock(t)
	clock.Set(time.Now())
	hubURL := startHubWith(t, hub.Config{StatePath: statePath, Clock: clock}, false).URL
	keyA, _ := joinMachine(t, hubURL, "", "dev-a")
	keyB, _ := joinMachine(t, hubURL, "", "dev-b")
	day := func(days int) string { return clock.Now().UTC().AddDate(0, 0, days).Format(time.DateOnly) }

	post := func(body m) (int, logins.LoginView) {
		t.Helper()
		var view logins.LoginView
		code := request(t, http.MethodPost, hubURL+"/api/logins", hubToken, body, &view)
		return code, view
	}
	// A token copied from a terminal, broken over two lines.
	code, team := post(m{"name": "Team", "agent": "claude", "token": " sk-ant-oat01-one\n two\n", "expires_on": day(2), "machines": []string{"dev-a"}})
	require.Equal(t, http.StatusCreated, code)
	assert.Equal(t, "Team", team.Name)
	require.Len(t, team.Machines, 1)
	assert.Nil(t, team.Machines[0].TakenAt)

	// Only the machine picked gets it.
	_, got := loginsOf(t, hubURL, keyA, "dev-a")
	require.Len(t, got, 1)
	assert.Equal(t, "sk-ant-oat01-onetwo", got[0].Token)
	assert.NotNil(t, readLogins(t, hubURL)[0].Machines[0].TakenAt)
	status, got := loginsOf(t, hubURL, keyB, "dev-b")
	assert.Equal(t, http.StatusOK, status)
	assert.Empty(t, got)
	status, _ = loginsOf(t, hubURL, keyB, "dev-a")
	assert.Equal(t, http.StatusUnauthorized, status, "B can't ask as A")
	status, _ = loginsOf(t, hubURL, hubSecret, "dev-a")
	assert.Equal(t, http.StatusUnauthorized, status, "nor can the shared secret")

	// What the hub refuses changes nothing.
	for name, tc := range map[string]struct {
		body m
		code int
	}{
		"another for the same agent":   {m{"name": "x", "agent": "claude", "token": "t", "machines": []string{"dev-a"}}, http.StatusConflict},
		"a machine without its key":    {m{"name": "x", "agent": "claude", "token": "t", "machines": []string{"dev-c"}}, http.StatusBadRequest},
		"no token":                     {m{"name": "x", "agent": "claude", "machines": []string{}}, http.StatusBadRequest},
		"no name":                      {m{"name": " ", "agent": "claude", "token": "t", "machines": []string{}}, http.StatusBadRequest},
		"an agent without such tokens": {m{"name": "x", "agent": "pi", "token": "t", "machines": []string{}}, http.StatusBadRequest},
		"an Anthropic API key":         {m{"name": "x", "agent": "claude", "token": "sk-ant-api03-x", "machines": []string{}}, http.StatusBadRequest},
		"an OpenAI API key":            {m{"name": "x", "agent": "codex", "token": "sk-proj-x", "machines": []string{}}, http.StatusBadRequest},
		"a login file":                 {m{"name": "x", "agent": "codex", "token": ` {"tokens":{}}`, "machines": []string{}}, http.StatusBadRequest},
		"a day that is over":           {m{"name": "x", "agent": "codex", "token": "t", "expires_on": day(-1), "machines": []string{}}, http.StatusBadRequest},
		"no day":                       {m{"name": "x", "agent": "codex", "token": "t", "expires_on": "soon", "machines": []string{}}, http.StatusBadRequest},
		"no machines field":            {m{"name": "x", "agent": "codex", "token": "t"}, http.StatusBadRequest},
	} {
		code, _ := post(tc.body)
		assert.Equal(t, tc.code, code, name)
	}
	assert.Len(t, readLogins(t, hubURL), 1)
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodGet, hubURL+"/api/logins", "", nil, nil))

	// A machine can have one for each agent.
	code, _ = post(m{"name": "Codex", "agent": "codex", "token": "at-1", "machines": []string{"dev-a"}})
	require.Equal(t, http.StatusCreated, code)
	_, got = loginsOf(t, hubURL, keyA, "dev-a")
	assert.Len(t, got, 2)

	// A change without the token keeps it.
	put := func(body m) int {
		t.Helper()
		return request(t, http.MethodPut, hubURL+"/api/logins/"+team.ID, hubToken, body, nil)
	}
	require.Equal(t, http.StatusOK, put(m{"name": "Team 2", "agent": "claude", "expires_on": day(2), "machines": []string{"dev-b"}}))
	_, got = loginsOf(t, hubURL, keyB, "dev-b")
	require.Len(t, got, 1)
	assert.Equal(t, "sk-ant-oat01-onetwo", got[0].Token)
	_, got = loginsOf(t, hubURL, keyA, "dev-a")
	assert.Len(t, got, 1, "taken back from A")
	assert.Equal(t, http.StatusBadRequest, put(m{"name": "x", "agent": "codex", "machines": []string{}}))
	assert.Equal(t, http.StatusNotFound, request(t, http.MethodPut, hubURL+"/api/logins/none", hubToken, m{"name": "x", "machines": []string{}}, nil))

	// They outlive a restart.
	stopHub(t, hubURL)
	hubURL = startHubWith(t, hub.Config{StatePath: statePath, Clock: clock}, false).URL
	_, got = loginsOf(t, hubURL, keyB, "dev-b")
	require.Len(t, got, 1)
	assert.Equal(t, "Team 2", got[0].Name)

	// Not once its last day is over, though the hub still lists it.
	clock.Set(clock.Now().AddDate(0, 0, 3))
	assert.Len(t, readLogins(t, hubURL), 2)
	require.Equal(t, http.StatusOK, put(m{"name": "Team 3", "expires_on": team.ExpiresOn, "machines": []string{"dev-b"}}), "its other fields can still change")

	// A revoked machine loses its tokens, also once it joins again.
	require.Equal(t, http.StatusOK, put(m{"name": "Team", "machines": []string{"dev-b"}}))
	require.Equal(t, http.StatusNoContent, request(t, http.MethodPost, hubURL+"/api/machines/dev-b/revoke", hubToken, nil, nil))
	assert.Empty(t, readLogins(t, hubURL)[0].Machines)

	require.Equal(t, http.StatusNoContent, request(t, http.MethodDelete, hubURL+"/api/logins/"+team.ID, hubToken, nil, nil))
	assert.Equal(t, http.StatusNotFound, request(t, http.MethodDelete, hubURL+"/api/logins/"+team.ID, hubToken, nil, nil))
	assert.Len(t, readLogins(t, hubURL), 1)
}

// An instance gets its machine's token through its sync, keeps it sealed
// for a start without the hub, and drops it once the hub took it back.
func TestHubLoginSync(t *testing.T) {
	hubURL := startHubWith(t, hub.Config{}, false).URL
	hostname, err := os.Hostname()
	require.NoError(t, err)
	key, _ := joinMachine(t, hubURL, "", hostname)
	var view logins.LoginView
	require.Equal(t, http.StatusCreated, request(t, http.MethodPost, hubURL+"/api/logins", hubToken,
		m{"name": "Team", "agent": "claude", "token": "sk-ant-oat01-x", "machines": []string{hostname}}, &view))

	cache := hublogin.CachePath(filepath.Join(t.TempDir(), "config.yaml"))
	url := hubURL + "/hooks"
	theHub := func() (string, string) { return url, key }
	source := hublogin.NewSource(instanceapi.AgentTypeClaude, nil)
	sync := source.Sync(theHub, cache, nil)
	require.NoError(t, sync.Sync(context.Background()))
	login, _ := source.Take()
	require.NotNil(t, login)
	assert.Equal(t, []string{"CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-x"}, login.Env())
	codex := hublogin.NewSource(instanceapi.AgentTypeCodex, nil)
	require.NoError(t, codex.Sync(theHub, "", nil).Sync(context.Background()))
	login, _ = codex.Take()
	assert.Nil(t, login, "it isn't Codex's")

	data, err := os.ReadFile(cache)
	require.NoError(t, err)
	assert.False(t, strings.Contains(string(data), "oat01"), "sealed")
	next := hublogin.NewSource(instanceapi.AgentTypeClaude, nil)
	next.Sync(theHub, cache, nil).Restore()
	login, _ = next.Take()
	require.NotNil(t, login)

	require.Equal(t, http.StatusNoContent, request(t, http.MethodDelete, hubURL+"/api/logins/"+view.ID, hubToken, nil, nil))
	require.NoError(t, sync.Sync(context.Background()))
	login, _ = source.Take()
	assert.Nil(t, login)

	// Another hub: the previous one's token goes at once.
	url = "http://127.0.0.1:1/hooks"
	nextSync := next.Sync(theHub, cache, nil)
	nextSync.Restore()
	login, _ = next.Take()
	assert.Nil(t, login)
	assert.NoFileExists(t, cache)
}
