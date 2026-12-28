package mcp

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/userconfig"
)

func TestJoinedNeedsAMachineKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	_, err := joined(path)
	assert.ErrorContains(t, err, "hasn't joined a hub")

	config := userconfig.Config{"webhook-url": "http://hub:3290/hooks", "webhook-secret": "shared", "hub-machine": "dev-a"}
	require.NoError(t, userconfig.Save(path, config))
	_, err = joined(path)
	assert.ErrorContains(t, err, "join code")
	assert.NotContains(t, err.Error(), `"shared"`)

	config["webhook-secret"] = instanceapi.MachineKeyPrefix + "key"
	require.NoError(t, userconfig.Save(path, config))
	client, err := joined(path)
	require.NoError(t, err)
	assert.Equal(t, "dev-a", client.Machine)
}
