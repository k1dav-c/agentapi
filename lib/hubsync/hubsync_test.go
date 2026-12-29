package hubsync_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hubsync"
)

// An answer opens with its secret and as its own route's only. lib/provider
// and lib/hub test the sync itself.
func TestSealIsPerSecretAndRoute(t *testing.T) {
	t.Parallel()
	answer, err := hubsync.Answer("key", "logins", "n", []byte("plain"))
	require.NoError(t, err)
	assert.Equal(t, "n", answer.Nonce)
	assert.NotEmpty(t, answer.Proof)
	plain, err := hubsync.Open("key", "logins", answer.Sealed)
	require.NoError(t, err)
	assert.Equal(t, "plain", string(plain))
	_, err = hubsync.Open("other", "logins", answer.Sealed)
	assert.Error(t, err)
	_, err = hubsync.Open("key", "providers", answer.Sealed)
	assert.Error(t, err)
	_, err = hubsync.Open("key", "logins", "AAAA")
	assert.Error(t, err)
}
