package hub

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/coder/agentapi/lib/dispatch"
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
}

// streamEvents sends the browser the instances and the hub's version
// (instances) and the settings (favorites), and then each change:
// instance, with the instance, removed, with its ID, or favorites, with
// all of them; with the dispatch, its machines and jobs (dispatch) at
// first and after each change; with backups, how they go (backup) at
// first and after each snapshot.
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
