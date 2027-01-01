package httpapi

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/logctx"
	"github.com/coder/agentapi/lib/userconfig"
	"github.com/coder/agentapi/lib/webhook"
)

const hubURL = "https://hub.example.com/hooks"

func testHubKey(t *testing.T, file userconfig.Config, config webhook.Config) (*hubKeyFollower, *quartz.Mock) {
	t.Helper()
	clock := quartz.NewMock(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, userconfig.Save(path, file))
	return &hubKeyFollower{
		webhook: &webhookAPI{webhook: testDispatcher(t, config, clock)}, path: path, clock: clock, logger: slog.New(logctx.DiscardHandler),
	}, clock
}

const machineKey = "amk1_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// The webhook takes the machine's key from the config file while it
// reports to the hub the file names; nothing else in the file changes it.
func TestHubKeyFollowsTheConfigFile(t *testing.T) {
	t.Parallel()
	require.True(t, instanceapi.IsMachineKey(machineKey))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	k, clock := testHubKey(t, userconfig.Config{"webhook-url": hubURL, "webhook-secret": "changed"}, webhook.Config{URL: hubURL, Secret: "shared", MaxAttempts: 7})
	k.follow(ctx)
	secretAfter := func(file userconfig.Config) string {
		t.Helper()
		require.NoError(t, userconfig.Save(k.path, file))
		clock.Advance(hubKeyFollowInterval).MustWait(ctx)
		return k.webhook.webhook.Config().Secret
	}
	assert.Equal(t, "shared", secretAfter(userconfig.Config{"webhook-url": hubURL, "webhook-secret": "changed"}), "not a machine's key")
	assert.Equal(t, "shared", secretAfter(userconfig.Config{"webhook-url": "https://other.example.com/hooks", "webhook-secret": machineKey}), "another hub's")
	assert.Equal(t, machineKey, secretAfter(userconfig.Config{"webhook-url": hubURL, "webhook-secret": machineKey}))
	assert.Equal(t, 7, k.webhook.webhook.Config().MaxAttempts, "the rest stays")
}
