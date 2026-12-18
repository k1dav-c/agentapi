// Package demo is a native.Adapter that simulates an agent without running
// one, for developing and testing clients such as the chat UI. Run it with
//
//	agentapi server --type native-demo -- native-demo
//
// Every turn streams a thinking block, runs a tool and streams a reply.
// Words in the message open requests the way a real agent would:
//
//   - "approve": a tool call that needs approval (allow, always allow, or
//     deny with feedback)
//   - "ask": a question request with a single-select, a multi-select and a
//     free-text question ("secret" adds a masked one)
//   - "plan": a plan to approve or reject with feedback
//   - "long": a turn that keeps working for about half a minute, to try
//     steering, interrupting and the queue
//   - "login": the agent loses its login (Sink.LoginRequired). The next
//     start (Check again, POST /login/retry) still finds no login, so the
//     conversation waits and tries again by itself; the start after that
//     works.
//   - "limit": the account reaches its 5-hour limit, which stops the turn
//     (native.StopReasonLimited) until it resets in three hours, after the
//     requests the message opens
//   - "gateway": the API's gateway answers 502 Bad Gateway after the
//     requests the message opens, which fails the turn
//     (native.StopReasonTransient): Tendyard tries it again later
//   - "cold": the turn leaves a large context whose prompt cache already
//     expired, as after an hour away
//   - "delegate": the agent hands a task to a subagent with Claude Code's
//     Agent tool
//   - "drift": the agent sends a notification of an unknown type and a
//     field of another type, as a changed CLI would: protocol drift,
//     which shows in the summary, GET /drift and on the hub (as CLI
//     version DriftVersion)
//   - "crash": the agent's process exits with an error mid-turn. Tendyard
//     starts it again on its session.
//   - "crashloop": the same, and the session can't be resumed any more:
//     every start that resumes it fails, so Tendyard gives up after its
//     attempts. A restart starts a new session that works.
//
// The demo runs as any agent type. With --type claude, codex or pi,
// Tendyard reads that agent's session logs for it: its earlier sessions
// and its subagents show what logs are in the agent's directories (the
// screenshot script writes some).
//
// Its settings can change (native.Configurable): in the ask permission
// mode every turn's first command needs approval, and in the plan mode
// every turn ends with a plan, whose approval switches to bypass. Every
// turn reports a growing, simulated context and rate limit usage. Its
// adapter calls the Sink from more than one goroutine, through
// native.SerialSink.
package demo
