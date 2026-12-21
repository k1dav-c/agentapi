package webhook

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"text/template"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/netaddr"
	"github.com/coder/agentapi/lib/writeretry"
)

const (
	webhookEventRunStatusChanged = "run.status_changed"
	// webhookEventTest is sent on request (POST /webhook/test), whatever
	// the events chosen.
	webhookEventTest          = instanceapi.EventWebhookTest
	defaultWebhookTimeout     = 10 * time.Second
	defaultWebhookMaxAttempts = 3
	defaultWebhookHeartbeat   = 60 * time.Second
	// The longest wait between two attempts of a delivery.
	maxWebhookRetryDelay = 30 * time.Second
	// How long shutting down waits for instance.stopped to be delivered,
	// at most: no more than half the time Stop has left, which the HTTP
	// server's drain and the state database need too.
	webhookStopTimeout = 2 * time.Second
	webhookQueueSize   = 1024
)

// EventTypes are the events a webhook can be sent, for
// --webhook-events. A pattern ending in .* selects a group, * all of them.
var EventTypes = []string{
	webhookEventRunStatusChanged,
	webhookEventInstanceStarted, webhookEventInstanceHeartbeat, webhookEventInstanceStopped,
	webhookEventTaskStarted, webhookEventTaskCompleted, webhookEventTaskFailed,
	webhookEventRequestOpened, webhookEventRequestClosed,
	webhookEventLoginRequired, webhookEventLoginCompleted,
	webhookEventLimitStopped, webhookEventLimitCleared,
	webhookEventAgentError,
	webhookEventMessageCreated, webhookEventToolCompleted,
}

// defaultWebhookEvents are the events sent when none are chosen: those
// AgentAPI sent before the others existed.
var defaultWebhookEvents = []string{webhookEventRunStatusChanged}

// queuedEvent is an event waiting to be delivered.
type queuedEvent struct {
	instanceapi.WebhookEvent
	// done, if set, is closed once the event was delivered or given up on.
	done chan struct{}
}

type WebhookEventData struct {
	ServerID       string                  `json:"server_id" doc:"Random identifier of this AgentAPI run, as server_id in GET /status."`
	Status         instanceapi.AgentStatus `json:"status" doc:"Current agent status."`
	PreviousStatus instanceapi.AgentStatus `json:"previous_status" doc:"Previous agent status."`
	AgentType      instanceapi.AgentType   `json:"agent_type" doc:"Type of agent being used."`
	Transport      instanceapi.Transport   `json:"transport" doc:"How AgentAPI drives the agent: native."`
}

// Dispatcher delivers an AgentAPI's webhook events: one at a time from a
// queue, with retries, signed, and with instance.started, the heartbeats
// and instance.stopped. Queuing never blocks, so the emitter queues events
// under its lock.
type Dispatcher struct {
	mu        sync.RWMutex
	config    Config
	tmpl      *template.Template // nil when using the default JSON payload
	logger    *slog.Logger
	clock     quartz.Clock
	serverID  string
	agentType instanceapi.AgentType
	instance  instanceapi.WebhookInstance
	// startup is the configuration AgentAPI started with.
	startup Config
	queue   chan queuedEvent
	// snapshot, if set, gives the data of instance.started and
	// instance.heartbeat.
	snapshot func() any
	// configured, if set, is called after the configuration changed.
	configured func()
	// configChanged wakes the heartbeat loop when the interval changes.
	configChanged chan struct{}
	// ip finds the address {ip} in the public URL stands for. Only
	// RefreshIP asks it, outside the emitter's lock: a lookup may wait on
	// DNS, and the events are built under that lock.
	ip *netaddr.Resolver
	// refreshMu makes the lookups take turns, so an older answer can't
	// replace a newer one, and guards ip.
	refreshMu sync.Mutex
	// ipMu guards publicAddr, the address {ip} stands for in the events
	// and summaries; empty until one is found.
	ipMu       sync.Mutex
	publicAddr string
	// urlChanged, if set, is called (in a goroutine of its own) once the
	// public URL changed because {ip} did.
	urlChanged func()
}

