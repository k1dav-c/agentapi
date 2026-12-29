package hub

import (
	"io"
	"net/http"

	"github.com/coder/agentapi/lib/hub/machinekeys"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// The requests machines sign, rather than send behind a session, are
// checked here: a handler reads the body whole (the signature is of its
// bytes), finds the machine it names, and has one of these check it before
// it does anything with it. A request that is refused is logged
// (refusedSignature). TestSignedRoutes calls every such route with the
// wrong keys.

// verify checks that the machine named machine signed body: with its own
// key, or with the shared secret while it has none (Signer.Shared).
func (h *Hub) verify(r *http.Request, machine string, body []byte) (machinekeys.Signer, error) {
	signer, err := h.machines.Verify(machine, r.Header, body)
	if err != nil {
		h.refusedSignature(r, err)
	}
	return signer, err
}

// verifyAny checks that some machine, or the shared secret, signed body,
// which names no machine.
func (h *Hub) verifyAny(r *http.Request, body []byte) (machinekeys.Signer, error) {
	signer, err := h.machines.VerifyAny(r.Header, body)
	if err != nil {
		h.refusedSignature(r, err)
	}
	return signer, err
}

// signedBy is verify for a handler that answers JSON: it answers 401 and
// reports false when machine didn't sign body.
func (h *Hub) signedBy(w http.ResponseWriter, r *http.Request, machine string, body []byte) (machinekeys.Signer, bool) {
	signer, err := h.verify(r, machine, body)
	return signer, writeUnsigned(w, err)
}

// signedByAny is verifyAny, answered as signedBy does.
func (h *Hub) signedByAny(w http.ResponseWriter, r *http.Request, body []byte) (machinekeys.Signer, bool) {
	signer, err := h.verifyAny(r, body)
	return signer, writeUnsigned(w, err)
}

// signedByOwnKey is signedBy for what only a machine with a key of its own
// may ask: whoever has the shared secret can claim to be any machine
// without one. It answers 403 with sharedRefusal to the shared secret.
func (h *Hub) signedByOwnKey(w http.ResponseWriter, r *http.Request, machine string, body []byte, sharedRefusal string) bool {
	signer, ok := h.signedBy(w, r, machine, body)
	if ok && signer.Shared {
		jsonapi.WriteStatus(w, http.StatusForbidden, sharedRefusal)
		return false
	}
	return ok
}

// writeUnsigned answers 401 for err, why a signature was refused, and
// reports whether there was none.
func writeUnsigned(w http.ResponseWriter, err error) bool {
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusUnauthorized, "invalid signature: "+err.Error())
	}
	return err == nil
}

// readSignedBody reads up to limit bytes of a signed request's body, or
// answers 400 and reports false. What is over the limit is cut off, and
// then neither parses nor matches its signature.
func readSignedBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	// Within bodyReadTimeout (boundBodyRead).
	body, err := io.ReadAll(io.LimitReader(r.Body, limit))
	if err != nil {
		jsonapi.WriteStatus(w, http.StatusBadRequest, "unreadable request")
		return nil, false
	}
	return body, true
}

// refusedSignature logs a request refused for its signature, at most once
// a minute.
func (h *Hub) refusedSignature(r *http.Request, reason error) {
	if ok, suppressed := h.badSignatures.allow(h.clock.Now(), badSignatureLogEvery); ok {
		h.logger.Warn("Refused a request with an invalid or missing signature, one more than 10 minutes off, or not of the machine it names",
			"reason", reason, "from", r.RemoteAddr, "path", r.URL.Path,
			"instance", r.Header.Get(instanceapi.HeaderInstance), "event", r.Header.Get(instanceapi.HeaderEvent),
			"refused_since_last_logged", suppressed)
	}
}
