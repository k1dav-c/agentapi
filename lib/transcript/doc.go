// Package transcript has the types of a conversation's structured
// transcript: rich messages with their content blocks, as an agent's
// protocol or its session log reports them, and the timeline's events.
//
// lib/native's adapters and lib/agentlog's parsers produce a [RichMessage]
// and [SessionEvent]; lib/convstate keeps them, lib/statedb stores them and
// lib/httpapi serves them (GET /rich-messages, GET /timeline).
package transcript