// SetServerID sets the identifier of this AgentAPI run the events carry,
// the one the status reports. Call it before Start.
func (d *Dispatcher) SetServerID(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.serverID = id
}

// SetSnapshot has f give the data of instance.started, instance.heartbeat
// and instance.stopped. Call it before Start.
func (d *Dispatcher) SetSnapshot(f func() any) { d.snapshot = f }

// OnURLChange has f called, in a goroutine of its own, once the public URL
// changed because the address {ip} stands for did. Call it before Start.
func (d *Dispatcher) OnURLChange(f func()) { d.urlChanged = f }

// SetResolver replaces the lookup of the address {ip} stands for, for
// tests. It waits for a lookup that runs.
func (d *Dispatcher) SetResolver(r *netaddr.Resolver) {
	d.refreshMu.Lock()
	defer d.refreshMu.Unlock()
	d.ip = r
}

// SendHeartbeat queues an instance.heartbeat now, if the webhook sends it.
func (d *Dispatcher) SendHeartbeat() {
	d.emit(webhookEventInstanceHeartbeat, d.snapshotData())
}

// New returns a dispatcher of the events of an AgentAPI of agentType,
// which Start starts sending.
func New(config Config, logger *slog.Logger, agentType instanceapi.AgentType, clock quartz.Clock) (*Dispatcher, error) {
	tmpl, err := checkedTemplate(config)
	if err != nil {
		return nil, err
	}
	config = webhookConfigWithDefaults(config)
	serverID := randomWebhookID()
	return &Dispatcher{
		config:        config,
		tmpl:          tmpl,
		logger:        logger,
		clock:         clock,
		serverID:      serverID,
		agentType:     agentType,
		instance:      instanceapi.WebhookInstance{ServerID: serverID, AgentType: agentType, Transport: instanceapi.TransportNative},
		startup:       config,
		queue:         make(chan queuedEvent, webhookQueueSize),
		configChanged: make(chan struct{}, 1),
		ip:            &netaddr.Resolver{Now: func() time.Time { return clock.Now() }, Logger: logger},
	}, nil
}

// SetInstance describes the AgentAPI that sends the events.
func (d *Dispatcher) SetInstance(instance instanceapi.WebhookInstance) {
	d.mu.Lock()
	defer d.mu.Unlock()
	instance.ServerID = d.serverID
	instance.AgentType = d.agentType
	instance.Transport = instanceapi.TransportNative
	d.instance = instance
}

// Instance is the AgentAPI the events name, with the instance ID and the
// public URL the configuration sets.
func (d *Dispatcher) Instance() instanceapi.WebhookInstance {
	d.mu.RLock()
	instance := d.instance
	config := d.config
	d.mu.RUnlock()
	if config.InstanceID != "" {
		instance.ID = config.InstanceID
	}
	if config.PublicURL != "" {
		if expanded := d.publicURL(config, instance.Port); expanded != "" {
			instance.URL = expanded
		}
	}
	return instance
}

// publicURL is the public URL with its placeholders filled in. {ip} is
// the address RefreshIP last found: empty (no URL) until it found one.
func (d *Dispatcher) publicURL(config Config, port int) string {
	expanded := instanceapi.ExpandPlaceholders(config.PublicURL, port)
	if !instanceapi.HasIP(expanded) {
		return expanded
	}
	ip := d.cachedIP()
	if ip == "" {
		return ""
	}
	return instanceapi.ExpandIP(expanded, ip)
}

func (d *Dispatcher) cachedIP() string {
	d.ipMu.Lock()
	defer d.ipMu.Unlock()
	return d.publicAddr
}

