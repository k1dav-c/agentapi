package insights

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// BucketBounds are the upper bounds of the duration buckets, in
// milliseconds; a last bucket holds the longer ones. The percentiles come
// from them (Percentile).
var BucketBounds = []int64{
	1_000, 5_000, 15_000, 30_000, 60_000, 2 * 60_000, 5 * 60_000, 15 * 60_000, 60 * 60_000, 4 * 60 * 60_000,
}

// Buckets is how many duration buckets a row has.
var Buckets = len(BucketBounds) + 1

// MaxRowCount bounds a row's count in a batch from an instance.
const MaxRowCount = 1_000_000

// Key is what a row counts: a day (UTC) and an event with its properties.
type Key struct {
	Day     string // YYYY-MM-DD, UTC
	Name    string
	Surface Surface
	Device  Device
	// Framed is "", "framed" or "standalone".
	Framed  string
	Agent   Agent
	Result  Result
	Variant string
	Error   ErrorCode
}

// Figures are a key's count, the sum of its durations and their buckets
// (nil without durations).
type Figures struct {
	Count   int64
	SumMS   int64
	Buckets []int64
}

// Row is a key and its figures: what an instance sends its hub
// (insights.batch) and what the hub keeps.
type Row struct {
	Day     string    `json:"day" pattern:"^[0-9]{4}-[0-9]{2}-[0-9]{2}$" doc:"The UTC day, YYYY-MM-DD."`
	Name    EventName `json:"name"`
	Surface Surface   `json:"surface"`
	Device  Device    `json:"device,omitempty"`
	Framed  string    `json:"framed,omitempty" enum:"framed,standalone" doc:"framed in the hub, standalone, or missing when unknown."`
	Agent   Agent     `json:"agent,omitempty"`
	Result  Result    `json:"result,omitempty"`
	Variant string    `json:"variant,omitempty"`
	Error   ErrorCode `json:"error,omitempty"`
	Count   int64     `json:"count" minimum:"1"`
	SumMS   int64     `json:"sum_ms,omitempty" minimum:"0" doc:"The durations' sum, in milliseconds."`
	Buckets []int64   `json:"buckets,omitempty" doc:"How many durations fell in each bucket (lib/insights.BucketBounds), when the event has one."`
}

// Batch is the data of insights.batch: an instance's rows since its last.
type Batch struct {
	Rows []Row `json:"rows" nullable:"false"`
}

// BatchAnswer is the hub's answer to insights.batch: whether it takes
// them. An instance whose hub doesn't drops what it records, and its
// pages stop sending.
type BatchAnswer struct {
	Enabled bool `json:"enabled"`
}

// Day is the UTC day of t, as a row has it.
func Day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// KeyOf is the key of e from surface on day.
func KeyOf(e Event, surface Surface, day string) Key {
	k := Key{Day: day, Name: string(e.Name), Surface: surface, Device: e.Device, Agent: e.Agent, Result: e.Result, Variant: e.Variant, Error: e.Error}
	if e.Framed != nil {
		k.Framed = framing(*e.Framed)
	}
	return k
}

func framing(framed bool) string {
	if framed {
		return "framed"
	}
	return "standalone"
}

// Key is the row's key.
func (r Row) Key() Key {
	return Key{Day: r.Day, Name: string(r.Name), Surface: r.Surface, Device: r.Device, Framed: r.Framed, Agent: r.Agent, Result: r.Result, Variant: r.Variant, Error: r.Error}
}

// RowOf is the row of k with f.
func RowOf(k Key, f Figures) Row {
	return Row{
		Day: k.Day, Name: EventName(k.Name), Surface: k.Surface, Device: k.Device, Framed: k.Framed, Agent: k.Agent,
		Result: k.Result, Variant: k.Variant, Error: k.Error, Count: f.Count, SumMS: f.SumMS, Buckets: slices.Clone(f.Buckets),
	}
}

// Figures are the row's figures.
func (r Row) Figures() Figures {
	return Figures{Count: r.Count, SumMS: r.SumMS, Buckets: slices.Clone(r.Buckets)}
}

// Validate checks a row as an event of the vocabulary from one of
// surfaces, with sane figures.
func (r Row) Validate(surfaces ...Surface) error {
	if !slices.Contains(surfaces, r.Surface) {
		return fmt.Errorf("%s: not taken from the %s", r.Name, r.Surface)
	}
	if _, err := time.Parse(time.DateOnly, r.Day); err != nil {
		return fmt.Errorf("%s: bad day %q", r.Name, r.Day)
	}
	if r.Framed != "" && r.Framed != "framed" && r.Framed != "standalone" {
		return fmt.Errorf("%s: bad framed %q", r.Name, r.Framed)
	}
	e := Event{Name: r.Name, Device: r.Device, Agent: r.Agent, Result: r.Result, Variant: r.Variant, Error: r.Error}
	if r.SumMS != 0 || len(r.Buckets) > 0 {
		zero := int64(0)
		e.DurationMS = &zero
	}
	if err := e.Validate(r.Surface); err != nil {
		return err
	}
	if r.Count < 1 || r.Count > MaxRowCount {
		return fmt.Errorf("%s: count out of range", r.Name)
	}
	if r.SumMS < 0 || r.SumMS/r.Count > MaxDuration.Milliseconds() {
		return fmt.Errorf("%s: sum_ms out of range", r.Name)
	}
	if len(r.Buckets) > 0 {
		if len(r.Buckets) != Buckets {
			return fmt.Errorf("%s: %d buckets, not %d", r.Name, len(r.Buckets), Buckets)
		}
		var total int64
		for _, n := range r.Buckets {
			if n < 0 {
				return fmt.Errorf("%s: a negative bucket", r.Name)
			}
			total += n
		}
		if total != r.Count {
			return fmt.Errorf("%s: the buckets hold %d, not the count %d", r.Name, total, r.Count)
		}
	}
	return nil
}

