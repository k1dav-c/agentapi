package provider

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/atomicfile"
	"github.com/coder/agentapi/lib/instanceapi"
)

// SyncPath is the hub's route where an AgentAPI gets the hub's providers,
// with their keys: a request signed with the hub's secret, as webhook
// events are.
const SyncPath = "/api/providers/sync"

// SyncEvent is the event header of a sync request.
const SyncEvent = "providers.sync"

// SyncRequest is the body of a sync request; Nonce makes each one
// different.
type SyncRequest struct {
	Nonce string `json:"nonce"`
	// Machine is the machine whose key signs the request (its hostname),
	// so the hub checks it with that key alone; Tendyard 5.24 and older
	// send none.
	Machine string `json:"machine,omitempty"`
}

// SyncResponse is the answer to a sync request: the providers, keys
// included, sealed with the hub's secret (Seal), so that they don't cross
// a network in the clear when the hub is reached over plain HTTP. Nonce and
// Proof authenticate Sealed for this request; old clients ignore them, while
// the plaintext shape old clients decrypt is unchanged.
type SyncResponse struct {
	Sealed string `json:"sealed"`
	Nonce  string `json:"nonce,omitempty"`
	Proof  string `json:"proof,omitempty"`
}

// wireProvider is a provider with its key and its models' prices, as Seal
// seals it. AgentAPIs before the prices ignore them.
type wireProvider struct {
	Provider
	APIKey string                `json:"api_key,omitempty"`
	Prices map[string]ModelPrice `json:"prices,omitempty"`
}

// sealKey derives the key that seals providers from the hub's secret.
func sealKey(secret string) ([]byte, error) {
	return hkdf.Key(sha256.New, []byte(secret), nil, "agentapi providers sync", 32)
}

// Seal encrypts providers, keys included, with secret (AES-256-GCM).
func Seal(secret string, providers []Provider) (string, error) {
	wire := make([]wireProvider, 0, len(providers))
	for _, p := range providers {
		wire = append(wire, wireProvider{Provider: p, APIKey: p.APIKey, Prices: p.Prices})
	}
	plain, err := json.Marshal(wire)
	if err != nil {
		return "", err
	}
	aead, err := newAEAD(secret)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	_, _ = rand.Read(nonce)
	return base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, plain, nil)), nil
}

// Open decrypts what Seal sealed with secret.
func Open(secret, sealed string) ([]Provider, error) {
	data, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return nil, err
	}
	aead, err := newAEAD(secret)
	if err != nil {
		return nil, err
	}
	if len(data) < aead.NonceSize() {
		return nil, errors.New("sealed providers too short")
	}
	plain, err := aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], nil)
	if err != nil {
		return nil, errors.New("the providers aren't sealed with this secret")
	}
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

func newAEAD(secret string) (cipher.AEAD, error) {
	key, err := sealKey(secret)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// syncInterval is how often an AgentAPI gets the hub's providers again.
const syncInterval = time.Minute

// HubSync keeps a Source's hub providers those of the hub the AgentAPI
// reports to.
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

	// from identifies the hub the Source's hub providers came from; empty
	// when none is known.
	from string
}

// hubIdentity identifies a hub by its URL; none without a secret. A new
// secret at the same URL is the same hub: the machine's own key that
// replaced the shared secret (agentapi hub join --code), or a rotated one.
func hubIdentity(url, secret string) string {
	if url == "" || secret == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(url))
	return hex.EncodeToString(sum[:])
}

// changed drops the hub's providers, those in the Source and in the
// cache, which came from another hub than the one with identity id.
func (h *HubSync) changed(id string) {
	h.logger().Info("The hub changed; dropping the previous hub's model providers")
	h.from = id
	h.Source.SetHub(nil)
	if h.CachePath != "" {
		_ = os.Remove(h.CachePath)
	}
	if h.OnChange != nil {
		h.OnChange()
	}
}

// hubCache is CachePath's content: the providers the hub at URL answered.
type hubCache struct {
	URL    string `json:"url"`
	Sealed string `json:"sealed"`
}

