// Package sse reads and writes server-sent events (text/event-stream) as
// the HTML standard defines them: an event is the fields up to a blank
// line, and its data the data: lines of it, joined by newlines.
//
// [Reader] takes CR, LF or CRLF line ends, skips comments and drops an
// event the stream cut short; [Write] writes one event. lib/hub uses both,
// for the instances' summary streams and the browser's stream; lib/httpapi
// writes its streams with huma's sse package instead.
package sse
