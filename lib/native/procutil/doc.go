// Package procutil starts and stops the processes Tendyard runs for an
// agent: the agent itself, and short commands such as a CLI's update or a
// headless draft.
//
// [Start] runs a [Command] in its own process group, with pipes the
// caller owns, so stopping the agent also stops what it started (MCP
// servers, the commands its tools run). Whatever ends the agent, the
// group then gets SIGTERM and, [GroupGrace] (2 s) later, SIGKILL, until
// it is gone. Stderr is logged at debug level and its end kept for error
// messages ([WithStderr]). [Stop] closes stdin, then sends SIGTERM after
// 3 s and SIGKILL 2 s later. [Output], [CombinedOutput] and
// [OutputStderr] run a command to completion, bounded by a context and an
// output size. A process that exited may keep its output open through a
// child for at most [OutputGrace] (2 s).
//
// Outside Unix there are no process groups and no SIGTERM: stopping kills
// the process, and what it started is left alone.
//
// The native adapters (through agentio.Host), lib/gitdraft, cmd/server
// and internal/protorecord use it. [Process] and [StartFunc] let tests
// replace the process.
package procutil
