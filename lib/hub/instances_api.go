package hub

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/agentapi/internal/version"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// instanceList is GET /api/instances, and the first event of the browser's
// stream: the instances, without their tokens, and the hub's own version,
// which the page tells the older instances by.
type instanceList struct {
	Instances  []Instance `json:"instances" nullable:"false"`
	HubVersion string     `json:"hub_version"`
}

func newInstanceList(instances []Instance, now time.Time) instanceList {
	list := make([]Instance, len(instances))
	for i, instance := range instances {
		list[i] = instance.sent(now)
	}
	return instanceList{Instances: list, HubVersion: version.Version}
}

func (h *Hub) listInstances(w http.ResponseWriter, _ *http.Request) {
	jsonapi.Write(w, http.StatusOK, newInstanceList(h.store.list(), h.clock.Now()))
}

// addInstanceBody is POST /api/instances: the instance's URL, and its own
// API token when the hub's --instance-token isn't it.
type addInstanceBody struct {
	URL   string `json:"url"`
	Token string `json:"token,omitempty"`
}

// addInstance adds an instance by its URL (POST /api/instances): the hub
// asks it for its summary, which says its ID and name.
func (h *Hub) addInstance(w http.ResponseWriter, r *http.Request) {
	var body addInstanceBody
	if err := jsonapi.ReadLimit(w, r, &body, 16<<10); err != nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "send {\"url\": ..., \"token\": ...}")
		return
	}
	u, err := url.Parse(body.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "url must be an http or https URL")
		return
	}
	base := strings.TrimRight(body.URL, "/")
	// The same URLs as an event's, loopback included: a signed-in user
	// adds one on the hub's machine with --allow-loopback-instances too,
	// or the instance would never connect after the next restart.
	if err := h.checkInstanceURL(base); err != nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, err.Error())
		return
	}
	summary, err := h.fetchSummary(r.Context(), base, body.Token)
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusBadGateway, err.Error())
		return
	}
	id := summary.Instance.ID
	if id == "" {
		id = u.Host
	}
	if existing, ok := h.store.get(id); ok && existing.URL != base {
		// Adding a URL is no way to move an instance: the hub would send
		// its token there.
		jsonapi.WriteStatus(w, http.StatusConflict, "the hub has "+id+" at "+existing.URL+" already; forget it first")
		return
	}
	instance, _ := h.store.update(id, true, func(i *Instance) {
		i.WebhookInstance = summary.Instance
		i.ID = id
		i.URL = base
		i.Token = body.Token
		i.Source = SourceManual
		i.LastSeen = h.clock.Now()
		i.Summary = summary
		// The hub just read its summary there.
		i.Connection = instanceapi.ConnectionConnected
		i.confirmedURL = base
		i.Error = ""
		i.failed = false
		i.answeredBy = ""
	})
	h.watch(instance)
	jsonapi.Write(w, http.StatusOK, instance.sent(h.clock.Now()))
}

func (h *Hub) fetchSummary(ctx context.Context, base, token string) (*instanceapi.SummaryBody, error) {
	if err := h.checkInstanceURL(base); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/summary", nil)
	if err != nil {
		return nil, err
	}
	if token = cmp.Or(token, h.config.InstanceToken); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("unreachable: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, errors.New("the instance needs its API token")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET /summary: %s (is it AgentAPI 1.1 or later?)", resp.Status)
	}
	var summary instanceapi.SummaryBody
	if err := json.NewDecoder(resp.Body).Decode(&summary); err != nil {
		return nil, fmt.Errorf("GET /summary: %w", err)
	}
	return &summary, nil
}

// maxGroupName is the longest group name, in characters.
const maxGroupName = 40

// instanceChange is PATCH /api/instances/{id}: what it sets, the others
// left out.
type instanceChange struct {
	// Group puts the instance in a group; "" in none.
	Group *string `json:"group,omitempty"`
	// Muted mutes what it waits for now, until that changes; false ends
	// the mute.
	Muted *bool `json:"muted,omitempty"`
	// Pinned pins its machine, every instance on it, below the pinned
	// ones; false unpins it.
	Pinned *bool `json:"pinned,omitempty"`
}

