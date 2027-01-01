package httpapi

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/hubjoin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/userconfig"
)

// hubKeyFollowInterval is how often the config file is looked at for a new
// key of the machine.
const hubKeyFollowInterval = 5 * time.Second

// hubKeyFollower has the webhook sign with the machine's key whenever the
// config file gets another one for the hub it reports to: agentapi hub join
// or rotate wrote it, and couldn't reach this server (it needs an API
// token, say).
type hubKeyFollower struct {
	webhook *webhookAPI
	// path is the config file; empty without one.
	path   string
	clock  quartz.Clock
	logger *slog.Logger
}

// follow looks at the config file until ctx ends.
func (k *hubKeyFollower) follow(ctx context.Context) {
	if k.path == "" {
		return
	}
	var modTime time.Time
	var size int64
	k.clock.TickerFunc(ctx, hubKeyFollowInterval, func() error {
		info, err := os.Stat(k.path)
		if err != nil || (info.ModTime().Equal(modTime) && info.Size() == size) {
			return nil
		}
		file, err := userconfig.Load(k.path)
		if err != nil {
			return nil
		}
		modTime, size = info.ModTime(), info.Size()
		url, _ := file[hubjoin.ConfigURL].(string)
		key, _ := file[hubjoin.ConfigSecret].(string)
		if url == "" || !instanceapi.IsMachineKey(key) {
			return nil
		}
		switch changed, err := k.webhook.useKey(url, key); {
		case err != nil:
			k.logger.Warn("Failed to sign with the machine's key in the config file", "error", err)
		case changed:
			k.logger.Info("The webhook signs with the machine's key in the config file", "fingerprint", instanceapi.Fingerprint(key))
		}
		return nil
	}, "hubkey", "follow")
}
