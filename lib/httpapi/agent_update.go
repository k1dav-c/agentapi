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

	"github.com/coder/quartz"
	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/native"
)

// agentVersionTimeout bounds a run of the agent CLI's --version.
const agentVersionTimeout = 10 * time.Second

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

// relaunchHost is what an update of the agent's CLI needs of the
// conversation.
type relaunchHost interface {
	// launches counts the agents launched (native.Supervisor.Launches).
	launches() uint64
	// relaunchForAgentUpdate restarts the agent on its session, with the
	// conversation's lock held, once it is idle or at once when now
	// reports true, unless an agent was launched since launches. advance
	// moves the update on to a state first, and reports false once the
	// update was cancelled. It reports whether it is done, with the error
	// it ended with.
	relaunchForAgentUpdate(now func() bool, launches uint64, advance func(instanceapi.AgentUpdateState) bool) (bool, error)
}

// agentCLI follows the agent's CLI: its version, and an update of it
// through the API (POST and DELETE /agent/update), which runs the CLI's
// update command, waits for the agent to be idle (unless asked to restart
// now) and restarts the agent on its session. Every change is a status
// update and changes the summary. Its hold on the queue (registerHolds)
// keeps queued messages for the restarted agent.
type agentCLI struct {
	config  AgentCLIConfig
	logger  *slog.Logger
	emitter *convstate.EventEmitter
	clock   quartz.Clock
	host    relaunchHost
	idle    *idleWaiter
	// stopping ends when the server stops, and every update with it.
	stopping context.Context
	// allowed: updates through the API are on (--allow-update).
	allowed bool
	// updateOnRestart, if set, updates the agent's CLI before a restart
	// starts a new agent (NativeConfig.UpdateAgent).
	updateOnRestart func(context.Context)

	// holding is set while an update waits for the agent: queued messages
	// stay queued, for the restarted agent.
	holding atomic.Bool

	// mu guards status, run and the reads of the version. It is a
	// module's lock (see the lock order on Server.mu): publishing the
	// status takes the emitter's.
	mu     sync.Mutex
	status instanceapi.AgentCLI
	// reads counts the runs of --version begun; read is the latest whose
	// answer is recorded, so an earlier run that ends later doesn't undo
	// what a later one read.
	reads, read uint64
	// run is the update under way, nil when there is none.
	run *agentUpdateRun
	// ended, if set, is told how each update ended, under mu: for the
	// insights.
	ended func(error)
}

// agentUpdateRun is one update of the agent's CLI, from the request that
// starts it until it is done, fails or is cancelled.
type agentUpdateRun = idleRun

// newAgentCLI returns what follows the agent's CLI, which reports it in
// the status from now on; allowed turns its updates through the API on.
func newAgentCLI(config AgentCLIConfig, allowed bool, updateOnRestart func(context.Context), host relaunchHost, idle *idleWaiter, logger *slog.Logger) *agentCLI {
	a := &agentCLI{
		config: config, logger: logger, emitter: idle.emitter, clock: idle.clock,
		host: host, idle: idle, stopping: idle.stopping, allowed: allowed, updateOnRestart: updateOnRestart,
	}
	a.status.Updatable = config.Update != nil
	a.emitter.SetAgentCLI(a.status)
	return a
}

// registerHolds registers the update's hold on the queue with the agent's
// supervisor (addHold): it reads only an atomic value.
func (a *agentCLI) registerHolds(addHold func(native.HoldLevel, func() error)) {
	addHold(native.HoldQueue, func() error {
		if a.holdsQueue() {
			return errUpdateWaits
		}
		return nil
	})
}

// updatesOnRestart reports whether a restart of the agent updates its CLI
// first (updateBeforeRestart).
func (a *agentCLI) updatesOnRestart() bool {
	return a.updateOnRestart != nil
}

