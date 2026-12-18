// Command record records protocol fixtures for the native adapters' replay
// tests: it drives each adapter (lib/native/claude, codex, pi, agy) against
// the real, logged-in CLI through a few cheap scenarios, records the
// stdin/stdout exchange with protorecord.Recorder (a tee around the
// adapter's StartProcess; no production flag is involved), scrubs it, and
// writes lib/native/<agent>/testdata/recorded/<scenario>.ndjson.
//
//	go run ./internal/protorecord/record [-agents claude,codex,pi,agy] [-scenarios plain,...] [-root .]
//
// The -list flag only prints each agent's setting options, and -rescrub
// scrubs the fixtures already recorded again (after the scrubber changed).
// make record-fixtures runs it; AGENTS= and SCENARIOS= narrow it. It needs
// the CLIs on PATH (or -bin claude=/path/to/claude) and signed in; it never
// logs one in, and skips an agent whose CLI is missing or whose adapter
// reports a login is needed. The scenarios run in a scratch project under
// the system's temporary directory, with the cheapest model each CLI
// offers:
//
//   - plain: one short turn.
//   - approval: a shell command in ask mode, approved (not Pi, which has
//     no ask mode).
//   - interrupt: a long answer, interrupted once the reply started.
//   - settings: a turn, a model change in the session, another turn.
//   - resume: a turn, the adapter closed, a new one that resumes the
//     session for a second turn.
//
// The CLIs write their own session logs as they always do
// (~/.claude/projects/<scratch>, ~/.codex/sessions, ~/.pi/agent/sessions,
// agy's conversations); the command prints the session refs it saw so they
// can be removed. A fixture is written only if protorecord.Check finds no
// secret or personal data in it after scrubbing. A nightly job can run it
// and compare the new fixtures' replay with the adapter: a protocol change
// shows as a replay test that fails, or as drift warnings, which the
// command prints.
package main
