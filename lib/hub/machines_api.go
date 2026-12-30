package hub

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/hub/machinekeys"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// maxMachineBody is the largest enrollment or rotation the hub reads.
const maxMachineBody = 4 << 10

// mountMachines adds the routes of the machines' keys and of joining.
func (h *Hub) mountMachines(r chi.Router) {
	r.Get("/api/join", h.getJoin)
	r.Get("/api/machines", h.listMachines)
	r.Post("/api/machines/join-codes", h.newJoinCode)
	r.Post("/api/machines/{name}/revoke", h.revokeMachine)
	r.Post("/api/machines/{name}/own-key", h.giveOwnKey)
}

// enrollMachine trades a join code for a machine's own key (POST
// /api/machines/enroll): agentapi hub join --code. The code is the
// credential, so no session is needed; it has 130 random bits, too many
// to guess.
func (h *Hub) enrollMachine(w http.ResponseWriter, r *http.Request) {
	var req instanceapi.EnrollRequest
	if !jsonapi.Read(w, r, &req) {
		return
	}
	resp, err := h.machines.Enroll(req)
	if err != nil {
		var refused *machinekeys.Error
		if errors.As(err, &refused) {
			h.logger.Warn("Refused a machine's enrollment", "machine", req.Machine, "from", r.RemoteAddr, "reason", err)
			jsonapi.WriteStatus(w, http.StatusUnauthorized, err.Error())
			return
		}
		h.logger.Error("Failed to keep a machine's key", "machine", req.Machine, "error", err)
		jsonapi.WriteStatus(w, http.StatusInternalServerError, "failed to keep the machine's key")
		return
	}
	jsonapi.Write(w, http.StatusOK, resp)
}

// rotateMachine gives a machine a new key for a request signed with its
// current one (POST /api/machines/rotate): agentapi hub rotate.
func (h *Hub) rotateMachine(w http.ResponseWriter, r *http.Request) {
	body, ok := readSignedBody(w, r, maxMachineBody)
	if !ok {
		return
	}
	resp, err := h.machines.Rotate(r.Header, body)
	if err != nil {
		var refused *machinekeys.Error
		if errors.As(err, &refused) {
			h.refusedSignature(r, err)
			jsonapi.WriteStatus(w, http.StatusUnauthorized, err.Error())
			return
		}
		h.logger.Error("Failed to keep a machine's key", "error", err)
		jsonapi.WriteStatus(w, http.StatusInternalServerError, "failed to keep the machine's key")
		return
	}
	jsonapi.Write(w, http.StatusOK, resp)
}

// listMachines is GET /api/machines: the machines with a key of their own,
// those that signed with the shared secret lately, and the revoked ones.
func (h *Hub) listMachines(w http.ResponseWriter, _ *http.Request) {
	body := h.machines.List()
	for i := range body.Machines {
		if m := &body.Machines[i]; m.State == machinekeys.StateSharedSecret {
			if _, err := h.ownKeyInstances(m.Name); err != nil {
				m.OwnKeyBlocked = err.Error()
			} else {
				m.CanGetKey = true
			}
		}
		if at := h.usage.Reported(body.Machines[i].Name); !at.IsZero() {
			body.Machines[i].UsageReportedAt = &at
		}
	}
	jsonapi.Write(w, http.StatusOK, body)
}

// newJoinCode makes a join code (POST /api/machines/join-codes), for one
// machine when the body names it.
func (h *Hub) newJoinCode(w http.ResponseWriter, r *http.Request) {
	var req machinekeys.JoinCodeRequest
	if r.ContentLength != 0 {
		if err := json.NewDecoder(io.LimitReader(r.Body, maxMachineBody)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			jsonapi.WriteStatus(w, http.StatusBadRequest, "send {\"machine\": ...} or nothing")
			return
		}
	}
	code, expires, err := h.machines.NewCode(req.Machine)
	if err != nil {
		status := http.StatusInternalServerError
		var refused *machinekeys.Error
		if errors.As(err, &refused) {
			status = http.StatusBadRequest
		}
		jsonapi.WriteStatus(w, status, err.Error())
		return
	}
	// It admits a machine: no cache keeps it.
	w.Header().Set("Cache-Control", "no-store")
	jsonapi.Write(w, http.StatusCreated, machinekeys.JoinCodeBody{Code: code, Machine: req.Machine, ExpiresAt: expires})
}

// revokeMachine drops a machine's key and refuses it from now on (POST
// /api/machines/{name}/revoke).
func (h *Hub) revokeMachine(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	switch err := h.machines.Revoke(name); {
	case errors.Is(err, machinekeys.ErrUnknown):
		jsonapi.WriteStatus(w, http.StatusNotFound, "the hub doesn't know the machine "+name)
	case err != nil:
		h.logger.Error("Failed to revoke a machine", "machine", name, "error", err)
		jsonapi.WriteStatus(w, http.StatusInternalServerError, "failed to revoke the machine")
	default:
		// Whoever joins under its name later gets none of its tokens.
		if err := h.logins.Forget(name); err != nil {
			h.logger.Error("Failed to take the login tokens from a revoked machine", "machine", name, "error", err)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// MachineKeys opens the machines' keys in the database (Config.Machines,
// and the dispatch's): shared is the hub's shared secret, which machines
// without a key may sign with unless refuseShared.
func (s *Storage) MachineKeys(shared string, refuseShared bool, logger *slog.Logger) (*machinekeys.Keys, error) {
	return machinekeys.Open(machinekeys.Config{DB: s.db, Shared: shared, RefuseShared: refuseShared, Logger: logger})
}