// updateBeforeRestart updates the agent's CLI before a restart starts a
// new agent, and reads its version again. A failed update (e.g. offline)
// still restarts the installed one.
func (a *agentCLI) updateBeforeRestart(ctx context.Context) {
	a.updateOnRestart(ctx)
	a.readVersion(ctx)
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
	a.mu.Lock()
	a.reads++
	run := a.reads
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, agentVersionTimeout)
	defer cancel()
	version := a.config.Version(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil && version == "" {
		// Cut short: what it said before stands.
		return a.status.Version
	}
	if run < a.read {
		// A later run told already.
		return version
	}
	a.read = run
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
	if a.ended != nil {
		a.ended(err)
	}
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
var errAgentNotUpdatable = errors.New("AgentAPI can't update this agent's CLI: AgentAPI runs a wrapper or a test double rather than the CLI itself, or the agent has no update command")

// postAgentUpdate handles POST /agent/update.
func (a *agentCLI) postAgentUpdate(_ context.Context, input *AgentUpdateRequest) (*AgentCLIResponse, error) {
	if !a.allowed {
		return nil, huma.Error403Forbidden(errUpdatesOff.Error())
	}
	when := instanceapi.AgentUpdateWhenIdle
	if input.Body != nil && input.Body.When != "" {
		when = input.Body.When
	}
	if a.stopping.Err() != nil {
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
	run := newIdleRun(a.stopping, when == instanceapi.AgentUpdateWhenNow)
	a.run = run
	a.status.Update = &instanceapi.AgentCLIUpdate{
		State: instanceapi.AgentUpdateStateUpdating, When: when,
		From: a.status.Version, At: a.clock.Now(),
	}
	a.publishLocked()
	a.logger.Info("Updating the agent's CLI", "when", when, "version", a.status.Version)
	go a.runAgentUpdate(run, a.status.Version)
	return a.responseLocked(http.StatusAccepted), nil
}

// runAgentUpdate runs the update run of the CLI at version from: the
// update command, the version it installed, the wait for the agent and
// the restart.
func (a *agentCLI) runAgentUpdate(run *agentUpdateRun, from string) {
	if err := a.config.Update(run.ctx); err != nil {
		if run.ctx.Err() != nil {
			err = errStopping
		}
		a.end(run, "", err, a.clock.Now())
		return
	}
	// Any agent launched from now on, by whichever replacement, runs the
	// new CLI.
	launches := a.host.launches()
	to := a.readVersion(run.ctx)
	a.mu.Lock()
	if a.run == run {
		a.status.Update.To = to
	}
	a.mu.Unlock()
	if from != "" && to == from {
		a.logger.Info("The agent's CLI is up to date", "version", to)
		a.end(run, to, nil, a.clock.Now())
		return
	}
	switch err := a.awaitRestart(run, launches); {
	case errors.Is(err, errAgentReplaced):
		a.logger.Info("The agent restarted into the updated CLI meanwhile", "version", to)
	case err != nil:
		a.end(run, "", err, a.clock.Now())
		return
	}
	// The new agent runs the version on disk now.
	a.end(run, a.readVersion(run.ctx), nil, a.clock.Now())
}

// errAgentReplaced: an agent was launched after the update (a restart, a
// resumed session, a switch of providers, the conversation's own start of
// an agent that exited or recovery), so it runs the new CLI.
var errAgentReplaced = errors.New("the agent was replaced")

// awaitRestart restarts the agent of run on its session once it is idle,
// or at once if run restarts now (relaunchHost.relaunchForAgentUpdate);
// meanwhile the state says it waits. It returns errAgentReplaced once an
// agent was launched since launches (Supervisor.Launches) and no
// replacement is under way, and an error when run was cancelled, the
// server stops or the restart failed.
func (a *agentCLI) awaitRestart(run *agentUpdateRun, launches uint64) error {
	waiting := func() bool {
		if !a.advance(run, instanceapi.AgentUpdateStateWaiting, a.clock.Now()) {
			return false
		}
		a.logger.Info("Waiting for the agent to be idle to restart it into the updated CLI")
		return true
	}
	advance := func(state instanceapi.AgentUpdateState) bool { return a.advance(run, state, a.clock.Now()) }
	return a.idle.await(run, waiting, func() (bool, error) {
		return a.host.relaunchForAgentUpdate(run.isNow, launches, advance)
	})
}

// deleteAgentUpdate handles DELETE /agent/update.
func (a *agentCLI) deleteAgentUpdate(_ context.Context, _ *struct{}) (*AgentCLIResponse, error) {
	if !a.allowed {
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
	update.State, update.At = instanceapi.AgentUpdateStateFailed, a.clock.Now()
	update.Error = "cancelled: the updated CLI stays installed, and the agent starts it when it restarts"
	a.publishLocked()
	a.logger.Info("Cancelled the update of the agent's CLI", "to", update.To)
	return a.responseLocked(http.StatusOK), nil
}

func (s *Server) registerAgentUpdateRoutes() {
	a := s.agentCLI
	huma.Post(s.api, "/agent/update", a.postAgentUpdate, func(o *huma.Operation) {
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
	huma.Delete(s.api, "/agent/update", a.deleteAgentUpdate, func(o *huma.Operation) {
		o.Summary = "Cancel an update of the agent's CLI"
		o.Description = "Cancels the update of the agent's CLI that waits for the agent to be idle: the state is " +
			"failed, saying it was cancelled. The updated CLI stays installed, and the agent starts it when it " +
			"restarts. 409 when no update waits (one that runs the update command or restarts the agent can't " +
			"be cancelled); 403 unless AgentAPI runs with --allow-update."
		o.Errors = []int{403, 409}
	})
}
