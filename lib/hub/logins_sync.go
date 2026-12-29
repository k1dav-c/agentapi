package hub

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/coder/agentapi/lib/hublogin"
	"github.com/coder/agentapi/lib/hubsync"
	"github.com/coder/agentapi/lib/jsonapi"
)

// syncLogins answers a Tendyard its machine's login tokens (POST
// /api/logins/sync). Only a request signed with the machine's own key gets
// any: whoever has the shared secret can claim to be any machine. The
// answer is sealed with the same key.
func (h *Hub) syncLogins(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "unreadable request")
		return
	}
	var request hubsync.Request
	_ = json.Unmarshal(body, &request)
	signer, err := h.machines.Verify(request.Machine, r.Header, body)
	if err != nil {
		h.refusedSignature(r, err)
		jsonapi.WriteStatus(w, http.StatusUnauthorized, "invalid signature: "+err.Error())
		return
	}
	if request.Nonce == "" {
		jsonapi.WriteStatus(w, http.StatusBadRequest, `send {"nonce": ..., "machine": ...}`)
		return
	}
	var logins []hublogin.Login
	if !signer.Shared && signer.Machine != "" {
		logins = h.logins.For(signer.Machine)
	}
	answer, err := hublogin.AnswerSync(signer.Key, request.Nonce, logins)
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusInternalServerError, "failed to seal the login tokens")
		return
	}
	jsonapi.Write(w, http.StatusOK, answer)
}
