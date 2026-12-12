package httpapi

import (
	"time"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/provider"
)

// leaveRetry is how long the server waits to switch an agent off the
// previous hub's provider again, while a turn runs or it restarts.
var leaveRetry = 10 * time.Second

// leaveHubProviders has the agent leave the previous hub's providers once
// the hub changed (provider.HubSync.OnChange): those providers already
// are out of providers, so whatever it doesn't find there now is gone.
// An agent that runs on one switches to its own provider, as soon as no
// turn runs.
func (s *Server) leaveHubProviders(providers *provider.Source) {
	gone := func(id string) bool {
		_, ok := providers.Lookup(id)
		return !ok
	}
	running := s.native.LeaveProviders(gone)
	if running == "" {
		return
	}
	go s.switchOffProvider(running)
}

// switchOffProvider switches the agent from provider id to its own,
// trying again while it can't (a turn runs, it restarts), until it no
// longer runs on id or the server stops.
func (s *Server) switchOffProvider(id string) {
	logged := false
	for {
		if s.native.Settings().Provider != id {
			return
		}
		ctx, cancel := s.agentCtx(nativeCallTimeout)
		err := s.native.ApplySettingsAndRelaunch(ctx, agentstate.Settings{Provider: provider.Default}, func(relaunch native.ProviderRelaunch) error {
			return s.relaunchOnProvider(ctx, relaunch)
		})
		cancel()
		if err == nil {
			return
		}
		if !logged {
			s.logger.Warn("Couldn't switch the agent off the previous hub's provider yet; trying again", "provider", id, "error", err)
			logged = true
		}
		select {
		case <-s.shutdownCtx.Done():
			return
		case <-time.After(leaveRetry):
		}
	}
}
