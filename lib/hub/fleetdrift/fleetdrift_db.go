package fleetdrift

import (
	"database/sql"
	"fmt"
	"maps"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/hubdb"
)

// New returns the drift the database keeps, which it writes from now on;
// with no database, drift kept in memory only.
func New(db *hubdb.DB, now time.Time) (*Drift, error) {
	d := empty()
	if db == nil {
		return d, nil
	}
	if err := hubdb.Each(db.SQL(), "SELECT instance_id, server_id, kind, agent, version, key, count, first_seen, last_seen FROM drift_entries",
		func(scan func(...any) error) error {
			var k rowKey
			var kind string
			var r row
			var first, last int64
			if err := scan(&k.instance, &k.server, &kind, &k.agent, &k.version, &k.key, &r.count, &first, &last); err != nil {
				return err
			}
			k.kind = agentstate.DriftKind(kind)
			r.first, r.last = time.Unix(first, 0).UTC(), time.Unix(last, 0).UTC()
			d.rows[k] = r
			return nil
		}); err != nil {
		return nil, fmt.Errorf("the hub's database %s: read the protocol drift: %w", db.Path(), err)
	}
	d.marker = db.Register("the protocol drift", d, persistDelay)
	d.pruneLocked(now)
	return d, nil
}

// Persist writes the rows that changed, in tx (a hubdb.Part).
func (d *Drift) Persist(tx *sql.Tx) (func(bool), error) {
	d.mu.Lock()
	dirty, pruneBefore := d.dirty, d.pruneBefore
	d.dirty, d.pruneBefore = map[rowKey]struct{}{}, time.Time{}
	rows := make(map[rowKey]row, len(dirty))
	for k := range dirty {
		if r, ok := d.rows[k]; ok {
			rows[k] = r
		}
	}
	d.mu.Unlock()
	done := func(committed bool) {
		if committed {
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		maps.Copy(d.dirty, dirty)
		if pruneBefore.After(d.pruneBefore) {
			d.pruneBefore = pruneBefore
		}
	}
	if !pruneBefore.IsZero() {
		if _, err := tx.Exec("DELETE FROM drift_entries WHERE last_seen < ?", pruneBefore.Unix()); err != nil {
			return done, err
		}
	}
	for k := range dirty {
		args := []any{k.instance, k.server, string(k.kind), k.agent, k.version, k.key}
		r, ok := rows[k]
		var err error
		if !ok {
			_, err = tx.Exec("DELETE FROM drift_entries WHERE instance_id = ? AND server_id = ? AND kind = ? AND agent = ? AND version = ? AND key = ?", args...)
		} else {
			_, err = tx.Exec(`INSERT INTO drift_entries (instance_id, server_id, kind, agent, version, key, count, first_seen, last_seen) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (instance_id, server_id, kind, agent, version, key) DO UPDATE SET count = excluded.count, first_seen = excluded.first_seen, last_seen = excluded.last_seen`,
				append(args, r.count, r.first.Unix(), r.last.Unix())...)
		}
		if err != nil {
			return done, err
		}
	}
	return done, nil
}

// Close writes what changed.
func (d *Drift) Close() error {
	return d.marker.Flush()
}
