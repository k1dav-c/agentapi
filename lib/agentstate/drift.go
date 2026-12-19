package agentstate

import (
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/util"
)

// DriftKind is what an agent sent, or its session log held, that AgentAPI
// doesn't understand.
type DriftKind string

const (
	// DriftUnknown: a record, notification or update of a type the adapter
	// doesn't know.
	DriftUnknown DriftKind = "unknown"
	// DriftChanged: a field of another type than the adapter expects,
	// which it left out of the record.
	DriftChanged DriftKind = "changed"
	// DriftUndecodable: a record the adapter can't decode at all.
	DriftUndecodable DriftKind = "undecodable"
	// DriftUnexpected: behavior the adapter doesn't expect, which it works
	// around.
	DriftUnexpected DriftKind = "unexpected"
	// DriftLogUnknown: a session log record of a type its parser doesn't
	// know.
	DriftLogUnknown DriftKind = "log_unknown"
	// DriftLogUndecodable: a session log line that isn't one JSON object.
	DriftLogUndecodable DriftKind = "log_undecodable"
	// DriftLogCall: a session log's model call without the model or usage
	// its parser reads, which costs nothing.
	DriftLogCall DriftKind = "log_call"
)

var DriftKindValues = []DriftKind{
	DriftUnknown, DriftChanged, DriftUndecodable, DriftUnexpected,
	DriftLogUnknown, DriftLogUndecodable, DriftLogCall,
}

func (k DriftKind) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "DriftKind", DriftKindValues)
}

// DriftEntry is one thing an agent sent, or its session log held, that
// AgentAPI doesn't understand, with how often and when it was seen.
type DriftEntry struct {
	Kind DriftKind `json:"kind" doc:"unknown (a record, notification or update of a type the adapter doesn't know), changed (a field of another type than it expects, left out), undecodable (a record it can't decode), unexpected (behavior it works around), log_unknown (a session log record of a type its parser doesn't know), log_undecodable (a session log line that isn't JSON) or log_call (a session log's model call without a model or usage, which costs nothing)."`
	// Agent is the agent type ("claude").
	Agent   string `json:"agent" doc:"The agent type whose CLI sent it or wrote the log: claude, codex, pi or agy."`
	Version string `json:"version,omitempty" doc:"The agent CLI's version, as its handshake or the log says; missing before the handshake told it."`
	// Key names what wasn't understood, short.
	Key       string    `json:"key" doc:"What wasn't understood, short: the record type or method (unknown, undecodable, log_unknown), the record type and field (changed: \"assistant message.usage\"), what happened (unexpected, log_call)."`
	Count     int       `json:"count" doc:"How often it was seen since AgentAPI started. Session logs count each time AgentAPI reads them anew."`
	FirstSeen time.Time `json:"first_seen" doc:"When it was first seen since AgentAPI started."`
	LastSeen  time.Time `json:"last_seen" doc:"When it was last seen."`
}
