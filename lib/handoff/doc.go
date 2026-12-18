// Package handoff defines the browser-independent human reply protocol.
// GET /handoff offers the agent's oldest pending request, else its last
// message, as a [Request]. POST /handoff/reply answers it with a [Reply]:
// a reply to a message goes out as POST /message sends one, queued if the
// agent got busy; [Result] says what became of it. lib/httpapi serves it.
package handoff
