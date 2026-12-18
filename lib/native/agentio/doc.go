// Package agentio is the plumbing the native adapters share to run their
// agent process and talk to it over JSON lines.
//
//   - [Host] starts the process (unless the adapter was closed first),
//     hands its output line by line to one loop goroutine with the
//     functions posted to it and one timer, records the exit and stops
//     the process, interrupting a running turn first ([InterruptGrace],
//     3 s). The loop goroutine is the one that calls the Sink. The
//     process counts as exited once it is gone and the loop handled its
//     output, or procutil.OutputGrace after it is gone.
//   - [Writer] writes records to the agent's stdin; [Calls] matches the
//     agent's responses to the requests waiting for them, and fails them
//     all once the output ends. [Answer] tracks where the answer to one
//     of the agent's requests stands, so it goes out at most once.
//   - [Decode] and [Drift] read records leniently: a field whose type
//     changed is left out rather than the record. Unknown records,
//     changed fields and undecodable lines go to the server's lib/drift
//     collector (the summary's drift, the hub's Protocol drift card) with
//     the CLI version, and are logged at Warn the first time the server
//     sees each, then at most hourly.
//   - [Throttle] holds back snapshots of a streaming message
//     ([SnapshotInterval], 100 ms); [InterruptDeadline] ends an
//     interrupted turn the agent didn't end within [InterruptTimeout]
//     (10 s) of accepting the interrupt.
//   - [TurnGate] is the turn bookkeeping: whether a turn runs, its number
//     and whether it was interrupted. It has no lock; the adapter keeps
//     it under its own.
//   - [Session] puts these together for an adapter whose agent runs one
//     turn at a time over one process: the pi and agy adapters. It owns
//     the loop, Ready, the start error, the exit and the close; the
//     adapter plugs in its protocol with [SessionHooks].
//
// The claude and codex adapters use Host directly. jsonrpc builds on
// Writer and Calls.
package agentio
