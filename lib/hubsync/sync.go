package hubsync

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

// interval is how often a Tendyard asks the hub again.
const interval = time.Minute

// Route is what a Sync asks the hub for.
type Route struct {
	// Path is the hub's route, a POST signed as webhook events are.
	Path string
	// Event is the event header of its requests.
	Event string
	// Info separates its seal's key from the other routes'.
	Info string
	// What it answers, for the log: "model providers".
	What string
}

// Sync keeps what the hub the Tendyard reports to answers to Route.
type Sync struct {
	Route Route
	// Hub returns the hub's webhook URL (…/hooks) and secret, which can
	// change while the server runs (agentapi hub join). An empty URL or
	// secret is no hub.
	Hub func() (url, secret string)
	// Set takes what the hub answered; nil is nothing (no hub, one that
	// has no such route, or another hub than the last answer's). restored
	// says it is the last run's answer, from the cache. Its error, about
	// an answer it can't read, is Sync's.
	Set    func(answer []byte, restored bool) error
	Client *http.Client
	Logger *slog.Logger
	// CachePath, if set, keeps the answer for the next start (Restore),
	// sealed with the hub's secret.
	CachePath string
	// OnChange, if set, is called once what the hub answered was dropped
	// because the hub is another one (another URL, or none) than the one
	// it came from, now or before the server started.
	OnChange func()

	// from identifies the hub the last answer came from; empty when none
	// is known.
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

// changed drops what another hub than the one with identity id answered,
// and its cache.
func (s *Sync) changed(id string) {
	s.logger().Info("The hub changed; dropping what the previous hub gave", "what", s.Route.What)
	s.from = id
	_ = s.Set(nil, false)
	if s.CachePath != "" {
		_ = os.Remove(s.CachePath)
	}
	if s.OnChange != nil {
		s.OnChange()
	}
}

// cache is CachePath's content: what the hub at URL answered.
type cache struct {
	URL    string `json:"url"`
	Sealed string `json:"sealed"`
}

// Restore sets what the hub answered last time, if it is still the hub the
// Tendyard reports to: the agent can start on it even while the hub can't
// be reached.
//
// A cache of another hub (another URL, or none now) means the hub changed
// while the server didn't run: Restore drops it and calls OnChange. One
// sealed with another key of the same hub is dropped alone.
func (s *Sync) Restore() {
	if s.CachePath == "" {
		return
	}
	data, err := os.ReadFile(s.CachePath)
	if err != nil {
		return
	}
	url, secret := s.Hub()
	id := hubIdentity(url, secret)
	var kept cache
	if json.Unmarshal(data, &kept) != nil {
		return
	}
	if kept.URL != url || id == "" {
		s.changed(id)
		return
	}
	s.from = id
	answer, err := Open(secret, s.Route.Info, kept.Sealed)
	if err == nil {
		err = s.Set(answer, true)
	}
	if err != nil {
		// Sealed with the key the machine had before: the same hub, whose
		// next sync fills it again.
		_ = os.Remove(s.CachePath)
	}
}

// keep writes what the hub at url answered to CachePath, or removes it
// when there is nothing to keep.
func (s *Sync) keep(url, secret string, answer []byte) {
	if s.CachePath == "" {
		return
	}
	if url == "" || answer == nil {
		_ = os.Remove(s.CachePath)
		return
	}
	sealed, err := Seal(secret, s.Route.Info, answer)
	if err != nil {
		return
	}
	data, _ := json.Marshal(cache{URL: url, Sealed: sealed})
	if err := atomicfile.Write(s.CachePath, ".hub-sync-*", data); err != nil {
		s.logger().Warn("Failed to keep what the hub gave for the next start", "what", s.Route.What, "error", err)
	}
}

func (s *Sync) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.Default()
	}
	return s.Logger
}

// Start restores what the hub answered last time and asks it once, 5 s at
// most, before it returns, so before the agent starts; then it asks again
// every minute until ctx ends.
func (s *Sync) Start(ctx context.Context) {
	s.Restore()
	first, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.Sync(first); err != nil {
		s.logger().Warn("Couldn't ask the hub; trying again in a minute", "for", s.Route.What, "error", err)
	}
	go s.Run(ctx)
}

// Run asks the hub every minute, until ctx ends.
func (s *Sync) Run(ctx context.Context) {
	failing := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
		err := s.Sync(ctx)
		switch {
		case err != nil && err.Error() != failing:
			s.logger().Warn("Couldn't ask the hub; trying again in a minute", "for", s.Route.What, "error", err)
			failing = err.Error()
		case err == nil && failing != "":
			s.logger().Info("The hub answers again", "for", s.Route.What)
			failing = ""
		}
	}
}

// Sync asks the hub once. Without a hub, or with one too old to have the
// route, there is nothing.
func (s *Sync) Sync(ctx context.Context) error {
	if s.Client == nil {
		s.Client = &http.Client{Timeout: 15 * time.Second}
	}
	url, secret := s.Hub()
	id := hubIdentity(url, secret)
	if s.from != "" && s.from != id {
		s.changed(id)
	}
	s.from = id
	if id == "" {
		_ = s.Set(nil, false)
		s.keep("", "", nil)
		return nil
	}
	random := make([]byte, 16)
	_, _ = rand.Read(random)
	nonce := hex.EncodeToString(random)
	machine, _ := os.Hostname()
	body, _ := json.Marshal(Request{Nonce: nonce, Machine: machine})
	base := strings.TrimSuffix(strings.TrimSuffix(url, "/"), "/hooks")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+s.Route.Path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	instanceapi.SignRequest(req, secret, body)
	req.Header.Set(instanceapi.HeaderEvent, s.Route.Event)
	resp, err := s.Client.Do(req)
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
		_ = s.Set(nil, false)
		s.keep(url, secret, nil)
		return nil
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("the hub answered %s", resp.Status)
	}
	var response Response
	if err := json.Unmarshal(data, &response); err != nil {
		return fmt.Errorf("read the hub's answer: %w", err)
	}
	if err := response.check(secret, nonce); err != nil {
		return err
	}
	answer, err := Open(secret, s.Route.Info, response.Sealed)
	if err != nil {
		return err
	}
	if err := s.Set(answer, false); err != nil {
		return err
	}
	s.keep(url, secret, answer)
	return nil
}
