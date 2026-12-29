// Package logins is the login tokens the hub gives its machines: a token
// for Claude Code or Codex the user enters once, with the machines that get
// it, none unless they pick them. The Tendyard instances on those machines
// get it through POST /api/logins/sync, which lib/hub serves with
// [Service.For]; lib/hublogin says when an agent uses it.
//
// [Service.Mount] adds the routes for signed-in browsers: GET and POST
// /api/logins, PUT and DELETE /api/logins/{id}. Tokens are write-only: no
// answer has one. A machine gets one token per agent, so a token for a
// machine that has another of the same agent is refused with 409. Only a
// machine with a key of its own can be picked or answered: any machine with
// the shared secret could ask as another one. A machine whose key is
// revoked loses its tokens ([Service.Forget]), so one that joins again under
// its name gets none unasked. A token past its last day isn't given.
//
// [Service.Notify] tells of every change; the browsers' stream then sends
// [Service.State], which the page's reminder before a token expires comes
// from.
//
// The tokens are a document of the hub's database (lib/hubdb), written at
// once, as the model providers' keys are. Which machine took which token,
// and when, is kept in memory. Service.mu guards everything; it is held
// while the document is written and while HasKey takes the machine keys'
// lock, and nothing else is locked under it. [Service] takes the database, a clock and what says a
// machine has a key, not the hub.
package logins
