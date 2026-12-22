package limits

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/hubdb"
)

// The limits in the database: a row per account (limit_accounts), its
// identity, users and windows now as JSON, and a row per sample
// (limit_samples). The limits write the rows that changed, in one
// transaction.

// sampleKey names a sample's row.
type sampleKey struct {
	account, limit string
	observed       int64
}

// dirty is what of the limits the database is behind on: the accounts and
// samples to write again, or delete when the limits no longer have them,
// and the time before which samples go.
type dirty struct {
	accounts    map[string]struct{}
	samples     map[sampleKey]struct{}
	pruneBefore time.Time
}

func newDirty() dirty {
	return dirty{accounts: map[string]struct{}{}, samples: map[sampleKey]struct{}{}}
}

func (d *dirty) merge(o dirty) {
	for k := range o.accounts {
		d.accounts[k] = struct{}{}
	}
	for k := range o.samples {
		d.samples[k] = struct{}{}
	}
	if o.pruneBefore.After(d.pruneBefore) {
		d.pruneBefore = o.pruneBefore
	}
}

// accountRecord is an account's row.
type accountRecord struct {
	Identity Identity       `json:"identity"`
	Users    []user         `json:"users,omitempty"`
	Windows  []windowRecord `json:"windows,omitempty"`
	Seen     time.Time      `json:"seen,omitzero"`
}

// windowRecord is a window as an account's row has it.
type windowRecord struct {
	ID          string     `json:"id"`
	Label       string     `json:"label"`
	UsedPercent *float64   `json:"used_percent,omitempty"`
	ResetsAt    *time.Time `json:"resets_at,omitempty"`
	Seconds     int        `json:"seconds,omitempty"`
	Status      string     `json:"status,omitempty"`
	Observed    time.Time  `json:"observed,omitzero"`
	From        string     `json:"from,omitempty"`
}

func (a *account) record() accountRecord {
	r := accountRecord{Identity: a.identity, Seen: a.seen}
	for _, u := range a.users {
		r.Users = append(r.Users, *u)
	}
	slices.SortFunc(r.Users, func(x, y user) int { return strings.Compare(x.ID, y.ID) })
	for _, w := range a.windows {
		r.Windows = append(r.Windows, windowRecord{
			ID: w.id, Label: w.label, UsedPercent: w.current.used, ResetsAt: w.current.resetsAt, Seconds: w.seconds, Status: w.current.status,
			Observed: w.observed, From: w.from,
		})
	}
	slices.SortFunc(r.Windows, func(x, y windowRecord) int { return strings.Compare(x.ID, y.ID) })
	return r
}

type statement struct {
	query string
	args  []any
}

// Persist writes the rows that changed, in tx (a hubdb.Part).
func (l *Limits) Persist(tx *sql.Tx) (func(bool), error) {
	l.mu.Lock()
	d := l.dirty
	l.dirty = newDirty()
	var statements []statement
	add := func(query string, args ...any) { statements = append(statements, statement{query, args}) }
	if !d.pruneBefore.IsZero() {
		add("DELETE FROM limit_samples WHERE observed_at < ?", d.pruneBefore.Unix())
	}
	for id := range d.accounts {
		a, ok := l.accounts[id]
		if !ok {
			add("DELETE FROM limit_accounts WHERE id = ?", id)
			add("DELETE FROM limit_samples WHERE account_id = ?", id)
			continue
		}
		data, err := json.Marshal(a.record())
		if err != nil {
			l.mu.Unlock()
			l.restore(d)
			return nil, err
		}
		add("INSERT INTO limit_accounts (id, record) VALUES (?, ?) ON CONFLICT (id) DO UPDATE SET record = excluded.record", id, string(data))
	}
	for key := range d.samples {
		s, ok := l.findSampleLocked(key)
		if !ok {
			add("DELETE FROM limit_samples WHERE account_id = ? AND limit_id = ? AND observed_at = ?", key.account, key.limit, key.observed)
			continue
		}
		var used, resets any
		if s.used != nil {
			used = *s.used
		}
		if s.resetsAt != nil {
			resets = s.resetsAt.Unix()
		}
		add(`INSERT INTO limit_samples (account_id, limit_id, observed_at, used_percent, resets_at, status) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (account_id, limit_id, observed_at) DO UPDATE SET used_percent = excluded.used_percent, resets_at = excluded.resets_at, status = excluded.status`,
			key.account, key.limit, key.observed, used, resets, s.status)
	}
	l.mu.Unlock()
	done := func(committed bool) {
		if !committed {
			l.restore(d)
		}
	}
	for _, st := range statements {
		if _, err := tx.Exec(st.query, st.args...); err != nil {
			return done, err
		}
	}
	return done, nil
}

