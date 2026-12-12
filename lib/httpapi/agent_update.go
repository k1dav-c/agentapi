package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/instanceapi"
)

const (
	// agentVersionTimeout bounds a run of the agent CLI's --version.
	agentVersionTimeout = 10 * time.Second
	// agentUpdatePollInterval is how often an update that waits for the
	// agent checks it again without a status change.
	agentUpdatePollInterval = time.Second
)

// AgentCLIConfig is how the server tells the version of the agent's CLI
// and updates it (agent_cli, POST /agent/update).
type AgentCLIConfig struct {
	// Version returns the version of the agent's CLI, "" when it can't
	// tell; nil when there is nothing to ask.
	Version func(ctx context.Context) string
	// Update runs the CLI's update command, under the lock the AgentAPIs
	// that run the CLI take in turn; the error of a failed one ends with
	// the end of its output. Nil when the agent isn't updatable: it has no
	// update command, or the program is a wrapper.
	Update func(ctx context.Context) error
}

// AgentUpdateRequestBody is the body of POST /agent/update.
type AgentUpdateRequestBody struct {
	When instanceapi.AgentUpdateWhen `json:"when,omitempty" doc:"When the agent restarts into the updated CLI. idle (the default): once no turn runs and no request (approval, question, plan) is open; queued messages stay queued and go out after the restart. now: at once, interrupting the agent."`
}

// AgentUpdateRequest asks to update the agent's CLI; the body is optional.
type AgentUpdateRequest struct {
	Body *AgentUpdateRequestBody
}

// AgentCLIResponse is the agent's CLI, as POST and DELETE /agent/update
// answer.
type AgentCLIResponse struct {
	Status int
	Body   instanceapi.AgentCLI
}

// agentCLI follows the agent's CLI: its version, and an update of it
// through the API, which runs the CLI's update command, waits for the
// agent to be idle (unless asked to restart now) and restarts the agent on
// its session. Every change is a status update and changes the summary.
type agentCLI struct {
	config  AgentCLIConfig
	logger  *slog.Logger
	emitter *convstate.EventEmitter

	// readMu has one --version run at a time, so the last to run says
	// last what it read.
	readMu sync.Mutex

	// holding is set while an update waits for the agent: queued messages
	// stay queued, for the restarted agent.
	holding atomic.Bool

	// mu guards status and run. It is taken after the server's mu and
	// before the emitter's lock, which publishing the status takes.
	mu     sync.Mutex
	status instanceapi.AgentCLI
	// run is the update under way, nil when there is none.
	run *agentUpdateRun
}

// agentUpdateRun is one update of the agent's CLI, from the request that
// starts it until it is done, fails or is cancelled.
type agentUpdateRun struct {
	ctx    context.Context
	cancel context.CancelFunc
	// now, once closed, has it restart without waiting for the agent.
	now     chan struct{}
	nowOnce sync.Once
}

func (r *agentUpdateRun) restartNow() { r.nowOnce.Do(func() { close(r.now) }) }

func (r *agentUpdateRun) isNow() bool {
	select {
	case <-r.now:
		return true
	default:
		return false
	}
}

// newAgentCLI returns what follows the agent's CLI, which reports it in
// the status from now on.
func newAgentCLI(config AgentCLIConfig, logger *slog.Logger, emitter *convstate.EventEmitter) *agentCLI {
	a := &agentCLI{config: config, logger: logger, emitter: emitter}
	a.status.Updatable = config.Update != nil
	emitter.SetAgentCLI(a.status)
	return a
}

// publishLocked puts the status in the status updates and the summary.
// Caller holds a.mu.
func (a *agentCLI) publishLocked() {
	a.holding.Store(a.status.Update != nil && a.status.Update.State == instanceapi.AgentUpdateStateWaiting)
	a.emitter.SetAgentCLI(a.status)
}

// holdsQueue reports whether queued messages wait for the restarted agent.
func (a *agentCLI) holdsQueue() bool {
	return a != nil && a.holding.Load()
}

