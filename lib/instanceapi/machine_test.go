package instanceapi_test

import (
	"crypto/ecdh"
	"crypto/rand"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
)

func TestClaimedMachine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		instance instanceapi.WebhookInstance
		want     string
		err      bool
	}{
		{instance: instanceapi.WebhookInstance{ID: "dev-1:3285", Hostname: "dev-1"}, want: "dev-1"},
		{instance: instanceapi.WebhookInstance{ID: "dev-1:3285"}, want: "dev-1"},
		{instance: instanceapi.WebhookInstance{ID: "host~dev-1", Hostname: "dev-1"}, want: "dev-1"},
		{instance: instanceapi.WebhookInstance{ID: "agentapi-hub-join-check", Hostname: "dev-1"}, want: "dev-1"},
		{instance: instanceapi.WebhookInstance{ID: "agentapi-hub-join-check"}, want: ""},
		{instance: instanceapi.WebhookInstance{ID: "dev-2:3285", Hostname: "dev-1"}, want: "dev-1"},
		{instance: instanceapi.WebhookInstance{ID: "api", Hostname: "dev-1"}, want: "dev-1"},
		{instance: instanceapi.WebhookInstance{ID: "host~dev-2", Hostname: "dev-1"}, err: true},
	} {
		got, err := instanceapi.ClaimedMachine(tc.instance)
		if tc.err {
			assert.Error(t, err, tc.instance.ID)
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, tc.want, got, tc.instance.ID)
	}
}

func TestDeriveMachineKey(t *testing.T) {
	t.Parallel()
	machine, err := ecdh.X25519().GenerateKey(rand.Reader)
	require.NoError(t, err)
	hub, err := ecdh.X25519().GenerateKey(rand.Reader)
	require.NoError(t, err)
	onMachine, err := instanceapi.DeriveMachineKey(machine, hub.PublicKey(), "dev-1", machine.PublicKey(), hub.PublicKey())
	require.NoError(t, err)
	onHub, err := instanceapi.DeriveMachineKey(hub, machine.PublicKey(), "dev-1", machine.PublicKey(), hub.PublicKey())
	require.NoError(t, err)
	assert.Equal(t, onMachine, onHub)
	assert.Len(t, onMachine, len(instanceapi.MachineKeyPrefix)+43)
	other, err := instanceapi.DeriveMachineKey(hub, machine.PublicKey(), "dev-2", machine.PublicKey(), hub.PublicKey())
	require.NoError(t, err)
	assert.NotEqual(t, onHub, other, "bound to the machine's name")
	decoded, err := instanceapi.DecodePublicKey(instanceapi.EncodePublicKey(hub.PublicKey()))
	require.NoError(t, err)
	assert.True(t, decoded.Equal(hub.PublicKey()))
	_, err = instanceapi.DecodePublicKey("nope")
	assert.Error(t, err)
}
