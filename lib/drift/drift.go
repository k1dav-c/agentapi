package drift

import (
	"cmp"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/agentstate"
)

const (
	// maxEntries bounds the keys a Collector keeps.
	maxEntries = 64
	// maxKeyLength bounds a key, in bytes.
	maxKeyLength = 120
	// warnInterval is how often a key is logged at Warn at most.
	warnInterval = time.Hour
)

// id identifies an entry.
type id struct {
	kind                agentstate.DriftKind
	agent, version, key string
}

type entry struct {
	agentstate.DriftEntry
	warnedAt time.Time
}

// Collector keeps the drift of one server; see the package doc.
type Collector struct {
	clock   quartz.Clock
	changed chan struct{}

	mu      sync.Mutex
	entries map[id]*entry
}

// New returns a Collector that reads the time from clock (nil is the real
// clock).
func New(clock quartz.Clock) *Collector {
	if clock == nil {
		clock = quartz.NewReal()
	}
	return &Collector{clock: clock, changed: make(chan struct{}, 1), entries: map[id]*entry{}}
}

// Record counts n sightings of key, of kind, from the agent agent at
// version, and reports whether to log them at Warn: the first time this
// server sees the key, or warnInterval after it last did. A nil Collector
// keeps nothing and always says to warn.
func (c *Collector) Record(kind agentstate.DriftKind, agent, version, key string, n int) (warn bool) {
	if c == nil {
		return true
	}
	if n <= 0 {
		return false
	}
	key = shorten(key)
	k := id{kind: kind, agent: agent, version: version, key: key}
	// Without the monotonic reading, so an entry equals its JSON's.
	now := c.clock.Now().Round(0)
	c.mu.Lock()
	e, ok := c.entries[k]
	if !ok {
		if len(c.entries) >= maxEntries {
			c.forgetOldestLocked()
		}
		e = &entry{DriftEntry: agentstate.DriftEntry{Kind: kind, Agent: agent, Version: version, Key: key, FirstSeen: now}}
		c.entries[k] = e
	}
	e.Count += n
	e.LastSeen = now
	if !ok || now.Sub(e.warnedAt) >= warnInterval {
		e.warnedAt, warn = now, true
	}
	c.mu.Unlock()
	select {
	case c.changed <- struct{}{}:
	default:
	}
	return warn
}

// forgetOldestLocked forgets the entry seen longest ago. Caller holds c.mu.
func (c *Collector) forgetOldestLocked() {
	var oldest id
	var at time.Time
	first := true
	for k, e := range c.entries {
		if first || e.LastSeen.Before(at) {
			oldest, at, first = k, e.LastSeen, false
		}
	}
	delete(c.entries, oldest)
}

// Entries returns what the collector keeps, by agent, version, kind and
// key; nil when it keeps nothing.
func (c *Collector) Entries() []agentstate.DriftEntry {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	out := make([]agentstate.DriftEntry, 0, len(c.entries))
	for _, e := range c.entries {
		out = append(out, e.DriftEntry)
	}
	c.mu.Unlock()
	if len(out) == 0 {
		return nil
	}
	slices.SortFunc(out, func(a, b agentstate.DriftEntry) int {
		return cmp.Or(cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.Version, b.Version),
			cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Key, b.Key))
	})
	return out
}

// Changed receives after the entries changed; one signal stands for any
// number of changes. Nil for a nil Collector.
func (c *Collector) Changed() <-chan struct{} {
	if c == nil {
		return nil
	}
	return c.changed
}

// shorten cuts key to maxKeyLength bytes, on a rune boundary.
func shorten(key string) string {
	if len(key) <= maxKeyLength {
		return key
	}
	cut := maxKeyLength
	for cut > 0 && !utf8.RuneStart(key[cut]) {
		cut--
	}
	return key[:cut] + "…"
}