// ValidateRows checks rows, at most max of them.
func ValidateRows(rows []Row, maxRows int, surfaces ...Surface) error {
	if len(rows) > maxRows {
		return fmt.Errorf("at most %d rows at once", maxRows)
	}
	var errs []error
	for i, r := range rows {
		if err := r.Validate(surfaces...); err != nil {
			errs = append(errs, fmt.Errorf("row %d: %w", i, err))
		}
	}
	return errors.Join(errs...)
}

// bucketOf is the bucket of a duration.
func bucketOf(ms int64) int {
	i, _ := slices.BinarySearch(BucketBounds, ms)
	return i
}

// Add counts one event of k, with its duration when it has one.
func (f *Figures) Add(durationMS *int64) {
	f.Count++
	if durationMS == nil {
		return
	}
	if f.Buckets == nil {
		f.Buckets = make([]int64, Buckets)
	}
	f.SumMS += *durationMS
	f.Buckets[bucketOf(*durationMS)]++
}

// Merge adds o's figures to f's.
func (f *Figures) Merge(o Figures) {
	f.Count += o.Count
	f.SumMS += o.SumMS
	if len(o.Buckets) == 0 {
		return
	}
	if f.Buckets == nil {
		f.Buckets = make([]int64, Buckets)
	}
	for i, n := range o.Buckets {
		if i < len(f.Buckets) {
			f.Buckets[i] += n
		}
	}
}

// Percentile is the p-th quantile (0 < p ≤ 1) of the durations buckets
// hold, in milliseconds: the bucket it falls in, interpolated linearly
// between its bounds (the last bucket gives its lower bound). 0 without
// any.
func Percentile(buckets []int64, p float64) int64 {
	var total int64
	for _, n := range buckets {
		total += n
	}
	if total == 0 {
		return 0
	}
	rank := p * float64(total)
	var below int64
	for i, n := range buckets {
		if n == 0 || float64(below+n) < rank {
			below += n
			continue
		}
		lower := int64(0)
		if i > 0 {
			lower = BucketBounds[i-1]
		}
		if i >= len(BucketBounds) {
			return lower
		}
		upper := BucketBounds[i]
		within := (rank - float64(below)) / float64(n)
		return lower + int64(within*float64(upper-lower))
	}
	return BucketBounds[len(BucketBounds)-1]
}

// Aggregator counts events by key, up to a number of keys: what an
// instance keeps between two batches. It is not safe for concurrent use.
type Aggregator struct {
	max  int
	rows map[Key]*Figures
	// Dropped counts the events past max keys.
	Dropped int
}

// NewAggregator returns an aggregator of at most maxKeys keys.
func NewAggregator(maxKeys int) *Aggregator {
	return &Aggregator{max: maxKeys, rows: map[Key]*Figures{}}
}

// Add counts e from surface on day.
func (a *Aggregator) Add(e Event, surface Surface, day string) {
	k := KeyOf(e, surface, day)
	f := a.rows[k]
	if f == nil {
		if len(a.rows) >= a.max {
			a.Dropped++
			return
		}
		f = &Figures{}
		a.rows[k] = f
	}
	f.Add(e.DurationMS)
}

// Merge adds rows (a batch that wasn't delivered) back.
func (a *Aggregator) Merge(rows []Row) {
	for _, r := range rows {
		k := r.Key()
		f := a.rows[k]
		if f == nil {
			if len(a.rows) >= a.max {
				a.Dropped += int(r.Count)
				continue
			}
			f = &Figures{}
			a.rows[k] = f
		}
		f.Merge(r.Figures())
	}
}

// Len is how many keys it holds.
func (a *Aggregator) Len() int { return len(a.rows) }

// Drain returns the rows, in order, and forgets them.
func (a *Aggregator) Drain() []Row {
	rows := make([]Row, 0, len(a.rows))
	for k, f := range a.rows {
		rows = append(rows, RowOf(k, *f))
	}
	clear(a.rows)
	SortRows(rows)
	return rows
}

// SortRows sorts rows by day, then name and properties.
func SortRows(rows []Row) {
	slices.SortFunc(rows, func(x, y Row) int { return CompareKeys(x.Key(), y.Key()) })
}

// CompareKeys orders keys by day, name and properties.
func CompareKeys(x, y Key) int {
	return cmp.Or(
		strings.Compare(x.Day, y.Day), strings.Compare(x.Name, y.Name), strings.Compare(string(x.Surface), string(y.Surface)),
		strings.Compare(string(x.Device), string(y.Device)), strings.Compare(x.Framed, y.Framed), strings.Compare(string(x.Agent), string(y.Agent)),
		strings.Compare(string(x.Result), string(y.Result)), strings.Compare(x.Variant, y.Variant), strings.Compare(string(x.Error), string(y.Error)),
	)
}
