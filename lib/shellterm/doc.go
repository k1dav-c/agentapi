// Package shellterm runs a shell in a pseudo-terminal that several clients
// can watch and type into at once, like a shared tmux window. The native
// transport offers it to the chat: its agent has no terminal of its own,
// and a login or a quick command needs one.
//
// A [Terminal] runs one login shell in the agent's working directory. It
// starts when the first client watches ([Terminal.Watch]), keeps running
// while nobody does, and starts again once it exited and someone watches.
// Its output goes to a 256 KiB scrollback (a ring, trimmed at a line
// start) and to each watcher's channel; a watcher 512 chunks behind is
// dropped and reconnects for the scrollback. [Terminal.Write] takes one
// writer at a time; when the program doesn't read and the buffers are
// full it gives up after 10 s with [ErrInputStalled]. [Terminal.Close]
// hangs up and kills the shell's process group after 2 s.
//
// lib/httpapi's terminalAPI serves it as GET /terminal (an event stream),
// POST /terminal/input and /terminal/resize, or all three over the GET
// /terminal/ws WebSocket. It gives the shell the agent's environment
// without Tendyard's variables (procenv.WithoutAgentAPI).
package shellterm
