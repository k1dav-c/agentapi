package httpapi

import (
	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/provider"
)

// syncHubLogin keeps the hub's login token for the agent until the server
// stops; the first sync is done before it returns, so before the agent
// starts. The hub is the one the server started with or agentapi hub join
// named (provider.JoinedHub), as for the model providers: a client of the
// API must not have the agent run on an account of its own.
func (s *Server) syncHubLogin(config ServerConfig) {
	source := config.Native.HubLogin
	if source == nil {
		return
	}
	path := config.Native.Providers.ConfigPath()
	joined := provider.NewJoinedHub(path, config.Webhook.URL, config.Webhook.Secret)
	source.Sync(joined.Hub, hublogin.CachePath(path), s.logger).Start(s.shutdownCtx)
}
