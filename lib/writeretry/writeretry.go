// Package writeretry keeps the state of a write that keeps failing: how
// many attempts in a row failed, when the next one is due, and whether the
// failure was reported. The writers that keep what they couldn't write and
// try it again later (lib/statedb, lib/hubdb, lib/jsonstate) share it, so
// they count, back off and report one way; each logs in its own words.
//
// A State is not safe for concurrent use: its writer holds its own lock.
package writeretry

import (
	"time"

	"github.com/coder/quartz"
)

// Backoff is how long the next attempt waits after failed ones: Base after
// the first failure, twice as long after each next one, up to Max. Base ==
// Max is a fixed delay.
type Backoff struct {
	Base, Max time.Duration
}

// Delay returns the wait after failures failed attempts in a row (1 or
// more).
func (b Backoff) Delay(failures int) time.Duration {
	d := b.Base
	for i := 1; i < failures && d < b.Max; i++ {
		d *= 2
	}
	return min(d, b.Max)
}

// State is a writer's run of failed attempts.
type State struct {
	backoff     Backoff
	reportAfter int
	clock       quartz.Clock

	failures int
	next     time.Time
	reported bool
}

// New returns the state of a writer whose attempts wait as backoff says
// after failures, and that reports a failure once reportAfter attempts in
// a row failed (1: the first). A nil clock is the real one.
func New(backoff Backoff, reportAfter int, clock quartz.Clock) *State {
	if clock == nil {
		clock = quartz.NewReal()
	}
	return &State{backoff: backoff, reportAfter: max(reportAfter, 1), clock: clock}
}

// Failed notes a failed attempt. It returns how long the next one waits,
// and report, set once per run of failures: on the attempt that makes
// reportAfter in a row.
func (s *State) Failed() (delay time.Duration, report bool) {
	s.failures++
	delay = s.backoff.Delay(s.failures)
	s.next = s.clock.Now().Add(delay)
	if s.failures >= s.reportAfter && !s.reported {
		s.reported = true
		report = true
	}
	return delay, report
}

// MarkReported notes that the writer reported this run of failures itself
// (for something worse than the failures, say), so Failed doesn't.
func (s *State) MarkReported() { s.reported = true }

// Recovery is what Succeeded found of the run of failures it ended.
type Recovery struct {
	// Failures is how many attempts in a row failed before; 0 when none.
	Failures int
	// Reported is set when the failure was reported.
	Reported bool
}

// Recovered reports whether attempts had failed before.
func (r Recovery) Recovered() bool { return r.Failures > 0 }

// Succeeded notes an attempt that went through, which ends a run of
// failures, and returns what it ended.
func (s *State) Succeeded() Recovery {
	r := Recovery{Failures: s.failures, Reported: s.reported}
	s.failures = 0
	s.reported = false
	s.next = time.Time{}
	return r
}

// Failing reports whether the last attempt failed.
func (s *State) Failing() bool { return s.failures > 0 }

// Failures returns how many attempts in a row failed.
func (s *State) Failures() int { return s.failures }

// Next returns when the next attempt is due after failed ones; zero when
// the last one went through.
func (s *State) Next() time.Time { return s.next }

// Wait returns how long until the next attempt is due; 0 when it is, or
// when the last attempt went through.
func (s *State) Wait() time.Duration {
	if s.next.IsZero() {
		return 0
	}
	return max(0, s.clock.Until(s.next))
}
