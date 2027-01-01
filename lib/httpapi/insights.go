package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/quartz"
	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/insights"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/statedb"
)

const (
	// insightsFlushEvery is how often the instance sends its hub what it
	// recorded (insights.batch).
	insightsFlushEvery = 5 * time.Minute
	// maxInsightsKeys bounds what the instance keeps between two batches.
	maxInsightsKeys = 2000
	// insightsDeliverTimeout bounds one batch's delivery, and
	// insightsStopTimeout the last one's as the server stops.
	insightsDeliverTimeout = 30 * time.Second
	insightsStopTimeout    = time.Second
	// maxClientHints bounds the requests answered whose client the module
	// keeps until they close.
	maxClientHints = 64
)

// insightsSender is what the insights need of the webhook.
type insightsSender interface {
	SendsToHub() bool
	Deliver(ctx context.Context, eventType string, data any) (int, []byte, error)
}

// clientHint is what a chat says of itself when it answers a request
// (X-Tendyard-Client): its device and whether it runs in the hub's frame.
type clientHint struct {
	device insights.Device
	framed *bool
}

// parseClientHint reads X-Tendyard-Client, "<phone|desktop>,<framed|standalone>";
// anything else says nothing.
func parseClientHint(value string) (clientHint, bool) {
	device, framing, ok := strings.Cut(strings.TrimSpace(value), ",")
	if !ok {
		return clientHint{}, false
	}
	var hint clientHint
	switch insights.Device(device) {
	case insights.DevicePhone, insights.DeviceDesktop:
		hint.device = insights.Device(device)
	default:
		return clientHint{}, false
	}
	switch framing {
	case "framed", "standalone":
		framed := framing == "framed"
		hint.framed = &framed
	default:
		return clientHint{}, false
	}
	return hint, true
}

// insightsAPI counts what the chat and the instance record and sends it
// to the hub every insightsFlushEvery: counts by day, event and its
// properties, never text. Without a hub, or with the hub's insights off,
// it keeps nothing. Its lock is a feature module's.
type insightsAPI struct {
	sender insightsSender
	agent  insights.Agent
	clock  quartz.Clock
	logger *slog.Logger

	mu  sync.Mutex
	agg *insights.Aggregator
	// hubOff is set once the hub answered that it takes no insights;
	// the next batch (empty) asks again.
	hubOff bool
	// hints are the clients that answered requests, until they close.
	hints map[string]clientHint
}

func newInsightsAPI(sender insightsSender, agent instanceapi.AgentType, clock quartz.Clock, logger *slog.Logger) *insightsAPI {
	return &insightsAPI{
		sender: sender, agent: insights.Agent(agent), clock: clock, logger: logger,
		agg: insights.NewAggregator(maxInsightsKeys), hints: map[string]clientHint{},
	}
}

// enabled reports whether events are kept: the webhook goes to a hub that
// takes them.
func (m *insightsAPI) enabled() bool {
	if !m.sender.SendsToHub() {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.hubOff
}

// add counts events from surface now, with the instance's agent type
// where they don't name one. They were checked.
func (m *insightsAPI) add(surface insights.Surface, events ...insights.Event) {
	if !m.enabled() {
		return
	}
	day := insights.Day(m.clock.Now())
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range events {
		if e.Agent == "" {
			e.Agent = m.agent
		}
		m.agg.Add(e, surface, day)
	}
}

// record counts an event the instance saw itself.
func (m *insightsAPI) record(e insights.Event) {
	if err := e.Validate(insights.SurfaceInstance); err != nil {
		m.logger.Error("An insights event outside the vocabulary", "error", err)
		return
	}
	m.add(insights.SurfaceInstance, e)
}

// answeredBy keeps the client that answered the request id, for its
// request.wait once it closes.
func (m *insightsAPI) answeredBy(id, header string) {
	hint, ok := parseClientHint(header)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.hints) >= maxClientHints {
		clear(m.hints)
	}
	m.hints[id] = hint
}

