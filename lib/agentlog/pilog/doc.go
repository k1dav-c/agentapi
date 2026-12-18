// Package pilog reads Pi's session logs: the rich messages, timeline
// events, prompts, session name and model calls their records hold, and
// where Pi keeps them.
//
// [SessionsDir] finds a working directory's sessions the way Pi does:
// --session-dir, else $PI_CODING_AGENT_SESSION_DIR, else the sessionDir
// setting, else a directory under the agent directory named after the
// working directory ([SessionDirName]). The first line is the
// [SessionHeader].
//
// Pi writes complete messages, so [Parser] has nothing pending to flush.
// [EventParser.MessageEvents] gives the timeline events of messages the pi
// adapter parsed itself. [Namer] follows /name (session_info records).
// [Calls] reads each assistant message's usage and Pi's own cost, and the
// usage of the calls Pi makes outside the conversation to keep the prompt
// cache warm.
//
// Parsers, namers and call readers keep one log's state and are not safe for
// concurrent use.
//
// Users: lib/native/pi, lib/sessions.
package pilog
