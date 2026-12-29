package provider

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/coder/agentapi/lib/hubsync"
)

// SyncPath is the hub's route where an AgentAPI gets the hub's providers,
// with their keys: a request signed with the hub's secret, as webhook
// events are.
const SyncPath = "/api/providers/sync"

// SyncEvent is the event header of a sync request.
const SyncEvent = "providers.sync"

// sealInfo derives the key that seals providers from the hub's secret.
const sealInfo = "agentapi providers sync"

// SyncRequest and SyncResponse are the bodies of a sync: the response has
// the providers, keys included, sealed (Seal).
type (
	SyncRequest  = hubsync.Request
	SyncResponse = hubsync.Response
)

// wireProvider is a provider with its key and its models' prices, as Seal
// seals it. AgentAPIs before the prices ignore them.
type wireProvider struct {
	Provider
	APIKey string                `json:"api_key,omitempty"`
	Prices map[string]ModelPrice `json:"prices,omitempty"`
}

func toWire(providers []Provider) ([]byte, error) {
	wire := make([]wireProvider, 0, len(providers))
	for _, p := range providers {
		wire = append(wire, wireProvider{Provider: p, APIKey: p.APIKey, Prices: p.Prices})
	}
	return json.Marshal(wire)
}

func fromWire(plain []byte) ([]Provider, error) {
	var wire []wireProvider
	if err := json.Unmarshal(plain, &wire); err != nil {
		return nil, err
	}
	out := make([]Provider, 0, len(wire))
	for _, w := range wire {
		p := w.Provider
		p.APIKey, p.Prices = w.APIKey, w.Prices
		out = append(out, p)
	}
	return out, nil
}

// AnswerSync is the hub's answer to a sync request with nonce, signed with
// secret: providers, keys included.
func AnswerSync(secret, nonce string, providers []Provider) (SyncResponse, error) {
	plain, err := toWire(providers)
	if err != nil {
		return SyncResponse{}, err
	}
	return hubsync.Answer(secret, sealInfo, nonce, plain)
}

// Seal encrypts providers, keys included, with secret (hubsync.Seal).
func Seal(secret string, providers []Provider) (string, error) {
	plain, err := toWire(providers)
	if err != nil {
		return "", err
	}
	return hubsync.Seal(secret, sealInfo, plain)
}

// Open decrypts what Seal sealed with secret.
func Open(secret, sealed string) ([]Provider, error) {
	plain, err := hubsync.Open(secret, sealInfo, sealed)
	if err != nil {
		return nil, err
	}
	return fromWire(plain)
}

// HubSync keeps a Source's hub providers those of the hub the AgentAPI
// reports to (hubsync.Sync).
type HubSync struct {
	Source *Source
	// Hub returns the hub's webhook URL (…/hooks) and secret, which can
	// change while the server runs (agentapi hub join): JoinedHub.Hub, not
	// the webhook's configuration the API changes. An empty URL or secret
	// is no hub.
	Hub    func() (url, secret string)
	Client *http.Client
	Logger *slog.Logger
	// CachePath, if set, keeps the hub's providers for the next start
	// (Restore), sealed with its secret.
	CachePath string
	// OnChange, if set, is called once the hub's providers were dropped
	// because the hub is another one (another URL, or none) than
	// the one they came from, now or before the server started. A provider
	// chosen from the previous hub must not go on as the new hub's
	// provider of the same ID: OnChange has the agent leave it.
	OnChange func()

	sync *hubsync.Sync
}

func (h *HubSync) route() *hubsync.Sync {
	if h.sync == nil {
		h.sync = &hubsync.Sync{
			Route: hubsync.Route{Path: SyncPath, Event: SyncEvent, Info: sealInfo, What: "model providers"},
			Hub:   func() (string, string) { return h.Hub() }, Set: h.set, Client: h.Client, Logger: h.Logger, CachePath: h.CachePath, OnChange: h.OnChange,
		}
	}
	return h.sync
}

// set gives the Source what the hub answered.
func (h *HubSync) set(answer []byte, restored bool) error {
	if answer == nil {
		h.Source.SetHub(nil)
		return nil
	}
	providers, err := fromWire(answer)
	if err != nil {
		return err
	}
	logger := h.Logger
	if logger == nil {
		logger = slog.Default()
	}
	providers = Valid(providers, logger)
	if restored {
		h.Source.RestoreHub(providers)
	} else {
		h.Source.SetHub(providers)
	}
	return nil
}

// Restore gives the Source the providers the hub answered last time, if
// it is still the hub the AgentAPI reports to: a session on one of them
// starts on it again even while the hub can't be reached.
func (h *HubSync) Restore() { h.route().Restore() }

// Start restores the providers, gets the hub's once (5 s at most) and then
// every minute until ctx ends.
func (h *HubSync) Start(ctx context.Context) { h.route().Start(ctx) }

// Run gets the hub's providers every minute, until ctx ends.
func (h *HubSync) Run(ctx context.Context) { h.route().Run(ctx) }

// Sync gets the hub's providers once. Without a hub, or with a hub that
// has no providers route (older than AgentAPI 4.4), there are none.
func (h *HubSync) Sync(ctx context.Context) error { return h.route().Sync(ctx) }