// takeHint returns, and forgets, the client that answered id.
func (m *insightsAPI) takeHint(id string) (clientHint, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	hint, ok := m.hints[id]
	delete(m.hints, id)
	return hint, ok
}

// flush sends the hub what was recorded, and learns whether it takes
// insights. Without a hub it drops it.
func (m *insightsAPI) flush(ctx context.Context) {
	m.mu.Lock()
	rows := m.agg.Drain()
	dropped := m.agg.Dropped
	m.agg.Dropped = 0
	asking := m.hubOff
	m.mu.Unlock()
	if dropped > 0 {
		m.logger.Debug("Dropped insights past the keys kept between batches", "events", dropped)
	}
	if !m.sender.SendsToHub() || (len(rows) == 0 && !asking) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, insightsDeliverTimeout)
	defer cancel()
	status, body, err := m.sender.Deliver(ctx, instanceapi.EventInsightsBatch, insights.Batch{Rows: rows})
	switch {
	case err != nil || status >= 500 || status == http.StatusTooManyRequests || status == http.StatusRequestTimeout:
		// Tried again with the next batch.
		m.mu.Lock()
		m.agg.Merge(rows)
		m.mu.Unlock()
		m.logger.Debug("Couldn't send the insights to the hub; trying with the next batch", "status", status, "error", err)
	case status == http.StatusOK:
		var answer insights.BatchAnswer
		if json.Unmarshal(body, &answer) == nil {
			m.mu.Lock()
			if m.hubOff == answer.Enabled {
				m.logger.Info("The hub's insights changed", "enabled", answer.Enabled)
			}
			m.hubOff = !answer.Enabled
			m.mu.Unlock()
		}
	case status >= 200 && status < 300:
		// A webhook that isn't a hub's takes any event: it keeps no
		// insights.
		m.mu.Lock()
		m.hubOff = true
		m.mu.Unlock()
	default:
		m.logger.Warn("The hub refused the insights; dropped them", "status", status, "answer", string(body))
	}
}

// flushOnStop sends what was counted since the last batch as the server
// stops, for at most insightsStopTimeout; it doesn't ask a hub that took
// none again.
func (m *insightsAPI) flushOnStop(ctx context.Context) {
	m.mu.Lock()
	skip := m.hubOff || m.agg.Len() == 0
	m.mu.Unlock()
	if skip {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, insightsStopTimeout)
	defer cancel()
	m.flush(ctx)
}

// start sends a batch every insightsFlushEvery until ctx ends.
func (m *insightsAPI) start(ctx context.Context) {
	go func() {
		ticker := m.clock.NewTicker(insightsFlushEvery, "insights", "flush")
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.flush(ctx)
			}
		}
	}()
}

// InsightsRequest is POST /insights.
type InsightsRequest struct {
	Body struct {
		Events []insights.Event `json:"events" nullable:"false" maxItems:"200" doc:"The events since the page last sent: each one of the vocabulary's (lib/insights), with only the properties it allows; never text."`
	}
}

// InsightsResponse is POST /insights's answer.
type InsightsResponse struct {
	Body struct {
		Enabled bool `json:"enabled" doc:"This instance keeps insights: its webhook goes to a hub that takes them. Off, it dropped the events, and the page stops sending."`
	}
}

func (s *Server) registerInsightsRoutes() {
	huma.Post(s.api, "/insights", func(_ context.Context, input *InsightsRequest) (*InsightsResponse, error) {
		resp := &InsightsResponse{}
		if !s.insights.enabled() {
			return resp, nil
		}
		if err := insights.ValidateAll(input.Body.Events, insights.SurfaceChat); err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		s.insights.add(insights.SurfaceChat, input.Body.Events...)
		resp.Body.Enabled = s.insights.enabled()
		return resp, nil
	}, func(o *huma.Operation) {
		o.Summary = "Record what the chat was used for"
		o.Description = "Takes the chat's usage events: which features it used and how its dialogs ended, by device and whether it ran in the hub's frame, never text. The instance counts them by day and sends the counts to its hub with the next insights.batch (every 5 minutes); without a hub, or when the hub's insights are off, it drops them and answers `enabled: false`. Returns 400 for an event or property outside the vocabulary."
		o.Errors = []int{400}
	})
}

