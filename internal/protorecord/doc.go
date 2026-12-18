// Package protorecord records the exchange between a native adapter and the
// real agent CLI it drives, scrubs it, and saves it as a fixture that
// replay tests (package protoreplay) play back to the adapter without the CLI.
//
// A fixture is newline-delimited JSON, one Record per line:
//
//	{"dir":"header","header":{"agent":"claude","cli_version":"2.1.346",...}}
//	{"dir":"act","t":0,"act":{"op":"start"}}
//	{"dir":"start","p":1,"t":2,"argv":["claude","-p",...]}
//	{"dir":"in","p":1,"t":40,"line":"{\"type\":\"control_request\",...}"}
//	{"dir":"out","p":1,"t":900,"line":"{\"type\":\"control_response\",...}"}
//	{"dir":"eof","p":1,"t":5000}
//	{"dir":"exit","p":1,"t":5100,"exit":""}
//
// "in" is a line the adapter wrote to the CLI's stdin and "out" a line the
// CLI wrote to its stdout, raw but for the scrubbing; "t" is milliseconds
// since the recording started and "p" numbers the CLI processes from 1.
// "act" records are what the recorder asked of the adapter (start a
// session, send a turn, answer a request, interrupt, change settings,
// close, list the settings), with the Sink state it waited for first, so that a replay does
// the same at the same point.
package protorecord
