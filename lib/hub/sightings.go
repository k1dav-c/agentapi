package hub

import (
	"context"
	"sync"

	"github.com/coder/agentapi/lib/dispatch"
)

// sightings hands what the hub read of the instances to the dispatch
// (dispatch.Service.Saw) on a goroutine of their own: Saw may look up the
// addresses of a run's machine, which the watch of an instance, and the
// store's other subscribers, don't wait for. Of an instance read again
// before the dispatch took its last sighting, only the newest is kept: it
// lists the spend hours that may still change and the week's spans of
// work, all the older one did.
type sightings struct {
	mu      sync.Mutex
	pending map[string]dispatch.Sighting
	order   []string
	wake    chan struct{}
}

func newSightings() *sightings {
	return &sightings{pending: map[string]dispatch.Sighting{}, wake: make(chan struct{}, 1)}
}

// see is the store's subscriber: a change that read an instance's summary
// is a sighting.
func (q *sightings) see(c change) {
	if c.kind != changeInstance || c.readAt == "" {
		return
	}
	q.add(sighting(c.instance, c.readAt))
}

func (q *sightings) add(seen dispatch.Sighting) {
	q.mu.Lock()
	if _, ok := q.pending[seen.InstanceID]; !ok {
		q.order = append(q.order, seen.InstanceID)
	}
	q.pending[seen.InstanceID] = seen
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// next takes the oldest sighting waiting, if one is.
func (q *sightings) next() (dispatch.Sighting, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.order) == 0 {
		return dispatch.Sighting{}, false
	}
	id := q.order[0]
	q.order = q.order[1:]
	seen := q.pending[id]
	delete(q.pending, id)
	return seen, true
}

// run hands the sightings to saw until ctx ends.
func (q *sightings) run(ctx context.Context, saw func(context.Context, dispatch.Sighting)) {
	for {
		for {
			seen, ok := q.next()
			if !ok {
				break
			}
			saw(ctx, seen)
			if ctx.Err() != nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-q.wake:
		}
	}
}
