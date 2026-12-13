package hub

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/coder/agentapi/lib/hub/internal/hubkit"
	"github.com/coder/agentapi/lib/hub/providers"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/provider"
)

// OpenRouterModelsURL is OpenRouter's public list of models with their
// prices, which needs no key (Config.OpenRouterURL).
const OpenRouterModelsURL = providers.OpenRouterModelsURL

// syncProviders answers an AgentAPI the model providers, keys and their
// models' prices included, sealed with the hub's secret (POST
// /api/providers/sync). The request is signed with the secret, as webhook
// events are: every machine that joined the hub gets the keys.
func (h *Hub) syncProviders(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		hubkit.WriteError(w, http.StatusBadRequest, "unreadable request")
		return
	}
	if err := instanceapi.Verify(h.config.Secret, r.Header, body, h.clock.Now()); err != nil {
		if ok, suppressed := h.badSignatures.allow(h.clock.Now(), badSignatureLogEvery); ok {
			h.logger.Warn("Refused a request for the model providers with an invalid or missing signature, or more than 10 minutes off",
				"reason", err, "from", r.RemoteAddr, "refused_since_last_logged", suppressed)
		}
		hubkit.WriteError(w, http.StatusUnauthorized, "invalid signature: "+err.Error())
		return
	}
	var request provider.SyncRequest
	if err := json.Unmarshal(body, &request); err != nil || request.Nonce == "" {
		hubkit.WriteError(w, http.StatusBadRequest, `send {"nonce": ...}`)
		return
	}
	list := h.providers.Synced()
	sealed, err := provider.Seal(h.config.Secret, list)
	if err != nil {
		hubkit.WriteError(w, http.StatusInternalServerError, "failed to seal the model providers")
		return
	}
	proof := instanceapi.Sign(h.config.Secret, request.Nonce, []byte(sealed))
	jsonapi.Write(w, http.StatusOK, provider.SyncResponse{Sealed: sealed, Nonce: request.Nonce, Proof: proof})
}
