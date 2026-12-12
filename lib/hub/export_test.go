package hub

import (
	"errors"
	"log/slog"
	"time"

	"github.com/coder/quartz"
)

// Flush writes what the hub's files are behind on now, for a test that
// reads them, or starts another hub on them, while the hub runs.
func (h *Hub) Flush() error {
	return errors.Join(h.store.flush(), h.activity.flush(), h.deliveries.flush())
}

// flush writes what the file is behind on now.
func (s *store) flush() error {
	if s.persist == nil {
		return nil
	}
	return s.persist.Flush()
}

func (d *deliveries) flush() error {
	if d.persist == nil {
		return nil
	}
	return d.persist.Flush()
}

func (a *activity) flush() error {
	if a.persist == nil {
		return nil
	}
	return a.persist.Flush()
}

// trackedStore is a store with its activity following it, as New wires
// them, for the tests of the activity.
type trackedStore struct {
	*store
	activity *activity
}

func newTrackedStore(path string, logger *slog.Logger, clock quartz.Clock) (*trackedStore, error) {
	s, err := newStore(path, logger, clock)
	if err != nil {
		return nil, err
	}
	activityFile := ""
	if path != "" {
		activityFile = activityPath(path)
	}
	a := newActivity(activityFile, logger, clock.Now())
	a.follow(s)
	return &trackedStore{store: s, activity: a}, nil
}

func (s *trackedStore) activityDays(loc *time.Location, days int) activityBody {
	now, ongoing := s.ongoingWork()
	return s.activity.days(loc, days, now, ongoing)
}

func (s *trackedStore) close() error {
	return errors.Join(s.store.close(), s.activity.close())
}

func (s *trackedStore) flush() error {
	return errors.Join(s.store.flush(), s.activity.flush())
}
