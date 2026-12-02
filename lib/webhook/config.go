package webhook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"text/template"
	"time"

	"github.com/coder/agentapi/lib/instanceapi"
)

// Config is the webhook's configuration: the startup flags, and PUT
// /webhook's changes.
type Config struct {
	URL             string
	Timeout         time.Duration
	MaxAttempts     int
	PayloadTemplate string
	// Events are the event types to send, or patterns of them (task.*, *);
	// empty sends run.status_changed alone.
	Events []string
	// Secret, when set, signs every delivery with HMAC-SHA256
	// (X-AgentAPI-Signature-256).
	Secret string
	// Heartbeat is how often instance.heartbeat is sent; 0 takes the
	// default, a negative value turns it off.
	Heartbeat time.Duration
	// InstanceID names this AgentAPI in every event; empty takes
	// <hostname>:<port>.
	InstanceID string
	// PublicURL is where this AgentAPI can be reached, for the receiver to
	// link to its chat or call its API. It may hold {port}, {hostname} and
	// {ip}, which every event and summary fill in (publicURL).
	PublicURL string
}

func (c Config) validate() error {
	if c.URL != "" {
		if err := validateHTTPURL(c.URL, "webhook URL"); err != nil {
			return err
		}
	}
	if c.PublicURL != "" {
		// With sample values for the placeholders: a port must be a number.
		sample := instanceapi.ExpandIP(instanceapi.ExpandPlaceholders(c.PublicURL, 1), "192.0.2.1")
		if err := validateHTTPURL(sample, "public URL"); err != nil {
			return err
		}
	}
	if c.Timeout < 0 {
		return fmt.Errorf("webhook timeout must not be negative")
	}
	if c.MaxAttempts < 0 {
		return fmt.Errorf("webhook max attempts must not be negative")
	}
	for _, pattern := range c.Events {
		if !validWebhookEventPattern(pattern) {
			return fmt.Errorf("unknown webhook event %q; the events are %s, a group such as task.*, or *", pattern, strings.Join(EventTypes, ", "))
		}
	}
	return nil
}

func validateHTTPURL(raw, what string) error {
	parsed, err := url.ParseRequestURI(raw)
	if err != nil {
		return fmt.Errorf("invalid %s: %w", what, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("%s must use http or https", what)
	}
	if parsed.Host == "" {
		return fmt.Errorf("%s must include a host", what)
	}
	return nil
}

func validWebhookEventPattern(pattern string) bool {
	return slices.ContainsFunc(EventTypes, func(event string) bool { return webhookEventMatches(pattern, event) })
}

// webhookEventMatches reports whether pattern (an event type, a group such
// as task.*, or *) selects event.
func webhookEventMatches(pattern, event string) bool {
	if pattern == "*" || pattern == event {
		return true
	}
	group, ok := strings.CutSuffix(pattern, ".*")
	return ok && strings.HasPrefix(event, group+".")
}

// WebhookTemplateData is the context available to custom payload templates.
type WebhookTemplateData struct {
	ID        string
	Type      string
	CreatedAt time.Time
	// The fields of run.status_changed; empty for other events.
	ServerID       string
	Status         string
	PreviousStatus string
	AgentType      string
	Transport      string
	// Instance is the AgentAPI that sent the event; Data the event's data
	// as JSON decodes it (a map), for {{.Data.prompt}} and the like.
	Instance *instanceapi.WebhookInstance
	Data     any
}

func parseWebhookTemplate(templateStr string) (*template.Template, error) {
	if templateStr == "" {
		return nil, nil
	}
	tmpl, err := template.New("webhook").Parse(templateStr)
	if err != nil {
		return nil, fmt.Errorf("invalid webhook payload template: %w", err)
	}
	// A field WebhookTemplateData lacks (.RunID before 1.0) fails only when
	// the template runs, so run it once on an empty event: it would fail
	// every delivery. Other errors may come from the empty data alone.
	sample := WebhookTemplateData{Instance: &instanceapi.WebhookInstance{}, Data: map[string]any{}}
	if err := tmpl.Execute(io.Discard, sample); err != nil && strings.Contains(err.Error(), "can't evaluate field") {
		return nil, fmt.Errorf("invalid webhook payload template: %w", err)
	}
	return tmpl, nil
}

// Check returns the error New would return for config.
func Check(config Config) error {
	_, err := checkedTemplate(config)
	return err
}

// checkedTemplate checks config and returns its payload template, nil for
// none.
func checkedTemplate(config Config) (*template.Template, error) {
	if err := config.validate(); err != nil {
		return nil, err
	}
	return parseWebhookTemplate(config.PayloadTemplate)
}

func webhookConfigWithDefaults(config Config) Config {
	if config.Timeout == 0 {
		config.Timeout = defaultWebhookTimeout
	}
	if config.MaxAttempts == 0 {
		config.MaxAttempts = defaultWebhookMaxAttempts
	}
	if len(config.Events) == 0 {
		config.Events = defaultWebhookEvents
	}
	if config.Heartbeat == 0 {
		config.Heartbeat = defaultWebhookHeartbeat
	}
	return config
}

// storedWebhook is the webhook as the API left it, kept in the state
// database with the startup configuration it replaced: it applies again
// after a restart, unless AgentAPI starts with another configuration.
type storedWebhook struct {
	Startup string `json:"startup"`
	Config  Config `json:"config"`
}

// webhookFingerprint identifies a startup configuration.
func webhookFingerprint(config Config) string {
	data, _ := json.Marshal(config)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Stored is the configuration to keep in the state database.
func (d *Dispatcher) Stored() string {
	data, _ := json.Marshal(storedWebhook{Startup: webhookFingerprint(d.startup), Config: d.Config()})
	return string(data)
}

// Restore applies the configuration kept in the state database, unless
// AgentAPI started with another one than it replaced. It reports whether it
// did.
func (d *Dispatcher) Restore(stored string) (bool, error) {
	var s storedWebhook
	if err := json.Unmarshal([]byte(stored), &s); err != nil {
		return false, err
	}
	if s.Startup != webhookFingerprint(d.startup) {
		return false, nil
	}
	return true, d.UpdateConfig(s.Config)
}

// Config is the configuration in use.
func (d *Dispatcher) Config() Config {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.config
}

// UpdateConfig replaces the configuration, for the events queued from now
// on.
func (d *Dispatcher) UpdateConfig(config Config) error {
	config = webhookConfigWithDefaults(config)
	if err := config.validate(); err != nil {
		return err
	}
	tmpl, err := parseWebhookTemplate(config.PayloadTemplate)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.config = config
	d.tmpl = tmpl
	d.mu.Unlock()
	// The next events name the receiver's route.
	d.RefreshIP(context.Background())
	select {
	case d.configChanged <- struct{}{}:
	default:
	}
	if d.configured != nil {
		d.configured()
	}
	return nil
}
