package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/sse"
)

const (
	// watchRetryMin and watchRetryMax bound the wait before the hub opens
	// an instance's summary stream again.
	watchRetryMin = time.Second
	watchRetryMax = 30 * time.Second
	// watchIdle is how long a summary stream may stay silent: it sends a
	// heartbeat every 15 seconds.
	watchIdle = 45 * time.Second
	// stoppedAfter is how many heartbeats an instance the hub can't reach
	// may miss before it counts as stopped.
	stoppedAfter = 3
	// defaultConnectGrace is how long the hub keeps trying before it calls
	// an instance unreachable: one that is starting doesn't listen yet when
	// its first event comes, and a stream drops now and then; both connect
	// again within it.
	defaultConnectGrace = 10 * time.Second
)

// watch starts (or starts again) following the summary of instance.
func (h *Hub) watch(instance Instance) {
	h.watchMu.Lock()
	defer h.watchMu.Unlock()
	if cancel, ok := h.watchers[instance.ID]; ok {
		cancel()
	}
	if h.ctx == nil || h.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(h.ctx)
	h.watchers[instance.ID] = cancel
	h.watchWG.Add(1)
	go func() {
		defer h.watchWG.Done()
		h.follow(ctx, instance.ID)
	}()
}

// unwatch stops following the instance id.
func (h *Hub) unwatch(id string) {
	h.watchMu.Lock()
	defer h.watchMu.Unlock()
	h.cancelWatchLocked(id)
}

// unwatchStopped stops following the instance id if it is still stopped:
// a new run of it may have started meanwhile, with a watch of its own.
func (h *Hub) unwatchStopped(id string) {
	h.watchMu.Lock()
	defer h.watchMu.Unlock()
	if current, ok := h.store.get(id); ok && current.Connection != instanceapi.ConnectionStopped {
		return
	}
	h.cancelWatchLocked(id)
}

// cancelWatchLocked ends the watch of the instance id, if there is one.
// Caller holds h.watchMu.
func (h *Hub) cancelWatchLocked(id string) {
	if cancel, ok := h.watchers[id]; ok {
		cancel()
		delete(h.watchers, id)
	}
}

// follow reads the instance's summary stream until ctx ends, opening it
// again after a failure. Within the connect grace a failure leaves the
// instance connecting (with its last summary, if it had one); it is
// unreachable once it has failed for longer, and stopped once it also
// missed its heartbeats (stoppedAfter).
func (h *Hub) follow(ctx context.Context, id string) {
	wait := watchRetryMin
	// When the failures began; zero while the stream is open.
	var failing time.Time
	for ctx.Err() == nil {
		instance, ok := h.store.get(id)
		if !ok || instance.Connection == instanceapi.ConnectionStopped {
			return
		}
		heard, err := h.readSummaries(ctx, instance, func(summary instanceapi.SummaryBody) {
			failing = time.Time{}
			wait = watchRetryMin
			h.applySummary(ctx, id, instance.URL, summary)
		})
		if ctx.Err() != nil {
			return
		}
		now := h.clock.Now()
		if failing.IsZero() {
			failing = now
		}
		// An address the hub refuses won't change by waiting: unreachable
		// at once, with the reason (and the flag to set for loopback).
		grace := now.Sub(failing) < h.config.ConnectGrace && !refusedAddress(err)
		if h.streamFailed(ctx, id, err, heard, now, grace) {
			return
		}
		timer := h.clock.NewTimer(wait, "hub", "retry")
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		wait = min(wait*2, watchRetryMax)
	}
}

// streamFailed records that the summary stream of id ended at now, with
// err (nil when it just ended), after it last said anything at heard; grace
// is whether the failures began within the connect grace. It reports
// whether the instance counts as stopped, which ends its watch.
func (h *Hub) streamFailed(ctx context.Context, id string, err error, heard, now time.Time, grace bool) bool {
	message := "the stream ended"
	if err != nil {
		message = err.Error()
	}
	var other *otherInstanceError
	answered := errors.As(err, &other)
	stopped := false
	_, _ = h.store.update(id, false, func(i *Instance) {
		if ctx.Err() != nil || i.Connection == instanceapi.ConnectionStopped {
			return
		}
		// What the hub saw of the instance working ends with what the
		// stream last said.
		i.heard = heard
		if !grace && i.Source == SourceWebhook && i.HeartbeatSeconds > 0 &&
			now.Sub(i.LastSeen) >= stoppedAfter*time.Duration(i.HeartbeatSeconds)*time.Second {
			// Killed without instance.stopped, such as with its workspace;
			// its next heartbeat follows it again.
			h.logger.Info("An instance stopped sending heartbeats; it counts as stopped", "instance", id, "last_seen", i.LastSeen)
			i.Connection = instanceapi.ConnectionStopped
			i.Error = ""
			i.answeredBy = ""
			i.failed = true
			stopped = true
			return
		}
		if answered {
			// Not a failure to wait out: the hub would show, and send
			// approvals to, another agent.
			if i.answeredBy != other.id {
				h.logger.Warn("Another AgentAPI answers at an instance's URL", "instance", id, "url", i.URL, "answers", other.id)
			}
			i.Connection = instanceapi.ConnectionUnreachable
			i.Error = message
			i.answeredBy = other.id
			i.failed = true
			return
		}
		i.answeredBy = ""
		if grace {
			i.Connection = instanceapi.ConnectionConnecting
			i.Error = message
			return
		}
		if i.Connection != instanceapi.ConnectionUnreachable || i.Error != message {
			h.logger.Warn("An instance is unreachable", "instance", id, "url", i.URL, "error", message)
		}
		i.Connection = instanceapi.ConnectionUnreachable
		i.Error = message
		i.failed = true
	})
	return stopped
}

