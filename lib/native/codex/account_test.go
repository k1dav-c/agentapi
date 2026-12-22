package codex

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
)

// chatGPTAccount is account/read's result for a made-up ChatGPT account,
// as codex-cli 0.177 answers it.
const chatGPTAccount = `"result":{"account":{"type":"chatgpt","email":"dev@example.com","planType":"team","workspaceName":"Example"},` +
	`"userId":"user-example","requiresOpenaiAuth":true,"workspaceRouting":{"chatgptAccountId":"workspace-example","backendOrigin":"https://chatgpt.example","accountRoutingOverride":"NO_CONSTRAINT"}}`

func TestAccountIdentity(t *testing.T) {
	t.Parallel()
	decode := func(reply string) getAccountResponse {
		var msg struct {
			Result getAccountResponse `json:"result"`
		}
		require.NoError(t, json.Unmarshal([]byte("{"+reply+"}"), &msg))
		return msg.Result
	}
	got := accountIdentity(decode(chatGPTAccount), nil)
	assert.Equal(t, &agentstate.AccountIdentity{
		ID: agentstate.AccountID("codex", "workspace-example", "user-example"), Agent: "codex",
		Label: "dev@example.com", Email: "dev@example.com", Organization: "Example", Plan: "team",
	}, got)

	got = accountIdentity(decode(`"result":{"account":{"type":"chatgpt","email":"Dev@Example.com","planType":"plus"},"requiresOpenaiAuth":true}`), nil)
	require.NotNil(t, got, "an older app-server: by the email address")
	assert.Equal(t, agentstate.AccountID("codex", "email", "dev@example.com"), got.ID)

	for name, reply := range map[string]string{
		"API key":          `"result":{"account":{"type":"apiKey"},"requiresOpenaiAuth":true}`,
		"nothing to go by": `"result":{"account":{"type":"chatgpt","email":null,"planType":"plus"},"requiresOpenaiAuth":true}`,
		"none":             `"result":{"account":null,"requiresOpenaiAuth":false}`,
	} {
		assert.Nil(t, accountIdentity(decode(reply), nil), name)
	}
}

func TestRateLimitsNameTheAccount(t *testing.T) {
	h := newHarness(t, "", nil)
	h.handshakeAccount(chatGPTAccount)
	start := h.expectSent("thread/start")
	h.feedJSON(`{"id":` + string(start.ID) + `,"result":{"thread":{"id":"` + testThread + `","cwd":"/work","cliVersion":"0.177.0"},"model":"gpt-6-luna","cwd":"/work"}}`)
	h.settle()
	require.NoError(t, h.err("start"))
	h.feedJSON(`{"method":"account/rateLimits/updated","params":{"rateLimits":{"limitId":"codex","limitName":null,
		"primary":{"usedPercent":12,"windowDurationMins":300,"resetsAt":1792260000},"secondary":null}}}`)
	h.sync()
	usage := h.rec.State().Usage
	require.NotEmpty(t, usage)
	account := usage[len(usage)-1].Account
	require.NotNil(t, account)
	assert.Equal(t, "dev@example.com", account.Label)
	assert.Equal(t, "team", account.Plan)
}

// The limited turn says which subscription it ran on, also when app-server
// reported no rate limits (a workspace out of credits).
func TestLimitedTurnNamesTheAccount(t *testing.T) {
	h := newHarness(t, "", nil)
	h.handshakeAccount(chatGPTAccount)
	start := h.expectSent("thread/start")
	h.feedJSON(`{"id":` + string(start.ID) + `,"result":{"thread":{"id":"` + testThread + `","cwd":"/work","cliVersion":"0.179.0"},"model":"gpt-6-luna","cwd":"/work"}}`)
	h.settle()
	require.NoError(t, h.err("start"))
	h.beginTurn("turn-1")
	h.completeTurn("turn-1", "failed", `,"error":{"message":"Your workspace is out of credits.","codexErrorInfo":"usageLimitExceeded"}`)
	assert.Equal(t, []native.TurnResult{{
		StopReason: native.StopReasonLimited, Error: "Your workspace is out of credits.",
		AccountID: agentstate.AccountID("codex", "workspace-example", "user-example"),
	}}, snapshot(h.rec).completions)
}
