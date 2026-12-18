package hub

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// A machine's launcher reports what every session on its machine spent
// (POST hostapi.UsageReportPath), signed with the machine's own key: the
// usage history (lib/hub/usage) takes it.

// maxUsageReport bounds a launcher's usage report: it sends its scopes a
// few dozen at a time.
const maxUsageReport = 8 << 20

// usageReplays remembers the signatures of the usage reports the hub took
// until they expire (instanceapi.MaxSkew), so a copy of one is refused:
// it would set a scope's hours back to what they were.
type usageReplays struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// replayed reports whether signature was taken before, and notes it.
func (r *usageReplays) replayed(signature string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen == nil {
		r.seen = map[string]time.Time{}
	}
	for sig, expires := range r.seen {
		if now.After(expires) {
			delete(r.seen, sig)
		}
	}
	if _, ok := r.seen[signature]; ok {
		return true
	}
	r.seen[signature] = now.Add(2 * instanceapi.MaxSkew)
	return false
}

// reportUsage takes a launcher's usage report: signed with the key of the
// machine it names (not the shared secret, which doesn't name one), once.
func (h *Hub) reportUsage(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxUsageReport+1))
	if err != nil || len(body) > maxUsageReport {
		jsonapi.WriteStatus(w, http.StatusRequestEntityTooLarge, "the report is unreadable or too large")
		return
	}
	var report hostapi.UsageReport
	if err := json.Unmarshal(body, &report); err != nil || report.Machine == "" {
		if _, err := h.machines.Verify(report.Machine, r.Header, body); err != nil {
			h.refusedSignature(r, err)
			jsonapi.WriteStatus(w, http.StatusUnauthorized, "invalid signature: "+err.Error())
			return
		}
		jsonapi.WriteStatus(w, http.StatusBadRequest, `send {"machine": ..., "scopes": [...]}`)
		return
	}
	signer, err := h.machines.Verify(report.Machine, r.Header, body)
	if err != nil {
		h.refusedSignature(r, err)
		jsonapi.WriteStatus(w, http.StatusUnauthorized, "invalid signature: "+err.Error())
		return
	}
	if signer.Shared {
		jsonapi.WriteStatus(w, http.StatusForbidden, "the hub takes usage reports only from a machine with a key of its own: join it again with a join code")
		return
	}
	now := h.clock.Now()
	if h.usageReplays.replayed(r.Header.Get(instanceapi.HeaderSignature), now) {
		jsonapi.WriteStatus(w, http.StatusConflict, "the report was taken already")
		return
	}
	live := h.store.liveScopes()
	resp := h.usage.Report(report.Machine, report.Scopes, func(scope string) bool { return live[scope] }, now)
	if len(resp.Refused) > 0 {
		h.logger.Warn("Refused a launcher's usage of scopes the hub has of another machine", "machine", report.Machine, "scopes", len(resp.Refused))
	}
	jsonapi.Write(w, http.StatusOK, resp)
}

// liveScopes are the spend scopes of the connected instances: they report
// their hours themselves.
func (s *store) liveScopes() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	live := map[string]bool{}
	for _, i := range s.instances {
		if spend := scopedSpend(i.Summary); spend != nil && i.Connection == instanceapi.ConnectionConnected {
			live[spend.Scope] = true
		}
	}
	return live
}
