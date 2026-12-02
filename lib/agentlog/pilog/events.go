package pilog

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/coder/agentapi/lib/agentlog"
	"github.com/coder/agentapi/lib/transcript"
)

// EventParser converts Pi session lines to timeline events.
type EventParser struct {
	sessionID string
	parser    Parser
}

// NewEventParser returns an EventParser.
func NewEventParser() *EventParser {
	return &EventParser{}
}

// ParseSessionEvents returns the timeline events of a session line.
func (p *EventParser) ParseSessionEvents(line []byte) ([]transcript.SessionEvent, error) {
	var entry piEntry
	if err := json.Unmarshal(line, &entry); err != nil {
		return nil, err
	}
	if entry.Type == "session" {
		p.sessionID = entry.ID
		ts, _ := time.Parse(time.RFC3339Nano, entry.Timestamp)
		content := fmt.Sprintf("session started: %s (pi)", entry.CWD)
		return []transcript.SessionEvent{agentlog.NewEvent("system", agentlog.Ptr("system"), &content, ts, agentlog.Ptr(entry.ID), agentlog.Ptr(entry.ID))}, nil
	}

	messages, err := p.parser.ParseLine(line)
	if err != nil {
		return nil, err
	}
	return p.MessageEvents(messages), nil
}

// MessageEvents returns the timeline events of the messages Parser made
// from a line of the session, for callers that parse the line themselves.
func (p *EventParser) MessageEvents(messages []transcript.RichMessage) []transcript.SessionEvent {
	return agentlog.MessageEvents(p.sessionID, messages...)
}
