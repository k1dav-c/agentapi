package host

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePorts(t *testing.T) {
	first, last, err := parsePorts("4100-4199")
	require.NoError(t, err)
	assert.Equal(t, 4100, first)
	assert.Equal(t, 4199, last)
	first, last, err = parsePorts("5000")
	require.NoError(t, err)
	assert.Equal(t, [2]int{5000, 5000}, [2]int{first, last})
	for _, bad := range []string{"", "a-b", "200-100", "0-10", "1-70000"} {
		_, _, err := parsePorts(bad)
		assert.Error(t, err, bad)
	}
}

func TestConfigDefaults(t *testing.T) {
	home := t.TempDir()
	config, err := Config{Agents: []string{"native-demo"}, Scan: []string{"~/src"}, AgentAPI: "/bin/agentapi"}.withDefaults(home)
	require.NoError(t, err)
	assert.Equal(t, DefaultPort, config.Port)
	assert.Equal(t, home+"/work", config.Workdir)
	assert.Equal(t, []string{home + "/work", home + "/src"}, config.Scan)
	assert.Equal(t, "native-demo", config.Agent)
	assert.Equal(t, home+"/.agentapi/host.token", config.TokenFile)
	assert.True(t, config.CloneMissing())
	assert.Equal(t, []string{"pi", "--approve"}, config.AgentCommands["pi"])

	_, err = Config{Agents: []string{"aider"}}.withDefaults(home)
	assert.ErrorContains(t, err, "no command")
	_, err = Config{Agents: []string{"native-demo"}, Agent: "claude"}.withDefaults(home)
	assert.ErrorContains(t, err, "isn't one of")
}
