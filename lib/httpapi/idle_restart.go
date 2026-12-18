package httpapi

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/convstate"
)

// idleRestartPollInterval is how often a run that waits for the agent
// checks it again when nothing woke it: a check can turn on something that
// sends no event (an answered request no status follows).
const idleRestartPollInterval = time.Second

// errRunCancelled: DELETE cancelled the run, which no longer is the one
// under way.
var errRunCancelled = errors.New("the update was cancelled")

// idleRun is one run of an update that restarts something once the agent
// is idle, unless asked to restart now: an update of AgentAPI (POST
// /update, which restarts AgentAPI) or of the agent's CLI (POST
// /agent/update, which restarts the agent). It lasts from the request that
// starts it until it is done, fails or is cancelled (DELETE, which cancels
// ctx). Both wait the same way (idleWaiter).
type idleRun struct {
	ctx    context.Context
	cancel context.CancelFunc
	// now, once closed, has it restart without waiting for the agent.
	now     chan struct{}
	nowOnce sync.Once
}

// newIdleRun returns a run that ends with parent, the server's lifetime,
// and restarts without waiting if now is set.
func newIdleRun(parent context.Context, now bool) *idleRun {
	ctx, cancel := context.WithCancel(parent)
	r := &idleRun{ctx: ctx, cancel: cancel, now: make(chan struct{})}
	if now {
		r.restartNow()
	}
	return r
}

func (r *idleRun) restartNow() { r.nowOnce.Do(func() { close(r.now) }) }

func (r *idleRun) isNow() bool {
	select {
	case <-r.now:
		return true
	default:
		return false
	}
}

// idleWaiter is what a run that waits for the agent to be idle watches:
// the status changes (emitter), the changes of a replacement of the agent
// (changes, native.Supervisor.Changes), a poll on clock, and the server's
// stop (stopping, which ends when it stops).
type idleWaiter struct {
	emitter  *convstate.EventEmitter
	changes  func() <-chan struct{}
	clock    quartz.Clock
	stopping context.Context
}

// await waits until try, which restarts once it can, says it is done,
// and returns try's error. The first time try isn't done, waiting is
// called, to say that run waits; it returns false once run is no longer
// the one under way. try is tried again at every status change, every
// change of a replacement of the agent (which may end without a status
// change), when run is asked to restart now, and every
// idleRestartPollInterval. It returns errRunCancelled when run was
// cancelled, errStopping when the server stops.
func (w *idleWaiter) await(run *idleRun, waiting func() bool, try func() (bool, error)) error {
	// Subscribed first, so no change goes unseen.
	statusChanges := func(t convstate.EventType) bool { return t == convstate.EventTypeStatusChange }
	id, changes, _ := w.emitter.SubscribeTo(statusChanges, 0, "")
	defer func() { w.emitter.Unsubscribe(id) }()
	ticker := w.clock.NewTicker(idleRestartPollInterval, "idleRestart", "wait")
	defer ticker.Stop()
	waited := false
	now := run.now
	for {
		// Taken before the check, as the subscription.
		replaced := w.changes()
		done, err := try()
		switch {
		case done:
			return err
		case !waited:
			if !waiting() {
				return errRunCancelled
			}
			waited = true
		}
		select {
		case <-run.ctx.Done():
			if w.stopping.Err() != nil {
				return errStopping
			}
			return errRunCancelled
		case <-now:
			// Once: it stays closed.
			now = nil
		case <-replaced:
		case <-ticker.C:
		case _, ok := <-changes:
			if !ok {
				// The emitter drops a subscription that falls behind.
				id, changes, _ = w.emitter.SubscribeTo(statusChanges, 0, "")
			}
		}
	}
}
