package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/sse"

	"github.com/coder/agentapi/lib/procenv"
	"github.com/coder/agentapi/lib/shellterm"
)

// TerminalOutputBody is a chunk of the terminal's output.
type TerminalOutputBody struct {
	Data string `json:"data" doc:"Output as the shell wrote it, escape sequences included, base64-encoded. The first event of a connection holds the recent output, for a terminal emulator to replay."`
}

// TerminalExitBody ends a terminal stream.
type TerminalExitBody struct {
	Reason string `json:"reason" doc:"Why the stream ended: the shell exited (connect again for a new one), or there is no terminal."`
}

type TerminalInputRequest struct {
	Body struct {
		Data string `json:"data" doc:"Keys to type, as a terminal sends them (UTF-8, escape sequences included)."`
	}
}

type TerminalResizeRequest struct {
	Body struct {
		Cols uint16 `json:"cols" minimum:"1" maximum:"1000" doc:"Columns."`
		Rows uint16 `json:"rows" minimum:"1" maximum:"1000" doc:"Rows."`
	}
}

// terminalEnv is the environment of the terminal's shell: the agent's,
// without AgentAPI's own variables, which would configure an agentapi run
// in it.
func terminalEnv() []string {
	return procenv.WithoutAgentAPI(procenv.ForAgent(nil))
}

const noTerminal = "There is no terminal: AgentAPI runs with --terminal=false."

// subscribeTerminal streams the terminal's output, starting its shell if it
// doesn't run.
func (t *terminalAPI) subscribeTerminal(ctx context.Context, _ *struct{}, send sse.Sender) {
	if t.terminal == nil {
		_ = send.Data(TerminalExitBody{Reason: noTerminal})
		return
	}
	history, output, stop, err := t.terminal.Watch()
	if err != nil {
		_ = send.Data(TerminalExitBody{Reason: err.Error()})
		return
	}
	defer stop()
	if len(history) > 0 {
		if err := send.Data(TerminalOutputBody{Data: base64.StdEncoding.EncodeToString(history)}); err != nil {
			return
		}
	}
	for {
		select {
		case data, ok := <-output:
			if !ok {
				if t.terminal.Running() {
					// This connection fell too far behind: the client
					// connects again, for the recent output.
					return
				}
				_ = send.Data(TerminalExitBody{Reason: "The shell exited."})
				return
			}
			if err := send.Data(TerminalOutputBody{Data: base64.StdEncoding.EncodeToString(data)}); err != nil {
				return
			}
		case <-t.shutdownCtx.Done():
			return
		case <-ctx.Done():
			return
		}
	}
}

func (t *terminalAPI) terminalInput(ctx context.Context, input *TerminalInputRequest) (*InterruptResponse, error) {
	if t.terminal == nil {
		return nil, huma.Error404NotFound(noTerminal)
	}
	if err := t.terminal.Write(ctx, []byte(input.Body.Data)); err != nil {
		if errors.Is(err, shellterm.ErrNotRunning) {
			return nil, huma.Error409Conflict("the terminal's shell is not running; GET /terminal starts it")
		}
		if errors.Is(err, shellterm.ErrInputStalled) {
			return nil, huma.Error503ServiceUnavailable("the terminal's program didn't read the input in 10 seconds; part of it may have been typed")
		}
		return nil, err
	}
	return okResponse(), nil
}

func (t *terminalAPI) terminalResize(_ context.Context, input *TerminalResizeRequest) (*InterruptResponse, error) {
	if t.terminal == nil {
		return nil, huma.Error404NotFound(noTerminal)
	}
	if err := t.terminal.Resize(input.Body.Cols, input.Body.Rows); err != nil {
		return nil, err
	}
	return okResponse(), nil
}

// terminalAPI serves the shared shell terminal (nil without one) until
// stop ends.
type terminalAPI struct {
	terminal *shellterm.Terminal
	// shutdownCtx ends the terminal's streams when the server stops.
	shutdownCtx context.Context
}

func (s *Server) registerTerminalRoutes() {
	t := &terminalAPI{terminal: s.terminal, shutdownCtx: s.shutdownCtx}
	sse.Register(s.api, huma.Operation{
		OperationID: "subscribeTerminal",
		Method:      http.MethodGet,
		Path:        "/terminal",
		Tags:        []string{"Terminal"},
		Summary:     "Watch the terminal",
		Description: "Streams a shell in the agent's working directory, for a terminal emulator: `output` events carry what it writes (the first one the recent output), and an `exit` event ends the stream when the shell exits; a connection that falls too far behind ends without one, and connects again for the recent output. Connecting starts the shell if it doesn't run; it keeps running while nobody watches, and every connection shares it. On by default; --terminal=false turns it off.",
	}, map[string]any{
		"output": TerminalOutputBody{},
		"exit":   TerminalExitBody{},
	}, t.subscribeTerminal)
	huma.Post(s.api, "/terminal/input", t.terminalInput, func(o *huma.Operation) {
		o.Tags = []string{"Terminal"}
		o.Summary = "Type into the terminal"
		o.Description = "Types the data into the shell, one request at a time. A program that doesn't read its input, with more than the terminal holds, gets 503 after 10 seconds, with part of the data perhaps typed."
		o.Errors = []int{404, 409, 503}
	})
	huma.Post(s.api, "/terminal/resize", t.terminalResize, func(o *huma.Operation) {
		o.Tags = []string{"Terminal"}
		o.Summary = "Resize the terminal"
		o.Description = "Sets the terminal's size in cells; the last client to resize decides it."
		o.Errors = []int{404}
	})
	// huma doesn't serve WebSockets: the route is chi's, and the document
	// only describes it.
	s.router.Get(terminalSocketPath, t.serveTerminalSocket)
	s.api.OpenAPI().AddOperation(&huma.Operation{
		OperationID: "terminalSocket",
		Method:      http.MethodGet,
		Path:        terminalSocketPath,
		Tags:        []string{"Terminal"},
		Summary:     "The terminal over a WebSocket",
		Description: "Upgrades to a WebSocket that carries what GET /terminal, POST /terminal/input and POST /terminal/resize do, one JSON text message each: the client sends `{\"type\":\"input\",\"data\":\"<keys>\"}` and `{\"type\":\"resize\",\"cols\":N,\"rows\":N}`; the server sends `{\"type\":\"output\",\"data\":\"<base64>\"}` (the first message the recent output, maybe empty), `{\"type\":\"error\",\"message\":\"...\"}` when input or a resize failed, and `{\"type\":\"exit\",\"reason\":\"...\"}` before it closes the socket. A connection that falls too far behind is closed without one (1013), and connects again. A message may hold 64 KiB; the server pings every 25 seconds. A browser's upgrade passes the same origin check as a POST.",
		Responses: map[string]*huma.Response{
			"101": {Description: "Switching to the WebSocket protocol."},
		},
	})
}