// readVersion runs the CLI's --version and records what it says, which it
// returns: "" when it can't tell.
func (a *agentCLI) readVersion(ctx context.Context) string {
	if a.config.Version == nil {
		return ""
	}
	a.readMu.Lock()
	defer a.readMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, agentVersionTimeout)
	defer cancel()
	version := a.config.Version(ctx)
	if ctx.Err() != nil && version == "" {
		// Cut short: what it said before stands.
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.status.Version
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.status.Version != version {
		a.status.Version = version
		a.publishLocked()
	}
	return version
}

// responseLocked answers with the status. Caller holds a.mu.
func (a *agentCLI) responseLocked(status int) *AgentCLIResponse {
	return &AgentCLIResponse{Status: status, Body: *a.status.Clone()}
}

// advance moves run on to state. It reports false, changing nothing, once
// run is no longer the update under way: DELETE /agent/update cancelled
// it.
func (a *agentCLI) advance(run *agentUpdateRun, state instanceapi.AgentUpdateState, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.run != run {
		return false
	}
	a.status.Update.State, a.status.Update.At = state, now
	a.publishLocked()
	return true
}

// end ends run: done with the version it installed, or failed with err.
func (a *agentCLI) end(run *agentUpdateRun, to string, err error, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.run != run {
		return
	}
	a.run = nil
	run.cancel()
	update := a.status.Update
	update.At = now
	if err != nil {
		a.logger.Error("The update of the agent's CLI failed", "error", err)
		update.State, update.Error = instanceapi.AgentUpdateStateFailed, err.Error()
	} else {
		update.State, update.To = instanceapi.AgentUpdateStateDone, to
		a.logger.Info("Updated the agent's CLI", "from", update.From, "to", to)
	}
	a.publishLocked()
}

// errAgentNotUpdatable answers an update of an agent whose CLI AgentAPI
// can't update.
var errAgentNotUpdatable = errors.New("AgentAPI can't update this agent's CLI: the agent has no update command (Antigravity CLI updates itself), or AgentAPI runs a wrapper or a test double rather than the CLI itself")

