package hublogin_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/instanceapi"
)

func TestSource(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	s := hublogin.NewSource(instanceapi.AgentTypeCodex, func() time.Time { return now })
	login, refused := s.Take()
	assert.Nil(t, login)
	assert.Nil(t, refused)

	s.Set([]hublogin.Login{
		{Name: "Claude", Agent: instanceapi.AgentTypeClaude, Token: "c"},
		{Name: "Codex", Agent: instanceapi.AgentTypeCodex, Token: "x", ExpiresOn: "2026-12-29"},
	})
	login, _ = s.Take()
	assert.Equal(t, []string{"CODEX_ACCESS_TOKEN=x"}, login.Env())

	// A draft runs on it only while the agent does.
	assert.Empty(t, s.Env())
	s.Using(login)
	assert.Equal(t, []string{"CODEX_ACCESS_TOKEN=x"}, s.Env())
	s.Using(nil)
	assert.Empty(t, s.Env())

	// Refused: not again for a while, unless it is another token.
	s.Refused(login)
	login, refused = s.Take()
	assert.Nil(t, login)
	assert.Equal(t, "Codex", refused.Name)
	now = now.Add(6 * time.Minute)
	login, _ = s.Take()
	assert.NotNil(t, login)
	s.Refused(login)
	s.Set([]hublogin.Login{{Agent: instanceapi.AgentTypeCodex, Token: "y", ExpiresOn: "2026-12-29"}})
	login, _ = s.Take()
	assert.NotNil(t, login)

	// Its last day counts whole.
	now = time.Date(2026, 12, 29, 23, 59, 0, 0, time.UTC)
	login, _ = s.Take()
	assert.NotNil(t, login)
	now = now.Add(time.Minute)
	login, refused = s.Take()
	assert.Nil(t, login)
	assert.Nil(t, refused)
}

func TestNoSource(t *testing.T) {
	t.Parallel()
	s := hublogin.NewSource(instanceapi.AgentTypePi, nil)
	assert.Nil(t, s)
	s.Using(nil)
	s.Refused(nil)
	assert.Empty(t, s.Env())
	login, _ := s.Take()
	assert.Nil(t, login)
}
