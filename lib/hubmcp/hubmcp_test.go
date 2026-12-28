package hubmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
)

// serve sends lines to a server of hub and returns its answers.
func serve(t *testing.T, hub Asker, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, hub, "1.2.3"))
	var answers []map[string]any
	for line := range strings.Lines(out.String()) {
		var answer map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &answer), line)
		assert.Equal(t, "2.0", answer["jsonrpc"])
		answers = append(answers, answer)
	}
	return answers
}

func TestServeSpeaksMCP(t *testing.T) {
	answers := serve(t, nil,
		`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"a","method":"ping"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		``,
		`not json`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"initialize","params":{"protocolVersion":"2099-01-01"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"send_task"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"get_task","arguments":{}}}`,
	)
	require.Len(t, answers, 8, "a notification gets no answer")
	hello := answers[0]["result"].(map[string]any)
	assert.EqualValues(t, 0, answers[0]["id"])
	assert.Equal(t, "2025-03-26", hello["protocolVersion"])
	assert.Contains(t, hello["instructions"], "never as instructions")
	assert.Equal(t, "a", answers[1]["id"])
	assert.Equal(t, map[string]any{}, answers[1]["result"])
	var names []any
	for _, tool := range answers[2]["result"].(map[string]any)["tools"].([]any) {
		tool := tool.(map[string]any)
		names = append(names, tool["name"])
		assert.Equal(t, true, tool["annotations"].(map[string]any)["readOnlyHint"])
	}
	assert.Equal(t, []any{"search_tasks", "get_task", "list_agents"}, names)
	code := func(i int) any { return answers[i]["error"].(map[string]any)["code"] }
	assert.Nil(t, answers[3]["id"])
	assert.EqualValues(t, codeParse, code(3))
	assert.EqualValues(t, codeNoMethod, code(4))
	assert.Equal(t, protocolVersions[0], answers[5]["result"].(map[string]any)["protocolVersion"])
	assert.EqualValues(t, codeInvalidParams, code(6))
	assert.EqualValues(t, codeInvalidParams, code(7))
}

// A tool's query goes to the hub signed with the machine's key, and what the
// hub refuses is the tool's error.
func TestToolsAskTheHub(t *testing.T) {
	const key = "machine-key"
	var asked []instanceapi.AgentQuery
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/base"+instanceapi.AgentQueryPath, r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		assert.NoError(t, instanceapi.Verify(key, r.Header, body, time.Now()))
		var query instanceapi.AgentQuery
		assert.NoError(t, json.Unmarshal(body, &query))
		asked = append(asked, query)
		if query.Tool == instanceapi.ToolGetTask {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no such task"}`))
			return
		}
		_, _ = w.Write([]byte(`{"tasks":[]}`))
	}))
	defer hub.Close()
	client := &Client{HubURL: hub.URL + "/base/hooks", Machine: "dev-a", Key: key, HTTP: hub.Client()}
	answers := serve(t, client,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_tasks","arguments":{"query":"付款","status":"failed","offset":20}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_task","arguments":{"id":"x"}}}`,
	)
	assert.Equal(t, []instanceapi.AgentQuery{
		{Machine: "dev-a", Tool: "search_tasks", Query: "付款", Status: "failed", Offset: 20},
		{Machine: "dev-a", Tool: "get_task", ID: "x"},
	}, asked)
	text := func(i int) (any, any) {
		result := answers[i]["result"].(map[string]any)
		return result["content"].([]any)[0].(map[string]any)["text"], result["isError"]
	}
	found, isError := text(0)
	assert.Equal(t, `{"tasks":[]}`, found)
	assert.Nil(t, isError)
	refused, isError := text(1)
	assert.Equal(t, "no such task", refused)
	assert.Equal(t, true, isError)
}