// observeInsights counts what the instance sees of its agent, from the
// conversation's events, until ctx ends: requests and their wait, usage
// limit stops, failed turns, errors, restarts and logins. loginCounted says
// that an earlier run counted the login the agent waited for.
func (s *Server) observeInsights(ctx context.Context, loginCounted bool) {
	o := &insightsObserver{m: s.insights, source: s.emitter, open: map[string]bool{}, loginCounted: loginCounted}
	if s.stateDB != nil {
		o.keepLoginCounted = func(counted bool) {
			s.stateDB.SetMeta(statedb.MetaLoginCounted, strconv.FormatBool(counted))
		}
	}
	go o.run(ctx)
}

// insightsObserver reads the emitter like an /events client, as the
// webhook's observer does.
type insightsObserver struct {
	m      *insightsAPI
	source interface {
		SubscribeTo(wants func(convstate.EventType) bool, since uint64, epoch string) (int, <-chan convstate.Event, []convstate.Event)
		Unsubscribe(id int)
	}
	epoch     string
	seq       uint64
	status    convstate.StatusChangeBody
	open      map[string]bool
	lastError uint64
	// ended is the latest task seen ended.
	ended taskMark
	// loginCounted is set from the login the agent stops for until it is up
	// again: what it tries in between, a restart of AgentAPI included, is
	// the same one. keepLoginCounted keeps it for the next run; nil keeps
	// nothing.
	loginCounted     bool
	keepLoginCounted func(counted bool)
}

type taskMark struct {
	id int
	at time.Time
}

func insightsObserved(t convstate.EventType) bool {
	switch t {
	case convstate.EventTypeStatusChange, convstate.EventTypeRequestUpdate, convstate.EventTypeError,
		convstate.EventTypeTaskUpdate, convstate.EventTypeSessionSync:
		return true
	case convstate.EventTypeMessageUpdate, convstate.EventTypeRichMessageUpdate, convstate.EventTypeHeartbeat,
		convstate.EventTypeQueueUpdate, convstate.EventTypeSummaryUpdate:
		return false
	}
	return false
}

func (o *insightsObserver) run(ctx context.Context) {
	first := true
	for ctx.Err() == nil {
		id, events, replay := o.source.SubscribeTo(insightsObserved, o.seq, o.epoch)
		last := o.seq
		for _, event := range replay {
			if sync, ok := event.Payload.(convstate.SessionSyncBody); ok {
				o.epoch = sync.Epoch
				o.seq = max(o.seq, sync.Seq)
				continue
			}
			if seq := event.Seq(); seq != 0 && seq <= last {
				continue
			}
			o.handle(event, first)
		}
		first = false
	read:
		for {
			select {
			case <-ctx.Done():
				o.source.Unsubscribe(id)
				return
			case event, ok := <-events:
				if !ok {
					break read
				}
				if sync, ok := event.Payload.(convstate.SessionSyncBody); ok {
					o.epoch = sync.Epoch
				}
				o.seq = max(o.seq, event.Seq())
				o.handle(event, false)
			}
		}
	}
}