// postAgentUpdate handles POST /agent/update.
func (s *Server) postAgentUpdate(_ context.Context, input *AgentUpdateRequest) (*AgentCLIResponse, error) {
	a := s.agentCLI
	if !s.updater.config.Allowed {
		return nil, huma.Error403Forbidden(errUpdatesOff.Error())
	}
	when := instanceapi.AgentUpdateWhenIdle
	if input.Body != nil && input.Body.When != "" {
		when = input.Body.When
	}
	if s.shutdownCtx.Err() != nil {
		return nil, huma.Error409Conflict(errStopping.Error())
	}
	if a.config.Update == nil {
		return nil, huma.Error409Conflict(errAgentNotUpdatable.Error())
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if run := a.run; run != nil {
		// One update at a time; "now" hurries one that waits.
		if when == instanceapi.AgentUpdateWhenNow && a.status.Update.State == instanceapi.AgentUpdateStateWaiting {
			if !run.isNow() {
				a.logger.Info("The update of the agent's CLI restarts the agent without waiting, as asked")
				a.status.Update.When = when
				a.publishLocked()
				run.restartNow()
			}
			return a.responseLocked(http.StatusAccepted), nil
		}
		return nil, huma.Error409Conflict(fmt.Sprintf("an update of the agent's CLI is under way (%s)", a.status.Update.State))
	}
	runCtx, cancel := context.WithCancel(s.shutdownCtx)
	run := &agentUpdateRun{ctx: runCtx, cancel: cancel, now: make(chan struct{})}
	if when == instanceapi.AgentUpdateWhenNow {
		run.restartNow()
	}
	a.run = run
	a.status.Update = &instanceapi.AgentCLIUpdate{
		State: instanceapi.AgentUpdateStateUpdating, When: when,
		From: a.status.Version, At: s.clock.Now(),
	}
	a.publishLocked()
	a.logger.Info("Updating the agent's CLI", "when", when, "version", a.status.Version)
	go s.runAgentUpdate(run, a.status.Version)
	return a.responseLocked(http.StatusAccepted), nil
}

// runAgentUpdate runs the update run of the CLI at version from: the
// update command, the version it installed, the wait for the agent and
// the restart.
func (s *Server) runAgentUpdate(run *agentUpdateRun, from string) {
	a := s.agentCLI
	if err := a.config.Update(run.ctx); err != nil {
		if run.ctx.Err() != nil {
			err = errStopping
		}
		a.end(run, "", err, s.clock.Now())
		return
	}
	// Any agent launched from now on, by whichever replacement, runs the
	// new CLI.
	launches := s.sup.Launches()
	to := a.readVersion(run.ctx)
	a.mu.Lock()
	if a.run == run {
		a.status.Update.To = to
	}
	a.mu.Unlock()
	if from != "" && to == from {
		a.logger.Info("The agent's CLI is up to date", "version", to)
		a.end(run, to, nil, s.clock.Now())
		return
	}
	switch err := s.awaitAgentUpdateRestart(run, launches); {
	case errors.Is(err, errAgentReplaced):
		a.logger.Info("The agent restarted into the updated CLI meanwhile", "version", to)
	case err != nil:
		a.end(run, "", err, s.clock.Now())
		return
	}
	// The new agent runs the version on disk now.
	a.end(run, a.readVersion(run.ctx), nil, s.clock.Now())
}

// errAgentReplaced: an agent was launched after the update (a restart, a
// resumed session, a switch of providers, the conversation's own start of
// an agent that exited or recovery), so it runs the new CLI.
var errAgentReplaced = errors.New("the agent was replaced")

// awaitAgentUpdateRestart restarts the agent of run on its session once it
// is idle, or at once if run restarts now; meanwhile the state says it
// waits. It returns errAgentReplaced once an agent was launched since
// launches (Supervisor.Launches) and no replacement is under way, and an
// error when run was cancelled, the server stops or the restart failed.
func (s *Server) awaitAgentUpdateRestart(run *agentUpdateRun, launches uint64) error {
	// Subscribed first, so no change goes unseen.
	statusChanges := func(t convstate.EventType) bool { return t == convstate.EventTypeStatusChange }
	id, changes, _ := s.emitter.SubscribeTo(statusChanges, 0, "")
	defer func() { s.emitter.Unsubscribe(id) }()
	// Also now and then: the end of another restart, which the agent
	// waits for, may change no status.
	ticker := s.clock.NewTicker(agentUpdatePollInterval, "agentUpdate", "wait")
	defer ticker.Stop()
	waiting := false
	now := run.now
	for {
		done, err := s.restartForAgentUpdate(run, launches)
		switch {
		case done:
			return err
		case !waiting:
			if !s.agentCLI.advance(run, instanceapi.AgentUpdateStateWaiting, s.clock.Now()) {
				return errAgentUpdateCancelled
			}
			s.logger.Info("Waiting for the agent to be idle to restart it into the updated CLI")
			waiting = true
		}
		select {
		case <-run.ctx.Done():
			if s.shutdownCtx.Err() != nil {
				return errStopping
			}
			return errAgentUpdateCancelled
		case <-now:
			// Once: it stays closed.
			now = nil
		case <-ticker.C:
		case _, ok := <-changes:
			if !ok {
				// The emitter drops a subscription that falls behind.
				id, changes, _ = s.emitter.SubscribeTo(statusChanges, 0, "")
			}
		}
	}
}

// errAgentUpdateCancelled: DELETE /agent/update cancelled the update.
var errAgentUpdateCancelled = errors.New("the update was cancelled")

// restartForAgentUpdate restarts the agent of run on its session once the
// agent is idle, or at once if run restarts now: the state says
// restarting, and messages wait in the queue meanwhile
// (runReplacementLocked). It reports whether it is done, with the error it
// ended with: the restart's, errAgentReplaced, errAgentUpdateCancelled or
// errStopping.
func (s *Server) restartForAgentUpdate(run *agentUpdateRun, launches uint64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shutdownCtx.Err() != nil {
		return true, errStopping
	}
	switch {
	case s.sup.Replacing():
		// Whoever replaces the agent now launches the new CLI: the
		// update waits for it rather than restarting the agent again.
		return false, nil
	case s.sup.Launches() != launches:
		return true, errAgentReplaced
	}
	switch err := s.restartRefusedLocked(); {
	case errors.Is(err, errStopping):
		return true, err
	case err != nil:
		return false, nil
	}
	if !run.isNow() && s.native.Busy() {
		return false, nil
	}
	if !s.agentCLI.advance(run, instanceapi.AgentUpdateStateRestarting, s.clock.Now()) {
		return true, errAgentUpdateCancelled
	}
	s.logger.Info("Restarting the agent on its session into the updated CLI")
	replacement, err := s.native.BeginRelaunch()
	if err != nil {
		// The supervisor's refusal: AgentAPI stops, or another
		// replacement began first, which the next check waits for.
		if err = refusal(err); errors.Is(err, errStopping) {
			return true, err
		}
		s.agentCLI.advance(run, instanceapi.AgentUpdateStateWaiting, s.clock.Now())
		return false, nil
	}
	// The update ran already: not the restart's own (beginRestart).
	if err := s.runReplacementLocked(replacement, nil, nil); err != nil {
		if errors.Is(err, errStopping) {
			return true, err
		}
		return true, fmt.Errorf("the agent failed to restart: %w", err)
	}
	return true, nil
}

// deleteAgentUpdate handles DELETE /agent/update.
func (s *Server) deleteAgentUpdate(_ context.Context, _ *struct{}) (*AgentCLIResponse, error) {
	a := s.agentCLI
	if !s.updater.config.Allowed {
		return nil, huma.Error403Forbidden(errUpdatesOff.Error())
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.run == nil || a.status.Update.State != instanceapi.AgentUpdateStateWaiting {
		state := "none is under way"
		if a.run != nil {
			state = fmt.Sprintf("it is %s", a.status.Update.State)
		}
		return nil, huma.Error409Conflict(fmt.Sprintf("only an update of the agent's CLI that waits for the agent can be cancelled; %s", state))
	}
	run := a.run
	a.run = nil
	run.cancel()
	update := a.status.Update
	update.State, update.At = instanceapi.AgentUpdateStateFailed, s.clock.Now()
	update.Error = "cancelled: the updated CLI stays installed, and the agent starts it when it restarts"
	a.publishLocked()
	a.logger.Info("Cancelled the update of the agent's CLI", "to", update.To)
	return a.responseLocked(http.StatusOK), nil
}

func (s *Server) registerAgentUpdateRoutes() {
	huma.Post(s.api, "/agent/update", s.postAgentUpdate, func(o *huma.Operation) {
		o.Summary = "Update the agent's CLI"
		o.Description = "Runs the agent CLI's own update command (Claude Code: `claude update`, Codex: " +
			"`codex update`, Pi: `pi update --self`, Antigravity CLI: `agy update`), under a lock the AgentAPIs that run the CLI take in turn, " +
			"then restarts the agent on its session into the new version: once it is idle (`when`: `idle`, " +
			"the default: no turn runs and no request is open; queued messages wait for the restarted agent) " +
			"or at once (`now`, interrupting it). A CLI whose version didn't change isn't restarted; an update " +
			"command that fails leaves the agent running, and the state failed with the end of its output. " +
			"Returns 202 with `agent_cli`, which GET /status, status_change and the summary follow. 403 unless " +
			"AgentAPI runs with --allow-update; 409 when the agent's CLI isn't updatable (`agent_cli.updatable`) " +
			"or an update of it is under way (its state says how far; `now` hurries one that waits, with 202), " +
			"or AgentAPI stops."
		o.DefaultStatus = http.StatusAccepted
		o.Errors = []int{403, 409}
	})
	huma.Delete(s.api, "/agent/update", s.deleteAgentUpdate, func(o *huma.Operation) {
		o.Summary = "Cancel an update of the agent's CLI"
		o.Description = "Cancels the update of the agent's CLI that waits for the agent to be idle: the state is " +
			"failed, saying it was cancelled. The updated CLI stays installed, and the agent starts it when it " +
			"restarts. 409 when no update waits (one that runs the update command or restarts the agent can't " +
			"be cancelled); 403 unless AgentAPI runs with --allow-update."
		o.Errors = []int{403, 409}
	})
}
