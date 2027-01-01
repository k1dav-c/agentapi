package hub

import (
	"encoding/json"
	"net/http"

	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/hubsync"
	"github.com/coder/agentapi/lib/jsonapi"
)

// syncLogins answers a Tendyard its machine's login tokens (POST
// /api/logins/sync), sealed with the key that signed the request.
func (h *Hub) syncLogins(w http.ResponseWriter, r *http.Request) {
	body, ok := readSignedBody(w, r, 64<<10)
	if !ok {
		return
	}
	var request hubsync.Request
	_ = json.Unmarshal(body, &request)
	signer, ok := h.signedBy(w, r, request.Machine, body)
	if !ok {
		return
	}
	if request.Nonce == "" {
		jsonapi.WriteStatus(w, http.StatusBadRequest, `send {"nonce": ..., "machine": ...}`)
		return
	}
	answer, err := hublogin.AnswerSync(signer.Key, request.Nonce, h.logins.For(signer.Machine))
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusInternalServerError, "failed to seal the login tokens")
		return
	}
	jsonapi.Write(w, http.StatusOK, answer)
}