// handle takes an event; quiet takes in the state without counting.
func (o *insightsObserver) handle(event convstate.Event, quiet bool) {
	switch p := event.Payload.(type) {
	case convstate.StatusChangeBody:
		previous := o.status
		o.status = p
		o.loginChanged(p)
		if quiet {
			return
		}
		if previous.LimitStop == nil && p.LimitStop != nil {
			o.m.record(insights.Event{Name: "agent.limit_stop"})
		}
		if p.Lifecycle != previous.Lifecycle {
			switch p.Lifecycle {
			case instanceapi.LifecycleRestarting, instanceapi.LifecycleExited, instanceapi.LifecycleFailed:
				o.m.record(insights.Event{Name: "agent.restart", Variant: string(p.Lifecycle)})
			case instanceapi.LifecycleStarting, instanceapi.LifecycleReady, instanceapi.LifecycleRunning:
			}
		}
	case convstate.RequestUpdateBody:
		o.requestUpdated(p.RequestState, quiet)
	case convstate.ErrorBody:
		if p.Number() != 0 && p.Number() <= o.lastError {
			return
		}
		o.lastError = max(o.lastError, p.Number())
		// The error that asks for the login is the login, counted above.
		login := o.status.LoginRequired
		asksLogin := login != nil && login.Message != "" && strings.HasPrefix(p.Message, login.Message)
		if !quiet && !asksLogin {
			o.m.record(insights.Event{Name: "agent.error", Variant: string(p.Level)})
		}
	case convstate.TaskUpdateBody:
		task := p.Task
		if !task.Final() {
			return
		}
		mark := taskMark{task.ID, task.StartedAt}
		if mark == o.ended || (task.ID < o.ended.id && !task.StartedAt.After(o.ended.at)) {
			return
		}
		o.ended = mark
		if !quiet && task.Status == instanceapi.TaskStatusFailed {
			o.m.record(insights.Event{Name: "agent.turn_failed"})
		}
	}
}

// loginChanged counts the login the agent stops for, once until it is up
// again.
func (o *insightsObserver) loginChanged(status convstate.StatusChangeBody) {
	up := status.Lifecycle == instanceapi.LifecycleReady || status.Lifecycle == instanceapi.LifecycleRunning
	switch {
	case status.LoginRequired != nil && !o.loginCounted:
		o.m.record(insights.Event{Name: "agent.login_required"})
		o.loginCounted = true
	case status.LoginRequired == nil && up && o.loginCounted:
		o.loginCounted = false
	default:
		return
	}
	if o.keepLoginCounted != nil {
		o.keepLoginCounted(o.loginCounted)
	}
}

func (o *insightsObserver) requestUpdated(state agentstate.RequestState, quiet bool) {
	if state.Status == agentstate.RequestStatusPending {
		o.open[state.ID] = true
		return
	}
	if !o.open[state.ID] {
		return
	}
	delete(o.open, state.ID)
	hint, hinted := o.m.takeHint(state.ID)
	if quiet {
		return
	}
	e := insights.Event{Name: "request.wait", Variant: string(state.Kind), Result: requestResult(state)}
	if state.ClosedAt != nil && !state.CreatedAt.IsZero() {
		ms := max(state.ClosedAt.Sub(state.CreatedAt).Milliseconds(), 0)
		ms = min(ms, insights.MaxDuration.Milliseconds())
		e.DurationMS = &ms
	}
	if hinted {
		e.Device, e.Framed = hint.device, hint.framed
	}
	o.m.record(e)
}

// requestResult is how a closed request ended.
func requestResult(state agentstate.RequestState) insights.Result {
	if state.Status != agentstate.RequestStatusResolved || state.Response == nil {
		return insights.ResultCancel
	}
	if len(state.Response.Answers) > 0 {
		return insights.ResultAnswer
	}
	for _, option := range state.Options {
		if option.ID != state.Response.OptionID {
			continue
		}
		switch option.Kind {
		case agentstate.OptionKindAllow, agentstate.OptionKindAllowAlways:
			return insights.ResultApprove
		case agentstate.OptionKindDeny, agentstate.OptionKindCancel:
			return insights.ResultDeny
		case agentstate.OptionKindOther:
			return insights.ResultAnswer
		}
	}
	return insights.ResultAnswer
}

// updateErrorCode is the category of an update's failure, from its error:
// never its text.
func updateErrorCode(err error) insights.ErrorCode {
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "checksum"), strings.Contains(message, "verify"), strings.Contains(message, "signature"):
		return insights.ErrorVerify
	case strings.Contains(message, "download"), strings.Contains(message, "latest release"), strings.Contains(message, "look up"):
		return insights.ErrorDownload
	case strings.Contains(message, "restart"):
		return insights.ErrorRestart
	case strings.Contains(message, "install"), strings.Contains(message, "replace"), strings.Contains(message, "permission"):
		return insights.ErrorInstall
	}
	return insights.ErrorOther
}
