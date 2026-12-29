package hub

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/hub/fleetdrift"
	hubinsights "github.com/coder/agentapi/lib/hub/insights"
	"github.com/coder/agentapi/lib/hub/logins"
	hubtasks "github.com/coder/agentapi/lib/hub/tasks"
	"github.com/coder/agentapi/lib/sse"
)

// hubHeartbeat is how often the browser's stream gets a heartbeat.
const hubHeartbeat = 15 * time.Second

// streamWriteTimeout is how long a browser's stream may take to take an
// event: one that stops reading ends, rather than keep its handler and
// subscriptions.
const streamWriteTimeout = 30 * time.Second

// removedEvent is the removed event of the browser's stream: the instance
// the hub forgot.
type removedEvent struct {
	ID string `json:"id"`
}

// heartbeatEvent is the heartbeat event of the browser's stream.
type heartbeatEvent struct {
	Time time.Time `json:"time"`
}

// hubEvents are the events of the browser's stream (GET /api/events), by
// name, with what each one's data is; for the schema (Schema).
type hubEvents struct {
	Instances instanceList   `json:"instances"`
	Instance  Instance       `json:"instance"`
	Removed   removedEvent   `json:"removed"`
	Favorites favoritesBody  `json:"favorites"`
	Heartbeat heartbeatEvent `json:"heartbeat"`
	// Dispatch is the issue dispatch's machines and jobs, whole, at first
	// and after each change; a hub without the dispatch sends none.
	Dispatch dispatch.Board `json:"dispatch"`
	// Backup is how the snapshots of the hub's database go, at first and
	// after each snapshot; a hub that takes none sends none.
	Backup backupStatus `json:"backup"`
	// Limits, Usage and Activity say that the accounts' limits, the usage
	// history (or the launchers' figures) and the activity changed: at
	// first, then at most every 10 s, 30 s and a minute, and on each hour.
	// The Usage page's cards read them again; a hub before 6.2 sends none,
	// and the cards read them on a timer.
	Limits   changedEvent `json:"limits"`
	Usage    changedEvent `json:"usage"`
	Activity changedEvent `json:"activity"`
	// Drift is the protocol drift the hub kept, whole, at first and at most
	// every 30 s after a change; a hub before 6.2 sends none.
	Drift fleetdrift.FleetDrift `json:"drift"`
	// Insights says whether the hub takes insights, at first and at most
	// every 30 s after new figures or the switch moved: the Insights card
	// reads again, and a page stops sending while it is off. A hub before
	// 6.5 sends none, and a page sends nothing.
	Insights hubinsights.InsightsState `json:"insights"`
	// Tasks says whether the hub keeps task cards, at first and at most
	// every 2 s after a card changed or the switch moved: the Tasks page
	// reads again. A hub before 6.6 sends none, and the page has no Tasks.
	Tasks hubtasks.TasksState `json:"tasks"`
	// Logins are the login tokens with a last day, whole, at first and
	// after each change, for the page's reminder; a hub before 6.10 sends
	// none, and the page has no Accounts.
	Logins logins.LoginsState `json:"logins"`
}

