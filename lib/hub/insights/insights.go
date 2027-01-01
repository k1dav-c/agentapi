package insights

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/insights"
)

const (
	// Keep is how long the hub keeps a day's rows.
	Keep = 90 * 24 * time.Hour
	// MaxBatchRows bounds the rows of an instance's batch.
	MaxBatchRows = 5000
	// maxRows bounds the rows kept: the vocabulary's events by their
	// properties, a day each.
	maxRows = 200_000
	// persistDelay is how long the insights gather changes before they are
	// written.
	persistDelay = 2 * time.Second
	// enabledKey is the meta row that says the insights are off ("0").
	enabledKey = "insights_enabled"
)

// Insights is the hub's record of what its pages and instances recorded:
// counts by day, event and properties.
type Insights struct {
	mu      sync.Mutex
	rows    map[insights.Key]*insights.Figures
	dirty   map[insights.Key]struct{}
	enabled bool
	// enabledDirty has the switch written; pruneBefore the days before it
	// deleted, at the next write.
	enabledDirty bool
	pruneBefore  string
	marker       *hubdb.Marker
	notify       func()
}

// New returns the insights the database keeps (nil keeps them in memory
// only), as of now.
func New(db *hubdb.DB, now time.Time) (*Insights, error) {
	in := &Insights{rows: map[insights.Key]*insights.Figures{}, dirty: map[insights.Key]struct{}{}, enabled: true}
	if db == nil {
		return in, nil
	}
	value, err := hubdb.GetMeta(db.SQL(), enabledKey)
	if err != nil {
		return nil, fmt.Errorf("the hub's database %s: read the insights' switch: %w", db.Path(), err)
	}
	in.enabled = value != "0"
	if err := hubdb.Each(db.SQL(), "SELECT day, name, surface, device, framed, agent, result, variant, error, count, sum_ms, buckets FROM insights_days",
		func(scan func(...any) error) error {
			var k insights.Key
			var surface, device, agent, result, code, buckets string
			var f insights.Figures
			if err := scan(&k.Day, &k.Name, &surface, &device, &k.Framed, &agent, &result, &k.Variant, &code, &f.Count, &f.SumMS, &buckets); err != nil {
				return err
			}
			if !insights.Known(k.Name) {
				// An event an earlier release recorded, of a feature that is
				// gone: its rows go with their day (Maintain).
				return nil
			}
			k.Surface, k.Device, k.Agent, k.Result, k.Error = insights.Surface(surface), insights.Device(device), insights.Agent(agent), insights.Result(result), insights.ErrorCode(code)
			f.Buckets = parseBuckets(buckets)
			in.rows[k] = &f
			return nil
		}); err != nil {
		return nil, fmt.Errorf("the hub's database %s: read the insights: %w", db.Path(), err)
	}
	in.marker = db.Register("the insights", in, persistDelay)
	in.Maintain(now)
	return in, nil
}

// Notify has the insights call f after they changed, under their lock: f
// must not block or call into them. Set it before they are used.
func (in *Insights) Notify(f func()) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.notify = f
}

func (in *Insights) changedLocked() {
	in.marker.Mark()
	if in.notify != nil {
		in.notify()
	}
}

// Enabled reports whether the hub takes insights.
func (in *Insights) Enabled() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.enabled
}

// SetEnabled turns the insights on or off. Off, the hub takes nothing new;
// what it kept stays until it is 90 days old.
func (in *Insights) SetEnabled(enabled bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.enabled == enabled {
		return
	}
	in.enabled = enabled
	in.enabledDirty = true
	in.changedLocked()
}

// inRange reports whether day is one the hub keeps as of now: not older
// than Keep, nor after tomorrow (clocks differ).
func inRange(day string, now time.Time) bool {
	return day >= insights.Day(now.Add(-Keep)) && day <= insights.Day(now.Add(24*time.Hour))
}

// Ingest takes an instance's batch, checked already, at now, and reports
// whether the insights are on: off, it takes nothing.
func (in *Insights) Ingest(rows []insights.Row, now time.Time) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	if !in.enabled {
		return false
	}
	changed := false
	for _, r := range rows {
		if !inRange(r.Day, now) {
			continue
		}
		if in.addLocked(r.Key(), r.Figures()) {
			changed = true
		}
	}
	if changed {
		in.changedLocked()
	}
	return true
}

// Record takes the events the hub's page sent, checked already, at now,
// and reports whether the insights are on.
func (in *Insights) Record(events []insights.Event, now time.Time) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	if !in.enabled {
		return false
	}
	day := insights.Day(now)
	changed := false
	for _, e := range events {
		var f insights.Figures
		f.Add(e.DurationMS)
		if in.addLocked(insights.KeyOf(e, insights.SurfaceHub, day), f) {
			changed = true
		}
	}
	if changed {
		in.changedLocked()
	}
	return true
}

