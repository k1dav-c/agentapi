package httpapi

import (
	"context"
	"crypto/ecdh"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/coder/quartz"
	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/hubjoin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/userconfig"
)

const (
	// hubKeyOfferTTL is how long an offered key pair waits for the hub's
	// join code.
	hubKeyOfferTTL = 5 * time.Minute
	// hubKeyFollowInterval is how often the config file is looked at for a
	// new key of the machine.
	hubKeyFollowInterval = 5 * time.Second
)

// hubKeyAPI gives the machine its own key at the hub it reports to, in
// place of the hub's shared secret, when the hub asks (its page's button).
// The key pair is made here and only its public key leaves; the hub makes
// a join code for that public key, which this trades at the hub the config
// file names, never at one the request names. The key goes to the config
// file, where the reporter and the machine's other AgentAPIs find it
// (follow).
type hubKeyAPI struct {
	webhook *webhookAPI
	// path is the config file; empty without one.
	path string
	// pinned: the webhook's secret came from a flag or a variable, which a
	// restart would take again, over the config file.
	pinned bool
	clock  quartz.Clock
	logger *slog.Logger

	// mu guards the offer, and makes the requests take turns: it is held
	// while the hub answers, and webhookAPI.updateMu is taken in it.
	mu        sync.Mutex
	offered   *ecdh.PrivateKey
	offeredAt time.Time
}

// joined is the config file and the hub it names, or why this AgentAPI
// can't get the machine a key there.
func (k *hubKeyAPI) joined() (userconfig.Config, string, error) {
	if k.path == "" {
		return nil, "", errors.New("this AgentAPI has no config file")
	}
	file, err := userconfig.Load(k.path)
	if err != nil {
		return nil, "", err
	}
	url, _ := file[hubjoin.ConfigURL].(string)
	secret, _ := file[hubjoin.ConfigSecret].(string)
	current := k.webhook.webhook.Config()
	switch {
	case url == "":
		return nil, "", errors.New("the config file names no hub: join it with agentapi hub join")
	case instanceapi.IsMachineKey(secret):
		return nil, "", errors.New("the config file has a key of the machine's own already")
	case k.pinned:
		return nil, "", errors.New("the webhook's secret comes from --webhook-secret or AGENTAPI_WEBHOOK_SECRET, which would replace the machine's key when this AgentAPI restarts: leave it out")
	case current.URL != url || current.Secret != secret:
		return nil, "", errors.New("this AgentAPI doesn't report as the config file says: restart it, or run agentapi hub join again")
	}
	return file, url, nil
}

// writable reports why the config file couldn't be replaced: the hub's key
// would be lost.
func (k *hubKeyAPI) writable() error {
	probe, err := os.CreateTemp(filepath.Dir(k.path), ".config-*")
	if err != nil {
		return err
	}
	_ = probe.Close()
	return os.Remove(probe.Name())
}

type hubKeyOfferResponse struct {
	Body instanceapi.HubKeyOffer
}

func (k *hubKeyAPI) offer(_ context.Context, _ *struct{}) (*hubKeyOfferResponse, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, _, err := k.joined(); err != nil {
		return nil, huma.Error409Conflict(err.Error())
	}
	if err := k.writable(); err != nil {
		return nil, huma.Error409Conflict("the config file can't be written: " + err.Error())
	}
	machine, err := hubjoin.MachineName()
	if err != nil {
		return nil, huma.Error409Conflict(err.Error())
	}
	own, err := hubjoin.NewKeyPair()
	if err != nil {
		return nil, err
	}
	k.offered, k.offeredAt = own, k.clock.Now()
	return &hubKeyOfferResponse{Body: instanceapi.HubKeyOffer{
		Machine: machine, PublicKey: instanceapi.EncodePublicKey(own.PublicKey()), ConfigFile: k.path,
	}}, nil
}

type hubKeyRequest struct {
	Body instanceapi.HubKeyRequest
}

type hubKeyResponse struct {
	Body instanceapi.HubKeyResult
}

func (k *hubKeyAPI) take(ctx context.Context, request *hubKeyRequest) (*hubKeyResponse, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	own := k.offered
	if own == nil || k.clock.Since(k.offeredAt) > hubKeyOfferTTL {
		return nil, huma.Error409Conflict("no key pair is offered: ask for one first (POST " + instanceapi.HubKeyOfferPath + ")")
	}
	_, url, err := k.joined()
	if err != nil {
		return nil, huma.Error409Conflict(err.Error())
	}
	machine, err := hubjoin.MachineName()
	if err != nil {
		return nil, huma.Error409Conflict(err.Error())
	}
	k.offered = nil
	// Once the hub gave the key, the old secret no longer works: a caller
	// that hangs up must not lose it.
	key, err := hubjoin.Enroll(context.WithoutCancel(ctx), url, request.Body.Code, machine, own)
	if err != nil {
		return nil, huma.Error502BadGateway(err.Error())
	}
	if err := k.keep(url, machine, key); err != nil {
		k.logger.Error("The hub gave this machine a key of its own, but writing it failed: join again with a join code made for it", "machine", machine, "path", k.path, "error", err)
		return nil, huma.Error500InternalServerError("the hub gave " + machine + " a key, but writing it to the config file failed, so the hub refuses the machine: join it again with a join code made for it: " + err.Error())
	}
	k.logger.Info("The hub gave this machine a key of its own", "machine", machine, "fingerprint", instanceapi.Fingerprint(key))
	if _, err := k.webhook.useKey(url, key); err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &hubKeyResponse{Body: instanceapi.HubKeyResult{Machine: machine, Fingerprint: instanceapi.Fingerprint(key)}}, nil
}

// keep writes the machine's key of the hub at url to the config file, as
// it is now.
func (k *hubKeyAPI) keep(url, machine, key string) error {
	file, err := userconfig.Load(k.path)
	if err != nil {
		return err
	}
	if now, _ := file[hubjoin.ConfigURL].(string); now != url {
		return errors.New("the config file names another hub now")
	}
	file[hubjoin.ConfigSecret] = key
	file[hubjoin.ConfigMachine] = machine
	return userconfig.Save(k.path, file)
}

// follow has the webhook sign with the machine's key whenever the config
// file gets another one for the hub it reports to, until ctx ends: the hub
// gave it through another AgentAPI of the machine.
func (k *hubKeyAPI) follow(ctx context.Context) {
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

func (s *Server) registerHubKeyRoutes() {
	k := s.hubKey
	huma.Post(s.api, instanceapi.HubKeyOfferPath, k.offer, func(o *huma.Operation) {
		o.Tags = []string{"Webhook"}
		o.Summary = "Offer a key pair for the machine's own key"
		o.Description = "Makes a key pair for the machine's own key at the hub it reports to and returns its public key, for the hub to make a join code for. 409 says why the machine can't get a key this way. The hub's page uses it."
		o.Errors = []int{409}
	})
	huma.Post(s.api, instanceapi.HubKeyPath, k.take, func(o *huma.Operation) {
		o.Tags = []string{"Webhook"}
		o.Summary = "Get the machine its own key"
		o.Description = "Trades the hub's join code for the offered key pair at the hub the config file names, writes the machine's key to the config file and signs with it from now on. The machine's other AgentAPIs and its launcher take it from the file."
		o.Errors = []int{409, 502}
	})
}