// RefreshIP looks up the address {ip} in the public URL stands for: the
// one this machine reaches the webhook's receiver from, looked up again
// once the last answer is 30 seconds old, so after DHCP gives the machine
// another address the next heartbeat names it. When no address is found
// the last one stays. It may wait on DNS (for at most
// netaddr.DialTimeout), so it runs before the first event, when the
// configuration changes, before every heartbeat and on a loop of its own,
// never under a lock the events are built under.
func (d *Dispatcher) RefreshIP(ctx context.Context) {
	config := d.Config()
	if !instanceapi.HasIP(config.PublicURL) {
		return
	}
	d.refreshMu.Lock()
	ip, _ := d.ip.ResolveContext(ctx, netaddr.Target(config.URL))
	d.refreshMu.Unlock()
	if ip == "" {
		return
	}
	d.ipMu.Lock()
	previous := d.publicAddr
	d.publicAddr = ip
	d.ipMu.Unlock()
	if previous != "" && previous != ip {
		d.logger.Info("The public URL changed with this machine's address", "ip", ip)
		if d.urlChanged != nil {
			go d.urlChanged()
		}
	}
}

// refreshIPs keeps {ip} current between heartbeats, for the summary, the
// registry and the allowed hosts, until ctx ends.
func (d *Dispatcher) refreshIPs(ctx context.Context) {
	ticker := d.clock.NewTicker(netaddr.DefaultTTL, "webhook", "ip")
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.RefreshIP(ctx)
		}
	}
}

// wants reports whether events of type eventType are sent.
func (d *Dispatcher) wants(eventType string) bool {
	config := d.Config()
	return config.URL != "" && slices.ContainsFunc(config.Events, func(pattern string) bool { return webhookEventMatches(pattern, eventType) })
}

// randomWebhookID returns a random ID for an event or, until SetServerID,
// the run of the server.
func randomWebhookID() string {
	return rand.Text()
}

// StatusChanged queues run.status_changed, for the emitter's status change
// handler.
func (d *Dispatcher) StatusChanged(previous, current instanceapi.AgentStatus) {
	d.emit(webhookEventRunStatusChanged, WebhookEventData{
		ServerID:       d.serverID,
		Status:         current,
		PreviousStatus: previous,
		AgentType:      d.agentType,
		Transport:      instanceapi.TransportNative,
	})
}

// emit queues an event of type eventType with data, if such events are
// sent. It never blocks: when the queue is full the event is dropped.
func (d *Dispatcher) emit(eventType string, data any) bool {
	return d.enqueue(eventType, data, nil)
}

func (d *Dispatcher) enqueue(eventType string, data any, done chan struct{}) bool {
	if !d.wants(eventType) {
		return false
	}
	event := queuedEvent{WebhookEvent: d.newEvent(eventType, data), done: done}
	select {
	case d.queue <- event:
		return true
	default:
		d.logger.Warn("Webhook queue is full; dropping event", "event_id", event.ID, "event_type", event.Type)
		return false
	}
}

// newEvent returns a new event of type eventType with data, from this
// instance now.
func (d *Dispatcher) newEvent(eventType string, data any) instanceapi.WebhookEvent {
	instance := d.Instance()
	return instanceapi.WebhookEvent{
		ID:        randomWebhookID(),
		Type:      eventType,
		CreatedAt: d.clock.Now().UTC(),
		Instance:  &instance,
		Data:      data,
	}
}

// Start delivers the queued events, in order, until ctx ends, and sends
// instance.started and the heartbeats.
func (d *Dispatcher) Start(ctx context.Context) {
	// instance.started names the address.
	d.RefreshIP(ctx)
	d.emit(webhookEventInstanceStarted, d.snapshotData())
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case event := <-d.queue:
				d.deliver(ctx, event)
			}
		}
	}()
	go d.heartbeats(ctx)
	go d.refreshIPs(ctx)
}

func (d *Dispatcher) snapshotData() any {
	if d.snapshot == nil {
		return struct{}{}
	}
	return d.snapshot()
}

