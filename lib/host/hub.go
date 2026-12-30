package host

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/agentapi/internal/version"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/hubsync"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/userconfig"
)

// heartbeatInterval is how often the launcher tells the hub of the
// machine.
const heartbeatInterval = time.Minute

// hubBase is the hub's address, from its webhook URL (…/hooks).
func hubBase(webhookURL string) string {
	return strings.TrimSuffix(strings.TrimSuffix(webhookURL, "/"), "/hooks")
}

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// signedPost posts body to url signed with secret, as AgentAPI signs its
// webhook events.
func signedPost(ctx context.Context, client *http.Client, url, secret, eventType, instanceID string, body []byte, bearer string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	instanceapi.SignRequest(req, secret, body)
	req.Header.Set(instanceapi.HeaderDelivery, randomID())
	req.Header.Set(instanceapi.HeaderEvent, eventType)
	req.Header.Set(instanceapi.HeaderInstance, instanceID)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	return client.Do(req)
}

// reportsToHub is whether the config file names a hub to report to.
func (c Config) reportsToHub() bool { return c.HubURL != "" && c.HubSecret != "" }

// report sends the hub a host.* event about the machine.
func (l *Launcher) report(ctx context.Context, eventType string) error {
	data := hostapi.HostEventData{HostInfo: l.Info(ctx), Token: l.hostToken, InstanceToken: l.instanceToken, HeartbeatSeconds: int(heartbeatInterval / time.Second)}
	instance := instanceapi.WebhookInstance{ID: "host~" + l.hostname, ServerID: l.runID, Hostname: l.hostname, Version: version.Version, URL: data.URL}
	body, err := json.Marshal(instanceapi.WebhookEvent{ID: randomID(), Type: eventType, CreatedAt: time.Now(), Instance: &instance, Data: data})
	if err != nil {
		return err
	}
	resp, err := signedPost(ctx, l.client, l.config.HubURL, l.secret.get(), eventType, instance.ID, body, "")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("the hub answered %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

// reportLoop tells the hub of the machine until ctx ends, then that the
// launcher stops.
func (l *Launcher) reportLoop(ctx context.Context) {
	if !l.config.reportsToHub() {
		return
	}
	failing := false
	send := func(eventType string) {
		if err := l.report(ctx, eventType); err != nil {
			if !failing {
				l.logger.Warn("Couldn't report to the hub; trying again with the next heartbeat", "hub", l.config.HubURL, "error", err)
			}
			failing = true
			return
		}
		if failing {
			l.logger.Info("Reporting to the hub again", "hub", l.config.HubURL)
		}
		failing = false
	}
	send(hostapi.EventHostStarted)
	tick := time.NewTicker(heartbeatInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			stop, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = l.report(stop, hostapi.EventHostStopped)
			cancel()
			return
		case <-tick.C:
			send(hostapi.EventHostHeartbeat)
		}
	}
}

// hubSecret is the config file's webhook-secret, read again whenever the
// file's modification time or size changes: agentapi hub join and rotate
// write the machine's key there while the launcher runs. A file that
// can't be read keeps the secret it had.
type hubSecret struct {
	path    string
	mu      sync.Mutex
	modTime time.Time
	size    int64
	value   string
}

func (s *hubSecret) get() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return s.value
	}
	info, err := os.Stat(s.path)
	if err != nil || (info.ModTime().Equal(s.modTime) && info.Size() == s.size) {
		return s.value
	}
	file, err := userconfig.Load(s.path)
	if err != nil {
		return s.value
	}
	s.modTime, s.size = info.ModTime(), info.Size()
	s.value, _ = file["webhook-secret"].(string)
	return s.value
}

// HubCredentials gets each job's GitHub token from the hub, which gives
// out a token for the job's repository alone, kept here until five
// minutes before it expires.
type HubCredentials struct {
	URL    string
	Secret string
	// SecretOf, if set, is the secret now, in place of Secret: the
	// machine's key, which agentapi hub join and rotate replace while the
	// launcher runs.
	SecretOf func() string
	Hostname string
	// HostToken is the launcher's token, which the hub has from its
	// events: another machine that has the secret can't ask for this one's
	// jobs.
	HostToken string
	Client    *http.Client

	mu     sync.Mutex
	tokens map[string]hostapi.Token
}

func (h *HubCredentials) Available() bool { return h.URL != "" && h.Secret != "" }

func (h *HubCredentials) Token(ctx context.Context, key hostapi.Key) (hostapi.Token, error) {
	h.mu.Lock()
	if t, ok := h.tokens[key.Slug()]; ok && time.Until(t.ExpiresAt) > 5*time.Minute {
		h.mu.Unlock()
		return t, nil
	}
	h.mu.Unlock()
	nonce := randomID()
	body, _ := json.Marshal(hostapi.HubTokenRequest{Hostname: h.Hostname, Job: key.Slug(), Nonce: nonce})
	secret := h.Secret
	if h.SecretOf != nil {
		secret = h.SecretOf()
	}
	resp, err := signedPost(ctx, h.Client, hubBase(h.URL)+hostapi.HubTokenPath, secret, "github.token", "host~"+h.Hostname, body, h.HostToken)
	if err != nil {
		return hostapi.Token{}, fmt.Errorf("ask the hub for %s's token: %w", key, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		if _, message := jsonapi.ReadError(data); message != "" {
			return hostapi.Token{}, errors.New("the hub: " + message)
		}
		return hostapi.Token{}, fmt.Errorf("the hub answered %s", resp.Status)
	}
	var answer hubsync.Response
	if err := json.Unmarshal(data, &answer); err != nil {
		return hostapi.Token{}, err
	}
	// A hub before 6.11 answers the token as it is.
	if answer.Sealed != "" {
		if data, err = answer.Open(secret, hostapi.HubTokenInfo, nonce); err != nil {
			return hostapi.Token{}, fmt.Errorf("open the hub's answer for %s's token: %w", key, err)
		}
	}
	var t hostapi.Token
	if err := json.Unmarshal(data, &t); err != nil {
		return hostapi.Token{}, err
	}
	if t.Value == "" {
		return hostapi.Token{}, errors.New("the hub gave no token")
	}
	h.mu.Lock()
	if h.tokens == nil {
		h.tokens = map[string]hostapi.Token{}
	}
	h.tokens[key.Slug()] = t
	h.mu.Unlock()
	return t, nil
}
