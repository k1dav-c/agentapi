package writeretry_test

import (
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"

	"github.com/coder/agentapi/lib/writeretry"
)

func TestBackoffDoublesUpToMax(t *testing.T) {
	b := writeretry.Backoff{Base: 50 * time.Millisecond, Max: 30 * time.Second}
	assert.Equal(t, 50*time.Millisecond, b.Delay(1))
	assert.Equal(t, 100*time.Millisecond, b.Delay(2))
	assert.Equal(t, 400*time.Millisecond, b.Delay(4))
	assert.Equal(t, 30*time.Second, b.Delay(11))
	assert.Equal(t, 30*time.Second, b.Delay(1<<30), "no overflow")
	fixed := writeretry.Backoff{Base: time.Second, Max: time.Second}
	assert.Equal(t, time.Second, fixed.Delay(1))
	assert.Equal(t, time.Second, fixed.Delay(7))
}

func TestStateReportsOnceAndRecovers(t *testing.T) {
	clock := quartz.NewMock(t)
	s := writeretry.New(writeretry.Backoff{Base: time.Second, Max: 4 * time.Second}, 3, clock)
	assert.False(t, s.Failing())
	assert.Zero(t, s.Wait())
	assert.False(t, s.Succeeded().Recovered())

	var reports int
	for range 5 {
		_, report := s.Failed()
		if report {
			reports++
			assert.Equal(t, 3, s.Failures(), "reported on the attempt that makes reportAfter")
		}
	}
	assert.Equal(t, 1, reports)
	assert.True(t, s.Failing())
	assert.Equal(t, 4*time.Second, s.Wait())
	assert.Equal(t, clock.Now().Add(4*time.Second), s.Next())
	clock.Advance(3 * time.Second)
	assert.Equal(t, time.Second, s.Wait())
	clock.Advance(2 * time.Second)
	assert.Zero(t, s.Wait())

	r := s.Succeeded()
	assert.Equal(t, writeretry.Recovery{Failures: 5, Reported: true}, r)
	assert.True(t, r.Recovered())
	assert.False(t, s.Failing())
	assert.True(t, s.Next().IsZero())

	// A new run reports again.
	delay, report := s.Failed()
	assert.Equal(t, time.Second, delay)
	assert.False(t, report)
}

func TestStateMarkReported(t *testing.T) {
	s := writeretry.New(writeretry.Backoff{Base: time.Second, Max: time.Second}, 1, quartz.NewMock(t))
	s.MarkReported()
	_, report := s.Failed()
	assert.False(t, report)
	assert.True(t, s.Succeeded().Reported)
}
