package fleetdrift

import (
	"cmp"
	"encoding/json"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/hubdb"
)

const (
	// keep is how long an entry not seen since stays.
	keep = 30 * 24 * time.Hour
	// maxRows bounds the rows kept, a run's entry each.
	maxRows = 500
	// pruneEvery is how often the entries past keep go.
	pruneEvery = time.Hour
	// persistDelay is how long the drift gathers changes before they are
	// written.
	persistDelay = time.Second
)

// WireTypes are the drift's bodies, for the hub's schema.
var WireTypes = []reflect.Type{reflect.TypeFor[FleetDrift]()}

// FleetDrift is the drift the hub kept: the drift event's data.
type FleetDrift struct {
	Entries []FleetDriftEntry `json:"entries" nullable:"false" doc:"Each instance's protocol drift of the last 30 days, its runs added up, by instance, agent, version, kind and key."`
}

// FleetDriftEntry is an instance's drift of one key, its runs added up.
type FleetDriftEntry struct {
	InstanceID string               `json:"instance_id" doc:"The instance that reported it."`
	Kind       agentstate.DriftKind `json:"kind" doc:"What wasn't understood, as the summary's drift has it."`
	Agent      string               `json:"agent" doc:"The agent type whose CLI sent it or wrote the log."`
	Version    string               `json:"version,omitempty" doc:"The agent CLI's version; missing when it didn't say."`
	Key        string               `json:"key" doc:"What wasn't understood, short."`
	Count      int                  `json:"count" doc:"How often the instance saw it in the last 30 days, its runs added up."`
	FirstSeen  time.Time            `json:"first_seen" doc:"When it was first seen, of the runs kept."`
	LastSeen   time.Time            `json:"last_seen" doc:"When it was last seen."`
}

// rowKey names a row: an entry of a run of an instance.
type rowKey struct {
	instance, server string
	kind             agentstate.DriftKind
	agent, version   string
	key              string
}

// row is a run's figures of an entry.
type row struct {
	count       int
	first, last time.Time
}

// Drift is the hub's record of its instances' drift.
type Drift struct {
	mu     sync.Mutex
	rows   map[rowKey]row
	dirty  map[rowKey]struct{}
	pruned time.Time
	// pruneBefore has the rows before it deleted at the next write.
	pruneBefore time.Time
	// version counts the changes; data is the body's JSON at dataVersion.
	version, dataVersion uint64
	data                 []byte
	marker               *hubdb.Marker
	notify               func()
}

func empty() *Drift {
	return &Drift{rows: map[rowKey]row{}, dirty: map[rowKey]struct{}{}, version: 1}
}

// Notify has the drift call f after it changed, under its lock: f must not
// block or call into the drift. Set it before the drift is used.
func (d *Drift) Notify(f func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.notify = f
}

// changedLocked has the database write what changed and tells of it.
// Caller holds d.mu.
func (d *Drift) changedLocked() {
	d.version++
	d.marker.Mark()
	if d.notify != nil {
		d.notify()
	}
}

// Observe takes the drift a summary of the run server of the instance
// lists at now: each entry's count and times since that run started.
func (d *Drift) Observe(instance, server string, entries []agentstate.DriftEntry, now time.Time) {
	if instance == "" || len(entries) == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	before := now.Add(-keep)
	changed := false
	for _, e := range entries {
		last := e.LastSeen.UTC().Truncate(time.Second)
		if e.Count <= 0 || e.Key == "" || last.Before(before) {
			continue
		}
		k := rowKey{instance: instance, server: server, kind: e.Kind, agent: e.Agent, version: e.Version, key: e.Key}
		first := e.FirstSeen.UTC().Truncate(time.Second)
		if first.IsZero() || first.After(last) {
			first = last
		}
		r, ok := d.rows[k]
		if ok && r.count == e.Count && r.last.Equal(last) {
			continue
		}
		if !ok && len(d.rows) >= maxRows {
			d.dropOldestLocked()
		}
		if ok && r.first.Before(first) {
			first = r.first
		}
		d.rows[k] = row{count: e.Count, first: first, last: last}
		d.dirty[k] = struct{}{}
		changed = true
	}
	if changed {
		d.changedLocked()
	}
}

// dropOldestLocked forgets the row seen longest ago. Caller holds d.mu.
func (d *Drift) dropOldestLocked() {
	var oldest rowKey
	var at time.Time
	first := true
	for k, r := range d.rows {
		if first || r.last.Before(at) {
			oldest, at, first = k, r.last, false
		}
	}
	if !first {
		delete(d.rows, oldest)
		d.dirty[oldest] = struct{}{}
	}
}

// Forget drops the drift of the instance the hub forgot.
func (d *Drift) Forget(instance string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	changed := false
	for k := range d.rows {
		if k.instance == instance {
			delete(d.rows, k)
			d.dirty[k] = struct{}{}
			changed = true
		}
	}
	if changed {
		d.changedLocked()
	}
}

// Maintain drops, once every pruneEvery, the rows not seen for keep.
func (d *Drift) Maintain(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pruneLocked(now)
}

func (d *Drift) pruneLocked(now time.Time) {
	if now.Sub(d.pruned) < pruneEvery {
		return
	}
	d.pruned = now
	before := now.Add(-keep).UTC().Truncate(time.Second)
	changed := false
	for k, r := range d.rows {
		if r.last.Before(before) {
			delete(d.rows, k)
			changed = true
		}
	}
	d.pruneBefore = before
	if changed {
		d.changedLocked()
	} else {
		d.marker.Mark()
	}
}

// Entries is each instance's drift, its runs added up, by instance, agent,
// version, kind and key.
func (d *Drift) Entries() []FleetDriftEntry {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.entriesLocked()
}

func (d *Drift) entriesLocked() []FleetDriftEntry {
	type entryKey struct {
		instance       string
		kind           agentstate.DriftKind
		agent, version string
		key            string
	}
	sums := map[entryKey]*FleetDriftEntry{}
	for k, r := range d.rows {
		ek := entryKey{k.instance, k.kind, k.agent, k.version, k.key}
		e := sums[ek]
		if e == nil {
			e = &FleetDriftEntry{InstanceID: k.instance, Kind: k.kind, Agent: k.agent, Version: k.version, Key: k.key, FirstSeen: r.first, LastSeen: r.last}
			sums[ek] = e
		}
		e.Count += r.count
		if r.first.Before(e.FirstSeen) {
			e.FirstSeen = r.first
		}
		if r.last.After(e.LastSeen) {
			e.LastSeen = r.last
		}
	}
	out := make([]FleetDriftEntry, 0, len(sums))
	for _, e := range sums {
		out = append(out, *e)
	}
	slices.SortFunc(out, func(a, b FleetDriftEntry) int {
		return cmp.Or(cmp.Compare(a.InstanceID, b.InstanceID), cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.Version, b.Version),
			cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Key, b.Key))
	})
	return out
}

// JSON is the FleetDrift of the drift now, marshalled once until it changes.
func (d *Drift) JSON() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.data != nil && d.dataVersion == d.version {
		return d.data, nil
	}
	data, err := json.Marshal(FleetDrift{Entries: d.entriesLocked()})
	if err != nil {
		return nil, err
	}
	d.data, d.dataVersion = data, d.version
	return data, nil
}
