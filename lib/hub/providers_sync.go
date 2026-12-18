package hub

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/coder/agentapi/lib/hub/machinekeys"
	"github.com/coder/agentapi/lib/instanceapi"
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
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "unreadable request")
		return
	}
	var request provider.SyncRequest
	if err := json.Unmarshal(body, &request); err != nil || request.Nonce == "" {
		if _, err := h.machines.VerifyAny(r.Header, body); err != nil {
			h.refusedSignature(r, err)
			jsonapi.WriteStatus(w, http.StatusUnauthorized, "invalid signature: "+err.Error())
			return
		}
		jsonapi.WriteStatus(w, http.StatusBadRequest, `send {"nonce": ...}`)
		return
	}
	// A Tendyard of 5.24 or older names no machine: whichever key signed
	// it seals the answer.
	var signer machinekeys.Signer
	if request.Machine != "" {
		signer, err = h.machines.Verify(request.Machine, r.Header, body)
	} else {
		signer, err = h.machines.VerifyAny(r.Header, body)
	}
	if err != nil {
		h.refusedSignature(r, err)
		jsonapi.WriteStatus(w, http.StatusUnauthorized, "invalid signature: "+err.Error())
		return
	}
	list := h.providers.Synced()
	sealed, err := provider.Seal(signer.Key, list)
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusInternalServerError, "failed to seal the model providers")
		return
	}
	proof := instanceapi.Sign(signer.Key, request.Nonce, []byte(sealed))
	jsonapi.Write(w, http.StatusOK, provider.SyncResponse{Sealed: sealed, Nonce: request.Nonce, Proof: proof})
}