// updateInstance changes what the hub's page sets on an instance (PATCH
// /api/instances/{id}): {"group": "..."} puts it in a group, "" in none;
// {"muted": true} mutes what it waits for now, until that changes, and
// {"muted": false} ends the mute; {"pinned": true} pins its machine,
// every instance on it, below the pinned ones, and {"pinned": false} unpins
// it.
func (h *Hub) updateInstance(w http.ResponseWriter, r *http.Request) {
	var body instanceChange
	if err := jsonapi.ReadLimit(w, r, &body, 4<<10); err != nil || (body.Group == nil && body.Muted == nil && body.Pinned == nil) {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "send {\"group\": ...}, {\"muted\": ...} or {\"pinned\": ...}")
		return
	}
	var group string
	if body.Group != nil {
		group = strings.Join(strings.Fields(*body.Group), " ")
		if utf8.RuneCountInString(group) > maxGroupName {
			jsonapi.WriteStatus(w, http.StatusBadRequest, fmt.Sprintf("a group name has at most %d characters", maxGroupName))
			return
		}
	}
	var nothingToMute bool
	updated, ok := h.store.update(instanceParam(r), false, func(i *Instance) {
		if body.Muted != nil {
			key := ""
			if *body.Muted {
				key = instanceapi.AttentionKey(i.Summary)
				nothingToMute = key == ""
			}
			if nothingToMute {
				return
			}
			i.Muted = key
		}
		if body.Group != nil {
			i.Group = group
		}
		switch {
		case body.Pinned == nil:
		case !*body.Pinned:
			i.Pin = 0
		case i.Pin == 0:
			i.Pin = pinLast
		}
	})
	if !ok {
		jsonapi.WriteStatus(w, http.StatusNotFound, "no such instance")
		return
	}
	if nothingToMute {
		jsonapi.WriteStatus(w, http.StatusConflict, "it doesn't need you now: nothing to mute")
		return
	}
	jsonapi.Write(w, http.StatusOK, updated.sent(h.clock.Now()))
}

// pinsBody is PUT /api/pins and its answer: the pinned instances' IDs,
// from the top.
type pinsBody struct {
	IDs []string `json:"ids" nullable:"false"`
}

// pinsConflict is PUT /api/pins with a list that isn't exactly the pinned
// ones (409): why, and the pinned ones in their order.
type pinsConflict struct {
	jsonapi.ErrorBody
	IDs []string `json:"ids" nullable:"false"`
}

// setPins orders the machines pinned to the top of the hub's page (PUT
// /api/pins): {"ids": [...]} names each of them by an instance on it, or
// more, from the top. An instance the hub doesn't have is 404; a list that
// isn't of exactly the pinned machines (one was pinned, unpinned or
// forgotten since) is 409, with the pinned instances in their order.
func (h *Hub) setPins(w http.ResponseWriter, r *http.Request) {
	var body pinsBody
	if err := jsonapi.ReadLimit(w, r, &body, 64<<10); err != nil || body.IDs == nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "send {\"ids\": [...]}: an instance of each pinned machine, from the top")
		return
	}
	listed := make(map[string]bool, len(body.IDs))
	for _, id := range body.IDs {
		if listed[id] {
			jsonapi.WriteStatus(w, http.StatusBadRequest, id+" is listed twice")
			return
		}
		listed[id] = true
	}
	pins, err := h.store.setPins(body.IDs)
	var unknown unknownInstanceError
	switch {
	case errors.As(err, &unknown):
		jsonapi.WriteStatus(w, http.StatusNotFound, err.Error())
		return
	case errors.Is(err, errPinsDiffer):
		jsonapi.Write(w, http.StatusConflict, pinsConflict{ErrorBody: jsonapi.ErrorBody{Code: jsonapi.StatusCode(http.StatusConflict), Message: err.Error(), Error: err.Error()}, IDs: pins})
		return
	}
	jsonapi.Write(w, http.StatusOK, pinsBody{IDs: pins})
}

func (h *Hub) removeInstance(w http.ResponseWriter, r *http.Request) {
	id := instanceParam(r)
	h.unwatch(id)
	if !h.store.remove(id) {
		jsonapi.WriteStatus(w, http.StatusNotFound, "no such instance")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// forgetBody is POST /api/instances/forget and its answer: the instances
// to forget, and those the hub forgot.
type forgetBody struct {
	IDs []string `json:"ids" nullable:"false"`
}

// forgetStopped forgets, at once, the instances listed that are stopped
// (POST /api/instances/forget): {"ids": [...]} lists them, and the answer
// lists those the hub forgot. One that isn't stopped now (it started
// again since the page listed it), or that the hub doesn't have, stays as
// it is. Each one forgotten is a removed event, as with DELETE.
func (h *Hub) forgetStopped(w http.ResponseWriter, r *http.Request) {
	var body forgetBody
	if err := jsonapi.ReadLimit(w, r, &body, 64<<10); err != nil || body.IDs == nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "send {\"ids\": [...]}: the stopped instances to forget")
		return
	}
	// Under watchMu, so that a run of one that starts meanwhile keeps the
	// watch it gets.
	h.watchMu.Lock()
	forgot := h.store.removeStopped(body.IDs)
	for _, id := range forgot {
		h.cancelWatchLocked(id)
	}
	h.watchMu.Unlock()
	jsonapi.Write(w, http.StatusOK, forgetBody{IDs: forgot})
}