// restore has the database write d again.
func (l *Limits) restore(d dirty) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.dirty.merge(d)
}

// findSampleLocked is the sample key names, if the limits have it. Caller
// holds l.mu.
func (l *Limits) findSampleLocked(key sampleKey) (sample, bool) {
	a := l.accounts[key.account]
	if a == nil {
		return sample{}, false
	}
	w := a.windows[key.limit]
	if w == nil {
		return sample{}, false
	}
	for i := len(w.samples) - 1; i >= 0; i-- {
		switch at := w.samples[i].observed.Unix(); {
		case at == key.observed:
			return w.samples[i], true
		case at < key.observed:
			return sample{}, false
		}
	}
	return sample{}, false
}

// New returns the limits the database keeps, which it writes from now on;
// with no database, limits kept in memory only.
func New(db *hubdb.DB, now time.Time) (*Limits, error) {
	l := empty()
	if db == nil {
		return l, nil
	}
	if err := l.read(db.SQL()); err != nil {
		return nil, fmt.Errorf("the hub's database %s: read the usage limits: %w", db.Path(), err)
	}
	l.dirty = newDirty()
	l.pruneLocked(now)
	l.marker = db.Register("the accounts' usage limits", l, persistDelay)
	l.changedLocked()
	return l, nil
}

// read takes what the database keeps.
func (l *Limits) read(db *sql.DB) error {
	err := hubdb.Each(db, "SELECT id, record FROM limit_accounts", func(scan func(...any) error) error {
		var id, data string
		if err := scan(&id, &data); err != nil {
			return err
		}
		var r accountRecord
		if err := json.Unmarshal([]byte(data), &r); err != nil {
			return fmt.Errorf("account %s: %w", id, err)
		}
		a := &account{id: id, identity: r.Identity, users: map[string]*user{}, windows: map[string]*window{}, seen: r.Seen, saved: r.Seen}
		for _, u := range r.Users {
			copied := u
			a.users[u.ID] = &copied
		}
		for _, w := range r.Windows {
			a.windows[w.ID] = &window{
				id: w.ID, label: w.Label, seconds: w.Seconds, observed: w.Observed, from: w.From,
				current: value{used: w.UsedPercent, resetsAt: w.ResetsAt, status: w.Status},
			}
		}
		l.accounts[id] = a
		return nil
	})
	if err != nil {
		return err
	}
	return hubdb.Each(db, "SELECT account_id, limit_id, observed_at, used_percent, resets_at, status FROM limit_samples ORDER BY account_id, limit_id, observed_at",
		func(scan func(...any) error) error {
			var accountID, limitID, status string
			var observed int64
			var used sql.NullFloat64
			var resets sql.NullInt64
			if err := scan(&accountID, &limitID, &observed, &used, &resets, &status); err != nil {
				return err
			}
			a := l.accounts[accountID]
			if a == nil {
				return nil
			}
			w := a.windows[limitID]
			if w == nil {
				w = &window{id: limitID, label: limitID}
				a.windows[limitID] = w
			}
			s := sample{observed: time.Unix(observed, 0).UTC(), value: value{status: status}}
			if used.Valid {
				v := used.Float64
				s.used = &v
			}
			if resets.Valid {
				t := time.Unix(resets.Int64, 0).UTC()
				s.resetsAt = &t
			}
			w.samples = append(w.samples, s)
			return nil
		})
}

// Close writes what changed.
func (l *Limits) Close() error {
	return l.marker.Flush()
}