func (d *Dispatcher) heartbeats(ctx context.Context) {
	for {
		interval := d.Config().Heartbeat
		var timer *quartz.Timer
		var tick <-chan time.Time
		if interval > 0 {
			timer = d.clock.NewTimer(interval, "webhook", "heartbeat")
			tick = timer.C
		}
		select {
		case <-ctx.Done():
		case <-d.configChanged:
		case <-tick:
			d.RefreshIP(ctx)
			d.emit(webhookEventInstanceHeartbeat, d.snapshotData())
		}
		if timer != nil {
			timer.Stop()
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// Stop sends instance.stopped and waits for it to be delivered, for at
// most webhookStopTimeout and half the time ctx has left: the rest is for
// what Stop does after. Call it before ending the context Start was given.
func (d *Dispatcher) Stop(ctx context.Context) {
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Until(deadline)/2)
		defer cancel()
	}
	done := make(chan struct{})
	if !d.enqueue(webhookEventInstanceStopped, d.snapshotData(), done) {
		return
	}
	timer := d.clock.NewTimer(webhookStopTimeout, "webhook", "stop")
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		d.logger.Warn("Gave up waiting for the instance.stopped webhook")
	case <-ctx.Done():
	}
}

func (d *Dispatcher) renderBody(event instanceapi.WebhookEvent) ([]byte, error) {
	d.mu.RLock()
	tmpl := d.tmpl
	d.mu.RUnlock()

	if tmpl == nil {
		return json.Marshal(event)
	}

	data := WebhookTemplateData{
		ID:        event.ID,
		Type:      event.Type,
		CreatedAt: event.CreatedAt,
		Instance:  event.Instance,
	}
	if status, ok := event.Data.(WebhookEventData); ok {
		data.ServerID = status.ServerID
		data.Status = string(status.Status)
		data.PreviousStatus = string(status.PreviousStatus)
		data.AgentType = string(status.AgentType)
		data.Transport = string(status.Transport)
	}
	// The data as JSON has it, so templates use its JSON field names.
	raw, err := json.Marshal(event.Data)
	if err != nil {
		return nil, fmt.Errorf("encode webhook data: %w", err)
	}
	if err := json.Unmarshal(raw, &data.Data); err != nil {
		return nil, fmt.Errorf("decode webhook data: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("execute webhook template: %w", err)
	}
	return buf.Bytes(), nil
}

// webhookRetryDelay is the wait after failed attempt number attempt: a
// second, then twice as long each time, up to maxWebhookRetryDelay.
func webhookRetryDelay(attempt int) time.Duration {
	return writeretry.Backoff{Base: time.Second, Max: maxWebhookRetryDelay}.Delay(attempt)
}

func (d *Dispatcher) deliver(ctx context.Context, event queuedEvent) {
	if event.done != nil {
		defer close(event.done)
	}
	body, err := d.renderBody(event.WebhookEvent)
	if err != nil {
		d.logger.Error("Failed to render webhook body", "error", err)
		return
	}
	config := d.Config()
	client := webhookClient(config.Timeout)
	for attempt := 1; attempt <= config.MaxAttempts; attempt++ {
		_, err := d.send(ctx, config, client, event.WebhookEvent, body)
		if err == nil {
			return
		}
		var permanent *permanentWebhookError
		if attempt == config.MaxAttempts || errors.As(err, &permanent) {
			d.logger.Error("Webhook delivery failed", "event_id", event.ID, "event_type", event.Type, "attempts", attempt, "error", err)
			return
		}
		d.logger.Warn("Webhook delivery failed; retrying", "event_id", event.ID, "event_type", event.Type, "attempt", attempt, "error", err)
		timer := d.clock.NewTimer(webhookRetryDelay(attempt), "webhook", "retry")
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// webhookClient sends deliveries, each within timeout. A redirect is the
// receiver's answer, not a hop: followed, the POST comes back as a GET on
// 302 and 303, and a sign-in page that answers 200 passes for a delivery.
func webhookClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// permanentWebhookError is a response that trying again won't change: a
// client error other than a timeout or rate limit.
type permanentWebhookError struct{ status string }

func (e *permanentWebhookError) Error() string {
	return fmt.Sprintf("unexpected HTTP status %s", e.status)
}

// send POSTs one delivery of event and returns the receiver's status.
func (d *Dispatcher) send(ctx context.Context, config Config, client *http.Client, event instanceapi.WebhookEvent, body []byte) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, config.URL, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	instanceapi.SignRequestAt(request, config.Secret, body, event.CreatedAt)
	request.Header.Set("User-Agent", "AgentAPI-Webhook/1.0")
	request.Header.Set(instanceapi.HeaderDelivery, event.ID)
	request.Header.Set(instanceapi.HeaderEvent, event.Type)
	if event.Instance != nil && event.Instance.ID != "" {
		request.Header.Set(instanceapi.HeaderInstance, event.Instance.ID)
	}

	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer func() {
		// The rest of a short answer is read, so the connection is used
		// again.
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))
		_ = response.Body.Close()
	}()
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return response.Status, nil
	}
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		target := response.Header.Get("Location")
		if location, err := response.Location(); err == nil {
			target = location.String()
		}
		return response.Status, fmt.Errorf("unexpected HTTP status %s: a redirect to %s, which webhooks don't follow (a sign-in page in front of the receiver?)", response.Status, target)
	}
	if response.StatusCode >= 400 && response.StatusCode < 500 &&
		response.StatusCode != http.StatusRequestTimeout && response.StatusCode != http.StatusTooManyRequests {
		return response.Status, &permanentWebhookError{status: response.Status}
	}
	return response.Status, fmt.Errorf("unexpected HTTP status %s", response.Status)
}

