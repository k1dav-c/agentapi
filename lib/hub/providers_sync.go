package hub

import (
	"encoding/json"
	"net/http"

	"github.com/coder/agentapi/lib/hub/machinekeys"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/provider"
)

// syncProviders answers an AgentAPI the model providers, keys and their
// models' prices included (POST /api/providers/sync). The request is
// signed with its machine's key, or the shared secret, as webhook events
// are, and the answer is sealed with the same: an answer for one machine
// doesn't open with another's key. Every machine that joined the hub gets
// the keys.
func (h *Hub) syncProviders(w http.ResponseWriter, r *http.Request) {
	body, ok := readSignedBody(w, r, 64<<10)
	if !ok {
		return
	}
	var request provider.SyncRequest
	if err := json.Unmarshal(body, &request); err != nil || request.Nonce == "" {
		if _, ok := h.signedByAny(w, r, body); !ok {
			return
		}
		jsonapi.WriteStatus(w, http.StatusBadRequest, `send {"nonce": ...}`)
		return
	}
	// A Tendyard of 5.24 or older names no machine: whichever key signed
	// it seals the answer.
	var signer machinekeys.Signer
	if request.Machine != "" {
		signer, ok = h.signedBy(w, r, request.Machine, body)
	} else {
		signer, ok = h.signedByAny(w, r, body)
	}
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
