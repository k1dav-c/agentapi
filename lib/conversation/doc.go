// Package conversation holds the conversation's messages and status, and
// the interface the agent's conversation (lib/native) reports its changes
// to; the state database (lib/statedb) and the session logs (lib/sessions)
// use its messages. It is imported as conv.
//
// A [Message]'s ID is its position. [Emitter] is what lib/native reports
// messages, status and errors to; lib/convstate's EventEmitter implements
// it.
package conversation
