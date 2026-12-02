package agentio

import (
	"time"

	"github.com/coder/quartz"
)

// InterruptDeadline is when an adapter stops waiting for the agent to end
// an interrupted turn and ends the turn itself: an agent may never confirm
// an interrupt. Only the adapter's loop uses it.
type InterruptDeadline struct {
	clock   quartz.Clock
	timeout time.Duration
	// since is when the wait began, zero while none runs.
	since time.Time
}

// NewInterruptDeadline returns a deadline timeout after the interrupt.
func NewInterruptDeadline(clock quartz.Clock, timeout time.Duration) InterruptDeadline {
	return InterruptDeadline{clock: clock, timeout: timeout}
}

// Start begins the wait for the interrupted turn to end, unless one runs.
func (d *InterruptDeadline) Start() {
	if d.since.IsZero() {
		d.since = d.clock.Now()
	}
}

// Stop ends the wait: the turn ended.
func (d *InterruptDeadline) Stop() {
	d.since = time.Time{}
}

// Next returns when the wait is over, or the zero time while none runs.
func (d *InterruptDeadline) Next() time.Time {
	if d.since.IsZero() {
		return time.Time{}
	}
	return d.since.Add(d.timeout)
}

// Due reports whether the wait is over: the adapter ends the turn.
func (d *InterruptDeadline) Due() bool {
	return !d.since.IsZero() && d.clock.Since(d.since) >= d.timeout
}

// Earliest returns the earliest of times that isn't zero, or the zero time.
func Earliest(times ...time.Time) time.Time {
	var first time.Time
	for _, t := range times {
		if !t.IsZero() && (first.IsZero() || t.Before(first)) {
			first = t
		}
	}
	return first
}