// streamEvents sends the browser the instances and the hub's version
// (instances) and the settings (favorites), and then each change:
// instance, with the instance, removed, with its ID, or favorites, with
// all of them; with the dispatch, its machines and jobs (dispatch) at
// first and after each change; with backups, how they go (backup) at
// first and after each snapshot; that the Usage page's limits, usage and
// activity changed (limits, usage, activity), the drift (drift) and
// whether the hub takes insights (insights) and keeps task cards (tasks),
// at first and as they change (live.go).
func (h *Hub) streamEvents(w http.ResponseWriter, r *http.Request) {
	if _, ok := w.(http.Flusher); !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	instances, settings, ch := h.store.subscribe()
	defer h.store.unsubscribe(ch)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	// Each event gets streamWriteTimeout to reach the browser (in real
	// time: the connection's clock); between events the stream may idle.
	rc := http.NewResponseController(w)
	sendRaw := func(event string, encoded []byte) bool {
		deadline := rc.SetWriteDeadline(time.Now().Add(h.streamWriteTimeout)) == nil
		if err := sse.Write(w, event, encoded); err != nil {
			return false
		}
		if err := rc.Flush(); err != nil {
			return false
		}
		if deadline {
			_ = rc.SetWriteDeadline(time.Time{})
		}
		return true
	}
	send := func(event string, data any) bool {
		encoded, err := json.Marshal(data)
		if err != nil {
			return false
		}
		return sendRaw(event, encoded)
	}
	// The board, marshalled once for every browser after each change.
	sendBoard := func(d *dispatch.Service) bool {
		data, err := d.BoardJSON()
		return err == nil && sendRaw("dispatch", data)
	}
	if !send("instances", newInstanceList(instances, h.clock.Now())) {
		return
	}
	// A page before 3.5 doesn't listen for it.
	if !send("favorites", favoritesBody{Favorites: settings.Favorites}) {
		return
	}
	// The dispatch's changes; nil, a channel that never says anything. A
	// page before 3.12 doesn't listen for them.
	var board <-chan struct{}
	if d := h.config.Dispatch; d != nil {
		var cancel func()
		board, cancel = d.Subscribe()
		defer cancel()
		if !sendBoard(d) {
			return
		}
	}
	// The backups' snapshots; nil, a channel that never says anything.
	var backup <-chan struct{}
	if h.backups != nil {
		var cancel func()
		backup, cancel = h.backups.Subscribe()
		defer cancel()
		if !send("backup", newBackupStatus(h.backups.Status())) {
			return
		}
	}
	// The Usage page's topics; their first events say that the hub sends
	// them (a page reads on a timer without), and have a page that
	// reconnects read again what it missed. A page before 6.2 doesn't
	// listen for them.
	limitsCh, cancelLimits := h.live.limits.subscribe()
	defer cancelLimits()
	usageCh, cancelUsage := h.live.usage.subscribe()
	defer cancelUsage()
	activityCh, cancelActivity := h.live.activity.subscribe()
	defer cancelActivity()
	driftCh, cancelDrift := h.live.drift.subscribe()
	defer cancelDrift()
	insightsCh, cancelInsights := h.live.insights.subscribe()
	defer cancelInsights()
	sendInsights := func() bool { return send("insights", h.insights.State(h.clock.Now())) }
	tasksCh, cancelTasks := h.live.tasks.subscribe()
	defer cancelTasks()
	sendTasks := func() bool { return send("tasks", h.tasks.State(h.clock.Now())) }
	loginsCh, cancelLogins := h.live.logins.subscribe()
	defer cancelLogins()
	sendLogins := func() bool { return send("logins", h.logins.State()) }
	sendChanged := func(event string) bool { return send(event, changedEvent{Time: h.clock.Now()}) }
	sendDrift := func() bool {
		data, err := h.drift.JSON()
		return err == nil && sendRaw("drift", data)
	}
	for _, event := range []string{"limits", "usage", "activity"} {
		if !sendChanged(event) {
			return
		}
	}
	if !sendDrift() || !sendInsights() || !sendTasks() || !sendLogins() {
		return
	}
	heartbeat := h.clock.NewTicker(hubHeartbeat, "hub", "browser heartbeat")
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if !send("heartbeat", heartbeatEvent{Time: h.clock.Now()}) {
				return
			}
		case <-backup:
			if !send("backup", newBackupStatus(h.backups.Status())) {
				return
			}
		case <-board:
			if !sendBoard(h.config.Dispatch) {
				return
			}
		case <-limitsCh:
			if !sendChanged("limits") {
				return
			}
		case <-usageCh:
			if !sendChanged("usage") {
				return
			}
		case <-activityCh:
			if !sendChanged("activity") {
				return
			}
		case <-driftCh:
			if !sendDrift() {
				return
			}
		case <-insightsCh:
			if !sendInsights() {
				return
			}
		case <-tasksCh:
			if !sendTasks() {
				return
			}
		case <-loginsCh:
			if !sendLogins() {
				return
			}
		case event, ok := <-ch:
			if !ok {
				return
			}
			var sent bool
			switch event.Kind {
			case eventInstance:
				// Marshalled once, for every browser (storeEvent.Data).
				sent = sendRaw("instance", event.Data)
			case eventRemoved:
				sent = send("removed", removedEvent{ID: event.Removed})
			case eventSettings:
				sent = send("favorites", favoritesBody{Favorites: event.Settings.Favorites})
			}
			if !sent {
				return
			}
		}
	}
}
