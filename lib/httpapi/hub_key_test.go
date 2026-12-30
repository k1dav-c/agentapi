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

func testHubKey(t *testing.T, file userconfig.Config, config webhook.Config) (*hubKeyAPI, *quartz.Mock) {
	t.Helper()
	clock := quartz.NewMock(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, userconfig.Save(path, file))
	return &hubKeyAPI{
		webhook: &webhookAPI{webhook: testDispatcher(t, config, clock)}, path: path, clock: clock, logger: slog.New(logctx.DiscardHandler),
	}, clock
}

// An instance offers a key pair only when the key it would get is what the
// machine signs with from then on.
func TestHubKeyRefusals(t *testing.T) {
	t.Parallel()
	joined := userconfig.Config{"webhook-url": hubURL, "webhook-secret": "shared"}
	reports := webhook.Config{URL: hubURL, Secret: "shared"}
	for says, k := range map[string]func() *hubKeyAPI{
		"no config file": func() *hubKeyAPI {
			k, _ := testHubKey(t, joined, reports)
			k.path = ""
			return k
		},
		"names no hub": func() *hubKeyAPI {
			k, _ := testHubKey(t, userconfig.Config{}, reports)
			return k
		},
		"of the machine's own already": func() *hubKeyAPI {
			k, _ := testHubKey(t, userconfig.Config{"webhook-url": hubURL, "webhook-secret": machineKey}, webhook.Config{URL: hubURL, Secret: machineKey})
			return k
		},
		"doesn't report as the config file says": func() *hubKeyAPI {
			k, _ := testHubKey(t, joined, webhook.Config{URL: hubURL, Secret: "another"})
			return k
		},
		"--webhook-secret": func() *hubKeyAPI {
			k, _ := testHubKey(t, joined, reports)
			k.pinned = true
			return k
		},
	} {
		_, err := k().offer(context.Background(), nil)
		require.ErrorContains(t, err, says)
	}

	k, clock := testHubKey(t, joined, reports)
	take := &hubKeyRequest{Body: instanceapi.HubKeyRequest{Code: "ajc1_x"}}
	_, err := k.take(context.Background(), take)
	require.ErrorContains(t, err, "no key pair is offered")
	offer, err := k.offer(context.Background(), nil)
	require.NoError(t, err)
	assert.Equal(t, k.path, offer.Body.ConfigFile)
	clock.Advance(hubKeyOfferTTL + 1)
	_, err = k.take(context.Background(), take)
	require.ErrorContains(t, err, "no key pair is offered", "the offer is over")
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