// applySummary takes a summary that the watch of url read, and reports
// whether it did: the instance is connected, and url where the hub last
// confirmed it. One that comes after the instance stopped, or from a URL
// it left, is from a watch that ends. It ends the instance's mute once
// what it waits for changed (it logged in, or asks something else): the
// next thing counts again. One change of the store, so one event; the
// dispatch gets what the hub read as a sighting (sightings).
func (h *Hub) applySummary(ctx context.Context, id, url string, summary instanceapi.SummaryBody) bool {
	now := h.clock.Now()
	applied := false
	_, _ = h.store.update(id, false, func(i *Instance) {
		if ctx.Err() != nil || i.Connection == instanceapi.ConnectionStopped || i.URL != url {
			return
		}
		applied = true
		i.readAt = url
		if i.Muted != "" && i.Muted != instanceapi.AttentionKey(&summary) {
			h.logger.Info("An instance's mute ended: what it waits for changed", "instance", id)
			i.Muted = ""
		}
		i.Summary = &summary
		i.Connection = instanceapi.ConnectionConnected
		i.Error = ""
		i.answeredBy = ""
		i.failed = false
		i.confirmedURL = url
		i.confirmedRun = summary.Instance.ServerID
		i.LastSeen = now
		// Who it is, as it says: after a restart in place, another run
		// with its own server ID and version, also before its events say
		// so (an instance added by hand sends none). The hub keeps where
		// it reaches it.
		id := i.ID
		i.WebhookInstance = summary.Instance
		i.ID, i.URL = id, url
	})
	return applied
}

// sighting is what the hub read of instance at url for the issue
// dispatch: its spend, and the spans of work it saw that ended.
func sighting(instance Instance, url string) dispatch.Sighting {
	seen := dispatch.Sighting{InstanceID: instance.ID, URL: url, Spend: spendHours(instance.Summary)}
	if instance.Summary != nil {
		seen.ServerID = instance.Summary.Instance.ServerID
	}
	for _, span := range instance.work.spans {
		seen.Work = append(seen.Work, dispatch.WorkSpan{Start: span.start, End: span.end})
	}
	return seen
}

// otherInstanceError: another AgentAPI answers at an instance's URL.
type otherInstanceError struct{ id string }

func (e *otherInstanceError) Error() string {
	return fmt.Sprintf("another AgentAPI answers at this URL (%s)", e.id)
}

// readSummaries opens GET /events?only=summary of instance and calls got
// with every summary until the stream ends, or until one comes from
// another instance. It returns when the stream last said anything (a
// summary or a heartbeat), zero if it never opened.
func (h *Hub) readSummaries(ctx context.Context, instance Instance, got func(instanceapi.SummaryBody)) (heard time.Time, err error) {
	// Also a URL kept before the hub checked them, or one on its machine
	// without --allow-loopback-instances.
	if err := h.checkInstanceURL(instance.URL); err != nil {
		return heard, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, instance.URL+"/events?only=summary", nil)
	if err != nil {
		return heard, err
	}
	if token := h.tokenFor(instance); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := h.client.Do(req)
	if err != nil {
		return heard, fmt.Errorf("unreachable: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return heard, errors.New("the instance needs an API token (--instance-token)")
	case resp.StatusCode != http.StatusOK:
		return heard, fmt.Errorf("GET /events?only=summary: %s", resp.Status)
	case !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream"):
		return heard, errors.New("not an event stream: is it AgentAPI 1.1 or later?")
	}

	// A stream that stays silent past its heartbeats is dead.
	idle := h.clock.AfterFunc(watchIdle, cancel, "hub", "idle")
	defer idle.Stop()
	events := sse.NewReader(resp.Body, 4<<20)
	for {
		event, err := events.Next()
		if err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				return heard, err
			}
			break
		}
		idle.Reset(watchIdle, "hub", "idle")
		heard = h.clock.Now()
		if event.Type != "summary_update" {
			continue
		}
		var summary instanceapi.SummaryBody
		if err := json.Unmarshal([]byte(event.Data), &summary); err != nil {
			continue
		}
		if summary.Instance.ID != "" && summary.Instance.ID != instance.ID {
			// Its address went to another machine, or two machines have
			// the same name.
			return heard, &otherInstanceError{id: summary.Instance.ID}
		}
		got(summary)
	}
	if ctx.Err() != nil && h.ctx.Err() == nil {
		return heard, errors.New("the event stream went silent")
	}
	return heard, nil
}
