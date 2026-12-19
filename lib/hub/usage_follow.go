package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/instanceapi"
)

// The usage history (lib/hub/usage) takes the store's changes through
// these, and reads an instance's earlier days, and those of the hours the
// hub missed, through fetchSpendHistory.

// maxSpendHistory bounds the answer of an instance's GET /spend/history:
// two years of days, each split by a few models, is far less.
const maxSpendHistory = 16 << 20

// subjectOf is who i is to the usage history.
func subjectOf(i *Instance) usage.Subject {
	return usage.Subject{
		ID: i.ID, ServerID: i.ServerID, Name: i.Name, Machine: strings.TrimSpace(i.Hostname), Group: i.Group, Agent: i.AgentType,
		Version: i.Version,
	}
}

// recordUsage is the store's subscriber that keeps the usage history.
func recordUsage(u *usage.Usage, c change) {
	switch c.kind {
	case changeWork:
		u.AddWork(c.subject, c.start, c.end, c.at)
	case changeSpend:
		u.SetSpend(c.spend.Scope, c.subject, c.spend.Hours, c.at)
	case changeInstance:
		if c.before == nil || c.before.Name != c.instance.Name || c.before.Hostname != c.instance.Hostname || c.before.Group != c.instance.Group {
			u.See(subjectOf(&c.instance), c.at)
		}
	case changeRemoved, changeSettings:
	}
}

// followUsage has the usage history take the store's changes from now on,
// and the work the instances' logs have that it didn't count.
func followUsage(u *usage.Usage, s *store) {
	now := s.clock.Now()
	s.workLogs(func(i *Instance, start, end time.Time) { u.AddWork(subjectOf(i), start, end, now) })
	s.onChange(func(c change) { recordUsage(u, c) })
}

// workingNow is the hub's clock now and the instances at work, for the
// usage history.
func (s *store) workingNow() (time.Time, map[string]usage.Working) {
	s.mu.Lock()
	defer s.mu.Unlock()
	working := map[string]usage.Working{}
	for id, i := range s.instances {
		if !i.work.since.IsZero() {
			working[id] = usage.Working{Since: i.work.since, Subject: subjectOf(i)}
		}
	}
	return s.clock.Now(), working
}

// fetchSpendHistory reads GET /spend/history?from=&before= of the
// instance id, where the hub follows it, with the token it sends it; from
// is left out when zero.
func (h *Hub) fetchSpendHistory(ctx context.Context, id string, from, before time.Time) (instanceapi.SpendHistory, error) {
	var history instanceapi.SpendHistory
	instance, ok := h.store.get(id)
	if !ok {
		return history, errors.New("the hub no longer has the instance")
	}
	if instance.Connection != instanceapi.ConnectionConnected {
		return history, errors.New("the instance isn't connected")
	}
	if err := h.checkInstanceURL(instance.URL); err != nil {
		return history, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	query := url.Values{"before": {before.UTC().Format(time.RFC3339)}}
	if !from.IsZero() {
		query.Set("from", from.UTC().Format(time.RFC3339))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, instance.URL+"/spend/history?"+query.Encode(), nil)
	if err != nil {
		return history, err
	}
	if token := h.tokenFor(instance); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return history, fmt.Errorf("unreachable: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		// An instance before 6.1.
		return history, usage.ErrNoHistory
	}
	if resp.StatusCode != http.StatusOK {
		return history, fmt.Errorf("GET /spend/history: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSpendHistory+1))
	if err != nil {
		return history, err
	}
	if len(data) > maxSpendHistory {
		return history, errors.New("GET /spend/history: the answer is too large")
	}
	if err := json.Unmarshal(data, &history); err != nil {
		return history, fmt.Errorf("GET /spend/history: %w", err)
	}
	return history, nil
}
