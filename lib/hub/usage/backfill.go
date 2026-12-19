package usage

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/instanceapi"
)

const (
	// backfillRetry is how long the hub waits to backfill a scope again
	// from the same run of its instance after a failure.
	backfillRetry = time.Hour
	// backfillScan is how often Run looks for scopes to backfill without
	// being woken.
	backfillScan = 10 * time.Minute
)

// Fetch reads GET /spend/history?before= of the instance id: the days
// its scope spent before before.
type Fetch func(ctx context.Context, id string, before time.Time) (instanceapi.SpendHistory, error)

// Run backfills the scopes the hub recorded from summaries until ctx ends,
// one at a time, through fetch.
func (u *Usage) Run(ctx context.Context, fetch Fetch, clock quartz.Clock) {
	if u.db == nil {
		return
	}
	ticker := clock.NewTicker(backfillScan, "usage", "backfill")
	defer ticker.Stop()
	for {
		for _, scope := range u.toBackfill(clock.Now()) {
			if ctx.Err() != nil {
				return
			}
			u.backfill(ctx, scope, fetch, clock.Now())
		}
		select {
		case <-ctx.Done():
			return
		case <-u.wake:
		case <-ticker.C:
		}
	}
}

// toBackfill lists the scopes to backfill at now: those recorded from a
// summary and not backfilled, but those tried of the same run within
// backfillRetry.
func (u *Usage) toBackfill(now time.Time) []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	var scopes []string
	for scope, sc := range u.scopes {
		if sc.backfilled || sc.source != sourceInstance || sc.instanceID == "" || sc.recordedFrom == 0 {
			continue
		}
		if a, ok := u.attempts[scope]; ok && a.serverID == sc.serverID && now.Sub(a.at) < backfillRetry {
			continue
		}
		scopes = append(scopes, scope)
	}
	slices.Sort(scopes)
	return scopes
}

// backfill reads scope's days before its own record from the instance
// that last reported it, and keeps them.
func (u *Usage) backfill(ctx context.Context, scope string, fetch Fetch, now time.Time) {
	u.mu.Lock()
	sc, ok := u.scopes[scope]
	if !ok {
		u.mu.Unlock()
		return
	}
	id, serverID, before := sc.instanceID, sc.serverID, time.Unix(sc.recordedFrom, 0).UTC()
	_, retry := u.attempts[scope]
	u.attempts[scope] = attempt{serverID: serverID, at: now}
	u.mu.Unlock()

	history, err := fetch(ctx, id, before)
	if err == nil && history.Scope != scope {
		err = fmt.Errorf("it answers for another scope (%s)", history.Scope)
	}
	if err != nil {
		// Logged once a hub run; an instance before 6.1 fails every time.
		if ctx.Err() == nil {
			log := u.logger.Info
			if retry {
				log = u.logger.Debug
			}
			log("Couldn't read an instance's usage before the hub recorded it; trying again later", "instance", id, "scope", scope, "error", err)
		}
		return
	}
	last := before.Truncate(24 * time.Hour).Format(time.DateOnly)
	days := slices.DeleteFunc(slices.Clone(history.Days), func(d instanceapi.SpendHistoryDay) bool { return d.Date > last })

	u.mu.Lock()
	defer u.mu.Unlock()
	sc, ok = u.scopes[scope]
	if !ok || sc.backfilled {
		return
	}
	sc.backfilled = true
	u.backfills[scope] = days
	u.dirtyScopes[scope] = struct{}{}
	u.changedLocked()
	u.logger.Info("Kept an instance's usage from before the hub recorded it", "instance", id, "scope", scope, "days", len(days))
}