// addLocked adds f to k's row; false when the hub keeps too many rows.
func (in *Insights) addLocked(k insights.Key, f insights.Figures) bool {
	row := in.rows[k]
	if row == nil {
		if len(in.rows) >= maxRows {
			return false
		}
		row = &insights.Figures{}
		in.rows[k] = row
	}
	row.Merge(f)
	in.dirty[k] = struct{}{}
	return true
}

// Maintain forgets the days older than Keep, as of now.
func (in *Insights) Maintain(now time.Time) {
	in.mu.Lock()
	defer in.mu.Unlock()
	oldest := insights.Day(now.Add(-Keep))
	pruned := false
	for k := range in.rows {
		if k.Day < oldest {
			delete(in.rows, k)
			delete(in.dirty, k)
			pruned = true
		}
	}
	if pruned {
		in.pruneBefore = max(in.pruneBefore, oldest)
		in.changedLocked()
	}
}

// Persist writes what changed, in tx (a hubdb.Part).
func (in *Insights) Persist(tx *sql.Tx) (func(bool), error) {
	in.mu.Lock()
	dirty, pruneBefore, enabledDirty, enabled := in.dirty, in.pruneBefore, in.enabledDirty, in.enabled
	in.dirty, in.pruneBefore, in.enabledDirty = map[insights.Key]struct{}{}, "", false
	rows := make(map[insights.Key]insights.Figures, len(dirty))
	for k := range dirty {
		if f, ok := in.rows[k]; ok {
			rows[k] = *f
		}
	}
	in.mu.Unlock()
	done := func(committed bool) {
		if committed {
			return
		}
		in.mu.Lock()
		defer in.mu.Unlock()
		maps.Copy(in.dirty, dirty)
		in.pruneBefore = max(in.pruneBefore, pruneBefore)
		in.enabledDirty = in.enabledDirty || enabledDirty
	}
	if enabledDirty {
		value := "1"
		if !enabled {
			value = "0"
		}
		if err := hubdb.PutMeta(tx, enabledKey, value); err != nil {
			return done, err
		}
	}
	if pruneBefore != "" {
		if _, err := tx.Exec("DELETE FROM insights_days WHERE day < ?", pruneBefore); err != nil {
			return done, err
		}
	}
	for k, f := range rows {
		if _, err := tx.Exec(`INSERT INTO insights_days (day, name, surface, device, framed, agent, result, variant, error, count, sum_ms, buckets)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (day, name, surface, device, framed, agent, result, variant, error) DO UPDATE SET count = excluded.count, sum_ms = excluded.sum_ms, buckets = excluded.buckets`,
			k.Day, k.Name, string(k.Surface), string(k.Device), k.Framed, string(k.Agent), string(k.Result), k.Variant, string(k.Error),
			f.Count, f.SumMS, formatBuckets(f.Buckets)); err != nil {
			return done, err
		}
	}
	return done, nil
}

// Close writes what changed.
func (in *Insights) Close() error {
	return in.marker.Flush()
}

// rowsSince is a copy of the rows of from and after.
func (in *Insights) rowsSince(from string) []insights.Row {
	in.mu.Lock()
	defer in.mu.Unlock()
	var rows []insights.Row
	for k, f := range in.rows {
		if k.Day >= from {
			rows = append(rows, insights.RowOf(k, *f))
		}
	}
	insights.SortRows(rows)
	return rows
}

// OfDay is a copy of the UTC day's rows.
func (in *Insights) OfDay(day string) []insights.Row {
	in.mu.Lock()
	defer in.mu.Unlock()
	var rows []insights.Row
	for k, f := range in.rows {
		if k.Day == day {
			rows = append(rows, insights.RowOf(k, *f))
		}
	}
	insights.SortRows(rows)
	return rows
}

func formatBuckets(buckets []int64) string {
	if len(buckets) == 0 {
		return ""
	}
	parts := make([]string, len(buckets))
	for i, n := range buckets {
		parts[i] = strconv.FormatInt(n, 10)
	}
	return strings.Join(parts, ",")
}

func parseBuckets(s string) []int64 {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	if len(parts) != insights.Buckets {
		return nil
	}
	buckets := make([]int64, len(parts))
	for i, p := range parts {
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil {
			return nil
		}
		buckets[i] = n
	}
	return buckets
}

// decodeStrict decodes data into v, refusing fields v doesn't have.
func decodeStrict(data []byte, v any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(v)
}

// DecodeBatch reads an instance's insights.batch data, refusing fields a
// row doesn't have, and checks its rows: only an instance's surfaces (the
// chat, and the instance's own).
func DecodeBatch(data []byte) ([]insights.Row, error) {
	var batch insights.Batch
	if err := decodeStrict(data, &batch); err != nil {
		return nil, err
	}
	if err := insights.ValidateRows(batch.Rows, MaxBatchRows, insights.SurfaceChat, insights.SurfaceInstance); err != nil {
		return nil, err
	}
	return batch.Rows, nil
}
