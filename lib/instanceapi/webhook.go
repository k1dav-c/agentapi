package instanceapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
)

// The webhook events an AgentAPI sends about itself, which a hub needs.
const (
	EventInstanceStarted   = "instance.started"
	EventInstanceHeartbeat = "instance.heartbeat"
	EventInstanceStopped   = "instance.stopped"
	// EventWebhookTest is sent on request (POST /webhook/test, agentapi
	// hub join), whatever the events chosen.
	EventWebhookTest = "webhook.test"
	// EventInsightsBatch carries an instance's insights (lib/insights.Batch)
	// to its hub every few minutes. It goes only to a webhook that sends
	// instance.* events with a secret (a hub's), whatever the events
	// chosen; the hub answers whether it takes them (insights.BatchAnswer).
	EventInsightsBatch = "insights.batch"
	// EventTasksBatch carries an instance's tasks (TasksBatch) to its hub as
	// they start and end, under the same rules; the hub answers whether it
	// keeps them (TasksAnswer), and the instance sends what the hub didn't
	// take again.
	EventTasksBatch = "tasks.batch"
	// EventGitRepos carries the git repositories an instance found on its
	// machine (GitReposReport), under the same rules, unless
	// --report-git-repos is off: then it is sent once without any, so the
	// hub forgets those of before. A hub that keeps them answers 200.
	EventGitRepos = "git.repos"
)

// The headers of a webhook delivery.
const (
	HeaderDelivery  = "X-AgentAPI-Delivery"
	HeaderEvent     = "X-AgentAPI-Event"
	HeaderInstance  = "X-AgentAPI-Instance"
	HeaderTimestamp = "X-AgentAPI-Timestamp"
	HeaderSignature = "X-AgentAPI-Signature-256"
)

// MaxSkew is how old (or how far ahead) a signed event may be: the sender
// retries for a while, and clocks differ.
const MaxSkew = 10 * time.Minute

// WebhookEvent is the body of a delivery, unless a payload template
// reshapes it.
type WebhookEvent struct {
	ID        string    `json:"id" doc:"Unique delivery identifier."`
	Type      string    `json:"type" doc:"Event type, such as run.status_changed or task.completed."`
	CreatedAt time.Time `json:"created_at" doc:"Time the event was created."`
	// Instance is the AgentAPI that sent the event.
	Instance *WebhookInstance `json:"instance,omitempty"`
	// Data depends on the type: WebhookInstanceState for instance.*.
	Data any `json:"data"`
}

// WebhookInstanceState is the data of instance.started, instance.heartbeat
// and instance.stopped: what the agent is doing.
type WebhookInstanceState struct {
	Status          AgentStatus               `json:"status"`
	Lifecycle       LifecycleState            `json:"lifecycle"`
	AgentSessionID  string                    `json:"agent_session_id,omitempty"`
	SessionName     string                    `json:"session_name,omitempty"`
	PendingRequests int                       `json:"pending_requests"`
	QueuedMessages  int                       `json:"queued_messages"`
	LoginRequired   *agentstate.LoginRequired `json:"login_required,omitempty"`
	LimitStop       *agentstate.LimitStop     `json:"limit_stop,omitempty"`
	RetryWait       *agentstate.RetryWait     `json:"retry_wait,omitempty"`
	Usage           *agentstate.AgentUsage    `json:"usage,omitempty"`
	Settings        *agentstate.Settings      `json:"settings,omitempty"`
	// HeartbeatSeconds is how often instance.heartbeat is sent; 0 when it
	// is off. A receiver that misses a few takes the instance as stopped.
	HeartbeatSeconds int `json:"heartbeat_seconds,omitempty"`
}

// Sign is the X-AgentAPI-Signature-256 of body sent at timestamp (Unix
// seconds): "sha256=" and the hex HMAC-SHA256, keyed with secret, of
// "<timestamp>.<body>".
func Sign(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// SignRequest makes req, which sends body, a JSON request signed with
// secret now, as a launcher or the hub check sends its events: Content-Type,
// X-AgentAPI-Timestamp and, with a secret, X-AgentAPI-Signature-256. The
// caller sets the event and anything else.
func SignRequest(req *http.Request, secret string, body []byte) {
	SignRequestAt(req, secret, body, time.Now())
}

// SignRequestAt is SignRequest signed at the time given: a webhook event
// is signed when it was made, on every attempt, so the receiver keeps its
// ID for as long as a copy would pass.
func SignRequestAt(req *http.Request, secret string, body []byte, at time.Time) {
	timestamp := strconv.FormatInt(at.Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(HeaderTimestamp, timestamp)
	if secret != "" {
		req.Header.Set(HeaderSignature, Sign(secret, timestamp, body))
	}
}

// Verify checks that body, received with header, was signed with secret
// at most MaxSkew before or after now, and says why not.
func Verify(secret string, header http.Header, body []byte, now time.Time) error {
	timestamp := header.Get(HeaderTimestamp)
	unix, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return errors.New("no timestamp")
	}
	if age := now.Sub(time.Unix(unix, 0)); age > MaxSkew || age < -MaxSkew {
		return fmt.Errorf("signed more than %s from now", MaxSkew)
	}
	signature := header.Get(HeaderSignature)
	if signature == "" {
		return errors.New("no signature")
	}
	if !hmac.Equal([]byte(Sign(secret, timestamp, body)), []byte(signature)) {
		return errors.New("signed with another secret")
	}
	return nil
}