// Test delivers a webhook.test event once, now, and reports the outcome.
func (d *Dispatcher) Test(ctx context.Context) (status string, err error) {
	config := d.Config()
	if config.URL == "" {
		return "", errors.New("no webhook URL is set")
	}
	event := d.newEvent(webhookEventTest, map[string]string{"message": "A test event from AgentAPI"})
	body, err := d.renderBody(event)
	if err != nil {
		return "", err
	}
	return d.send(ctx, config, webhookClient(config.Timeout), event, body)
}

// SendsToHub reports whether the webhook goes to a hub: it is signed and
// sends instance.* events, as agentapi hub join sets it. Only then does
// an instance send its insights (instanceapi.EventInsightsBatch).
func (d *Dispatcher) SendsToHub() bool {
	return d.Config().Secret != "" && d.wants(webhookEventInstanceHeartbeat)
}

// Deliver sends an event of eventType with data now, once, outside the
// queue, and returns the receiver's answer (at most 4 KiB of its body):
// for an event whose answer matters, such as insights.batch, which the
// hub answers with whether it takes them.
func (d *Dispatcher) Deliver(ctx context.Context, eventType string, data any) (int, []byte, error) {
	config := d.Config()
	if config.URL == "" {
		return 0, nil, errors.New("no webhook URL is set")
	}
	event := d.newEvent(eventType, data)
	body, err := json.Marshal(event)
	if err != nil {
		return 0, nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, config.URL, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	instanceapi.SignRequestAt(request, config.Secret, body, event.CreatedAt)
	request.Header.Set("User-Agent", "AgentAPI-Webhook/1.0")
	request.Header.Set(instanceapi.HeaderDelivery, event.ID)
	request.Header.Set(instanceapi.HeaderEvent, event.Type)
	if event.Instance != nil && event.Instance.ID != "" {
		request.Header.Set(instanceapi.HeaderInstance, event.Instance.ID)
	}
	response, err := webhookClient(config.Timeout).Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = response.Body.Close() }()
	answer, _ := io.ReadAll(io.LimitReader(response.Body, 4<<10))
	return response.StatusCode, answer, nil
}
