package usage

import (
	"context"
	"errors"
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

// ErrNoHistory is what a Fetch returns for an instance that has no GET
// /spend/history (before 6.1): it is asked again only once its run or
// version changes.
var ErrNoHistory = errors.New("the instance is older than 6.1: it has no GET /spend/history")

// Fetch reads GET /spend/history?from=&before= of the instance id: the
// days its scope spent in the hours from from (zero for its first) to
// before.
type Fetch func(ctx context.Context, id string, from, before time.Time) (instanceapi.SpendHistory, error)

// Run backfills the scopes the hub recorded from summaries, and fills the
// gaps of those an instance reports, until ctx ends, one at a time,
// through fetch.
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
		filled := 0
		for _, scope := range u.toFill(clock.Now()) {
			if ctx.Err() != nil {
				return
			}
			if u.fill(ctx, scope, fetch, clock.Now()) {
				filled++
			}
		}
		if filled > 0 {
			u.logger.Info(fmt.Sprintf("Read the hours the hub missed of %d scopes from their instances' logs", filled))
		}
		u.tellTooOld()
		select {
		case <-ctx.Done():
			return
		case <-u.wake:
		case <-ticker.C:
		}
	}
}

// attempt is a backfill or gap fill tried: of which run and version of
// the instance, when, and whether the instance was too old to answer.
type attempt struct {
	serverID, version string
	at                time.Time
	tooOld            bool
}

// waitLocked reports whether the try key of sc waits at now: one tried
// of the same run within backfillRetry, or of an instance too old to
// answer until its run or version changes. Caller holds u.mu.
func (u *Usage) waitLocked(key string, sc *scopeInfo, now time.Time) bool {
	a, ok := u.attempts[key]
	if !ok || a.serverID != sc.serverID || a.version != sc.version {
		return false
	}
	return a.tooOld || now.Sub(a.at) < backfillRetry
}

// toBackfill lists the scopes to backfill at now: those recorded from a
// summary and not backfilled, but those that wait (waitLocked).
func (u *Usage) toBackfill(now time.Time) []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	var scopes []string
	for scope, sc := range u.scopes {
		if sc.backfilled || sc.source != sourceInstance || sc.instanceID == "" || sc.recordedFrom == 0 || u.waitLocked(scope, sc, now) {
			continue
		}
		scopes = append(scopes, scope)
	}
	slices.Sort(scopes)
	return scopes
}

// toFill lists the scopes with gaps to fill at now from an instance: those
// an instance reports, but those that wait.
func (u *Usage) toFill(now time.Time) []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	var scopes []string
	for scope, sc := range u.scopes {
		if len(sc.gaps) == 0 || sc.instanceID == "" || u.waitLocked("gap "+scope, sc, now) {
			continue
		}
		scopes = append(scopes, scope)
	}
	slices.Sort(scopes)
	return scopes
}

// tryLocked notes a try key of sc at now, and reports whether it tried
// before. Caller holds u.mu.
func (u *Usage) tryLocked(key string, sc *scopeInfo, now time.Time) bool {
	_, retry := u.attempts[key]
	u.attempts[key] = attempt{serverID: sc.serverID, version: sc.version, at: now}
	return retry
}

// failed notes that the try key of scope from the instance id failed with
// err: logged once a hub run (Debug after), and for an instance too old,
// at Debug alone, counted for tellTooOld.
func (u *Usage) failed(ctx context.Context, key, scope, id string, retry bool, what string, err error) {
	if ctx.Err() != nil {
		return
	}
	u.mu.Lock()
	tooOld := errors.Is(err, ErrNoHistory)
	if tooOld {
		if a, ok := u.attempts[key]; ok {
			a.tooOld = true
			u.attempts[key] = a
		}
		u.tooOld[id] = struct{}{}
	}
	u.mu.Unlock()
	log := u.logger.Info
	if retry || tooOld {
		log = u.logger.Debug
	}
	log("Couldn't read an instance's usage "+what+"; trying again later", "instance", id, "scope", scope, "error", err)
}

// tellTooOld logs how many instances are too old to read their days, once
// that grows.
func (u *Usage) tellTooOld() {
	u.mu.Lock()
	n := len(u.tooOld)
	tell := n > u.told
	u.told = n
	u.mu.Unlock()
	if tell {
		u.logger.Info(fmt.Sprintf("%d instances are older than 6.1: the usage history can't read their usage before the hub recorded it, or while it missed them, until they are updated", n))
	}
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
	id, before := sc.instanceID, time.Unix(sc.recordedFrom, 0).UTC()
	retry := u.tryLocked(scope, sc, now)
	u.mu.Unlock()

	history, err := fetch(ctx, id, time.Time{}, before)
	if err == nil && history.Scope != scope {
		err = fmt.Errorf("it answers for another scope (%s)", history.Scope)
	}
	if err != nil {
		u.failed(ctx, scope, scope, id, retry, "before the hub recorded it", err)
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
	delete(u.tooOld, id)
	sc.backfilled = true
	u.backfills[scope] = days
	u.dirtyScopes[scope] = struct{}{}
	u.changedLocked()
	u.logger.Info("Kept an instance's usage from before the hub recorded it", "instance", id, "scope", scope, "days", len(days))
}

// fill reads the days of scope's first gap from the instance that last
// reported it, and keeps them; it reports whether it did.
func (u *Usage) fill(ctx context.Context, scope string, fetch Fetch, now time.Time) bool {
	u.mu.Lock()
	sc, ok := u.scopes[scope]
	if !ok || len(sc.gaps) == 0 {
		u.mu.Unlock()
		return false
	}
	id, g := sc.instanceID, sc.gaps[0]
	retry := u.tryLocked("gap "+scope, sc, now)
	u.mu.Unlock()

	from, before := time.Unix(g.From, 0).UTC(), time.Unix(g.Before, 0).UTC()
	history, err := fetch(ctx, id, from, before)
	if err == nil && history.Scope != scope {
		err = fmt.Errorf("it answers for another scope (%s)", history.Scope)
	}
	if err != nil {
		u.failed(ctx, "gap "+scope, scope, id, retry, "while the hub missed it", err)
		return false
	}
	// An instance before 6.2 doesn't take from: its days count every call
	// of the day.
	exact := history.From != nil && history.From.Equal(from)
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.tooOld, id)
	if !u.keepGapLocked(scope, g, history.Days, exact) {
		return false
	}
	delete(u.attempts, "gap "+scope)
	u.logger.Debug("Kept an instance's usage of the hours the hub missed", "instance", id, "scope", scope,
		"from", from, "before", before, "days", len(history.Days), "exact", exact)
	return true
}

// keepGapLocked keeps days as what scope spent in the gap g, if the scope
// still waits for it, and reports whether it did. Caller holds u.mu.
func (u *Usage) keepGapLocked(scope string, g gap, days []instanceapi.SpendHistoryDay, exact bool) bool {
	sc, ok := u.scopes[scope]
	if !ok {
		return false
	}
	n := slices.Index(sc.gaps, g)
	if n < 0 {
		return false
	}
	sc.gaps = slices.Delete(sc.gaps, n, n+1)
	u.gapFills[scope] = append(u.gapFills[scope], gapFill{gap: g, days: slices.Clone(days), exact: exact})
	u.dirtyScopes[scope] = struct{}{}
	u.changedLocked()
	return true
}
