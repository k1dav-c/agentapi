package server

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/gitdraft"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/demo"
)

func TestNativeFactoryDemo(t *testing.T) {
	t.Parallel()
	factory, err := nativeFactory(instanceapi.AgentTypeCustom, nativeAdapterConfig{Program: "native-demo"})
	require.NoError(t, err)
	adapter, err := factory(native.Resume{})
	require.NoError(t, err)
	assert.True(t, adapter.Capabilities().Steer)
	require.NoError(t, adapter.Close())

	// Only the exact program name selects the demo.
	_, err = nativeFactory(instanceapi.AgentTypeCustom, nativeAdapterConfig{Program: "/usr/bin/native-demo"})
	assert.ErrorContains(t, err, "not a custom agent")
}

func TestDemoPosesAsAnAgent(t *testing.T) {
	t.Parallel()
	for _, agentType := range []instanceapi.AgentType{instanceapi.AgentTypeClaude, instanceapi.AgentTypeCodex, instanceapi.AgentTypePi, instanceapi.AgentTypeAgy} {
		factory, err := nativeFactory(agentType, nativeAdapterConfig{Program: "native-demo"})
		require.NoError(t, err)
		adapter, err := factory(native.Resume{})
		require.NoError(t, err)
		_, isDemo := adapter.(*demo.Adapter)
		assert.True(t, isDemo, agentType)
	}
}

func TestAgyFactory(t *testing.T) {
	t.Parallel()
	_, err := nativeFactory(instanceapi.AgentTypeAgy, nativeAdapterConfig{Program: "agy", Args: []string{"--sandbox"}})
	require.NoError(t, err)
	_, err = nativeFactory(instanceapi.AgentTypeAgy, nativeAdapterConfig{Program: "agy", Args: []string{"-p", "hello"}})
	assert.ErrorContains(t, err, "-p")
}

// Every agent type has a spec, and every spec an agent.
func TestAgentSpecs(t *testing.T) {
	t.Parallel()
	agents := instanceapi.Agents()
	require.Len(t, agentSpecs, len(agents))
	for _, agent := range agents {
		spec, ok := agentSpecs[agent.Type]
		require.True(t, ok, agent.Name)
		assert.Equal(t, agent.Demo(), spec.factory == nil, agent.Name)
		assert.Equal(t, spec.update == nil, spec.cli == nil, agent.Name)
	}
	assert.Equal(t, "claude, codex, pi, agy, native-demo", agentNames)
	assert.Equal(t, "Claude Code, Codex, Pi and Antigravity CLI", nativeAgents)
}

func TestIsCLI(t *testing.T) {
	t.Parallel()
	codex := agentSpecs[instanceapi.AgentTypeCodex]
	for _, program := range []string{"codex", "/usr/local/bin/codex", "codex.exe"} {
		assert.True(t, codex.isCLI(program), program)
	}
	for _, program := range []string{"python3", "codex-wrapper.sh", "/opt/codex/run", "npx"} {
		assert.False(t, codex.isCLI(program), program)
	}
	pi := agentSpecs[instanceapi.AgentTypePi]
	assert.True(t, pi.isCLI("pi"))
	assert.True(t, pi.isCLI("/home/me/.local/bin/pi"))
	assert.False(t, pi.isCLI("pi-wrapper"))
	assert.False(t, pi.isCLI("/usr/bin/codex"))
	claude := agentSpecs[instanceapi.AgentTypeClaude]
	assert.True(t, claude.isCLI("claude"))
	assert.True(t, claude.isCLI("/home/me/.local/bin/claude"))
	assert.False(t, claude.isCLI("fakeclaude"))
	agyCLI := agentSpecs[instanceapi.AgentTypeAgy]
	assert.True(t, agyCLI.isCLI("agy"))
	assert.True(t, agyCLI.isCLI("/home/me/.local/bin/agy"))
	assert.False(t, agyCLI.isCLI("agy-wrapper"))
}

// Claude Code and Codex draft commit messages through their CLI;
// native-demo with a canned draft; the others can't.
func TestGitDraftAgent(t *testing.T) {
	t.Parallel()
	assert.Equal(t, gitdraft.Claude("/bin/claude", nil), gitDraftAgent(instanceapi.AgentTypeClaude, "/bin/claude", nil))
	assert.Equal(t, gitdraft.Codex("codex", nil), gitDraftAgent(instanceapi.AgentTypeCodex, "codex", nil))
	assert.Equal(t, gitdraft.Demo(), gitDraftAgent(instanceapi.AgentTypeClaude, demo.Program, nil))
	assert.Nil(t, gitDraftAgent(instanceapi.AgentTypePi, "pi", nil))
	assert.Nil(t, gitDraftAgent(instanceapi.AgentTypeAgy, "agy", nil))
}
