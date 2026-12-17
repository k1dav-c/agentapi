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

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/coder/agentapi/lib/agentstate"
)

// FormatVersion is the fixture format; Header.Format holds it.
const FormatVersion = 1

// Directions of a Record.
const (
	DirHeader = "header"
	DirAct    = "act"
	DirStart  = "start"
	DirIn     = "in"
	DirOut    = "out"
	DirEOF    = "eof"
	DirSignal = "signal"
	DirExit   = "exit"
)

// Record is one line of a fixture.
type Record struct {
	Dir string `json:"dir"`
	// P is the process the record belongs to, from 1; zero for header and
	// act records.
	P int `json:"p,omitempty"`
	// T is milliseconds since the recording started.
	T int64 `json:"t"`
	// Line is the raw line, without its newline, of an in or out record.
	Line   string  `json:"line,omitempty"`
	Header *Header `json:"header,omitempty"`
	Act    *Action `json:"act,omitempty"`
	// Argv is the command line of a start record.
	Argv []string `json:"argv,omitempty"`
	// Signal is "terminate" or "kill" for a signal record.
	Signal string `json:"signal,omitempty"`
	// Exit is the exit error of an exit record, empty for a clean exit.
	Exit string `json:"exit,omitempty"`
}

// Header describes a fixture; it is the first record.
type Header struct {
	Format int `json:"format"`
	// Agent is the adapter: claude, codex, pi or agy.
	Agent string `json:"agent"`
	// CLIVersion is what the CLI's --version printed.
	CLIVersion string `json:"cli_version"`
	Scenario   string `json:"scenario"`
	// Recorded is the date of the recording, YYYY-MM-DD.
	Recorded string `json:"recorded"`
	// Args are the user's arguments the adapter's factory was given.
	Args []string `json:"args,omitempty"`
	// CWD is the scratch project directory, as scrubbed.
	CWD  string `json:"cwd"`
	Note string `json:"note,omitempty"`
}

// Operations of an Action.
const (
	OpStart     = "start"
	OpTurn      = "turn"
	OpRespond   = "respond"
	OpInterrupt = "interrupt"
	OpSettings  = "settings"
	// OpOptions asks for the setting options (native.Configurable).
	OpOptions = "options"
	OpClose   = "close"
)

// Action is a call the recorder made on the adapter.
type Action struct {
	Op string `json:"op"`
	// Resume starts an adapter that resumes the session the last one
	// reported with Sink.SessionRef (OpStart).
	Resume bool `json:"resume,omitempty"`
	// Text is the prompt of OpTurn.
	Text string `json:"text,omitempty"`
	// Option is the kind of option OpRespond picks in the newest open
	// request ("allow", "deny").
	Option agentstate.OptionKind `json:"option,omitempty"`
	// Settings are what OpSettings applies.
	Settings *agentstate.Settings `json:"settings,omitempty"`
	// After is the Sink state the recorder waited for before the call.
	After *Cond `json:"after,omitempty"`
	// Err is the error the call returned while recording, empty for none.
	Err string `json:"err,omitempty"`
}

// Cond is a Sink state to wait for: at least that many of each.
type Cond struct {
	TurnsStarted   int `json:"turns_started,omitempty"`
	TurnsCompleted int `json:"turns_completed,omitempty"`
	Requests       int `json:"requests,omitempty"`
	// Replies counts assistant rich messages with text.
	Replies int `json:"replies,omitempty"`
}

// Fixture is a loaded fixture.
type Fixture struct {
	Header  Header
	Records []Record
}

// Load reads a fixture.
func Load(path string) (*Fixture, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse decodes a fixture.
func Parse(data []byte) (*Fixture, error) {
	f := &Fixture{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 1<<20), 64<<20)
	n := 0
	for scanner.Scan() {
		n++
		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}
		var r Record
		if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if r.Dir == DirHeader {
			if r.Header == nil {
				return nil, fmt.Errorf("line %d: header record without a header", n)
			}
			f.Header = *r.Header
			continue
		}
		f.Records = append(f.Records, r)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if f.Header.Format != FormatVersion {
		return nil, fmt.Errorf("fixture format %d, want %d", f.Header.Format, FormatVersion)
	}
	return f, nil
}

// Write writes the fixture, header first.
func (f *Fixture) Write(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	h := f.Header
	h.Format = FormatVersion
	if err := enc.Encode(Record{Dir: DirHeader, Header: &h}); err != nil {
		return err
	}
	for _, r := range f.Records {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return nil
}