// Restore gives the Source the providers the hub answered last time, if
// it is still the hub the AgentAPI reports to: a session on one of them
// starts on it again even while the hub can't be reached.
//
// A cache of another hub (another URL, or none now) means the hub changed
// while the server didn't run: Restore drops it and calls OnChange. One
// sealed with another key of the same hub is dropped alone.
func (h *HubSync) Restore() {
	if h.CachePath == "" {
		return
	}
	data, err := os.ReadFile(h.CachePath)
	if err != nil {
		return
	}
	url, secret := h.Hub()
	id := hubIdentity(url, secret)
	var cache hubCache
	if json.Unmarshal(data, &cache) != nil {
		return
	}
	if cache.URL != url || id == "" {
		h.changed(id)
		return
	}
	providers, err := Open(secret, cache.Sealed)
	if err != nil {
		// Sealed with the key the machine had before: the same hub, whose
		// next sync fills it again.
		h.from = id
		_ = os.Remove(h.CachePath)
		return
	}
	h.from = id
	h.Source.RestoreHub(Valid(providers, h.logger()))
}

// keep writes the providers the hub at url answered to CachePath, or
// removes it without a hub.
func (h *HubSync) keep(url, secret string, providers []Provider) {
	if h.CachePath == "" {
		return
	}
	if url == "" {
		_ = os.Remove(h.CachePath)
		return
	}
	sealed, err := Seal(secret, providers)
	if err != nil {
		return
	}
	data, _ := json.Marshal(hubCache{URL: url, Sealed: sealed})
	if err := atomicfile.Write(h.CachePath, ".hub-providers-*", data); err != nil {
		h.logger().Warn("Failed to keep the hub's model providers for the next start", "error", err)
	}
}

func (h *HubSync) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.Default()
	}
	return h.Logger
}

// Run gets the hub's providers every minute, until ctx ends.
func (h *HubSync) Run(ctx context.Context) {
	if h.Logger == nil {
		h.Logger = slog.Default()
	}
	failing := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(syncInterval):
		}
		err := h.Sync(ctx)
		switch {
		case err != nil && err.Error() != failing:
			h.Logger.Warn("Couldn't get the hub's model providers; trying again in a minute", "error", err)
			failing = err.Error()
		case err == nil && failing != "":
			h.Logger.Info("Got the hub's model providers again")
			failing = ""
		}
	}
}

// Sync gets the hub's providers once. Without a hub, or with a hub that
// has no providers route (older than AgentAPI 4.4), there are none.
func (h *HubSync) Sync(ctx context.Context) error {
	if h.Client == nil {
		h.Client = &http.Client{Timeout: 15 * time.Second}
	}
	url, secret := h.Hub()
	id := hubIdentity(url, secret)
	if h.from != "" && h.from != id {
		h.changed(id)
	}
	h.from = id
	if id == "" {
		h.Source.SetHub(nil)
		h.keep("", "", nil)
		return nil
	}
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	requestNonce := hex.EncodeToString(nonce)
	machine, _ := os.Hostname()
	body, _ := json.Marshal(SyncRequest{Nonce: requestNonce, Machine: machine})
	base := strings.TrimSuffix(strings.TrimSuffix(url, "/"), "/hooks")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+SyncPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	instanceapi.SignRequest(req, secret, body)
	req.Header.Set(instanceapi.HeaderEvent, SyncEvent)
	resp, err := h.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		h.Source.SetHub(nil)
		h.keep(url, secret, nil)
		return nil
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("the hub answered %s", resp.Status)
	}
	var sync SyncResponse
	if err := json.Unmarshal(data, &sync); err != nil {
		return fmt.Errorf("read the hub's answer: %w", err)
	}
	expectedProof := instanceapi.Sign(secret, requestNonce, []byte(sync.Sealed))
	switch {
	case sync.Nonce == "" || sync.Proof == "":
		return errors.New("the hub's answer has no sync proof; upgrade the hub")
	case sync.Nonce != requestNonce:
		return errors.New("the hub's answer is for a different sync request")
	case !hmac.Equal([]byte(sync.Proof), []byte(expectedProof)):
		return errors.New("the hub's answer has an invalid sync proof")
	}
	providers, err := Open(secret, sync.Sealed)
	if err != nil {
		return err
	}
	providers = Valid(providers, h.logger())
	h.Source.SetHub(providers)
	h.keep(url, secret, providers)
	return nil
}
