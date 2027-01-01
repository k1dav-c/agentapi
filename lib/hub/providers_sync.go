package hub

import (
	"encoding/json"
	"net/http"

	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/provider"
)

// syncProviders answers an AgentAPI the model providers, keys and their
// models' prices included (POST /api/providers/sync). The request is
// signed with its machine's key, as webhook events are, and the answer is sealed with the same: an answer for one machine
// doesn't open with another's key. Every machine that joined the hub gets
// the keys.
func (h *Hub) syncProviders(w http.ResponseWriter, r *http.Request) {
	body, ok := readSignedBody(w, r, 64<<10)
	if !ok {
		return
	}
	var request provider.SyncRequest
	if err := json.Unmarshal(body, &request); err != nil || request.Nonce == "" || request.Machine == "" {
		jsonapi.WriteStatus(w, http.StatusBadRequest, `send {"nonce": ..., "machine": ...}`)
		return
	}
	signer, ok := h.signedBy(w, r, request.Machine, body)
	if !ok {
		return
	}
	answer, err := provider.AnswerSync(signer.Key, request.Nonce, h.providers.Synced())
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusInternalServerError, "failed to seal the model providers")
		return
	}
	jsonapi.Write(w, http.StatusOK, answer)
}
