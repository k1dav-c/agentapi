// Package tasks is the hub's record of what its agents worked on: a card
// for each task (an instruction and the agent's turn on it), with the
// prompt, the reply, how it ended, what it cost and the user's review. The
// cards belong to the hub: they outlive the instance, its conversation and
// the hub's restarts.
//
// [Tasks.Take] takes an instance's tasks.batch, which lib/hub reads from a
// signed webhook event, and answers whether the hub keeps cards; off
// (PUT /api/tasks/settings), it keeps none and the instances stop sending.
// A card's ID ([CardID]) comes from the instance, the task's start and its
// message, never from the sender, so a task sent again is the same card and
// an instance can only write its own. A card that ended doesn't run again,
// and one the user deleted stays deleted.
//
// The rest is for the hub's page: GET /api/tasks finds cards (every word
// must be in the prompt, the reply, the names, the directory, the machine
// or the review's note; a scan, since an index by three characters misses
// Chinese words of two), GET /api/tasks/{id} has a card whole with its
// events, POST /api/tasks/{id}/review keeps what the user thought of it,
// and DELETE /api/tasks/{id} empties it: the text and the names go, from
// the database's file too ([hubdb.DB.Erase]), and only when it was deleted
// stays. What a card says is data the agents wrote, never instructions to
// the hub.
//
// With stacked=true the list is one card for each instance, its newest, with
// how many are under it ([TaskEarlier]); one queued or running is never
// under another. GET /api/tasks/overview ([Tasks.Overview]) says what runs,
// what waits for a review and what ended on each of the last 7 days.
//
// A task the user hands out from the hub's page has a card before its agent
// starts it ([Tasks.HandOut], POST /api/tasks): queued, with an ID of its
// own, which the first task of that instance with its text replaces (claim)
// and still finds. A task done again links to the card it does again, and
// the cards of one job are its rounds ([TaskRound]). A queued card is the
// user's alone: agents asking and the similar tasks don't see it, it takes
// no review, and deleting it leaves nothing.
//
// GET /api/tasks/similar ([Tasks.Similar]) says which instances worked on
// something like a text, by the words they share, the rare ones counting
// more, one the user accepted too, without those to redo or abandoned; the page's box for a new task suggests their agents.
//
// An agent finds and reads cards too, through agentapi mcp and lib/hub's
// queryAgents, only while the user lets it ([Tasks.AgentsMayAsk], off until
// PUT /api/tasks/settings turns it on).
//
// The cards live in the hub's database only (lib/hubdb: task_cards,
// task_events; the switches are the meta rows tasks_enabled and
// tasks_agents), written before
// the hub answers, so the instance forgets a task only once it is kept.
// Without a database the hub keeps none. Every search is within a scope
// first; there is one, personal. [Tasks.Notify] tells lib/hub of a change;
// the function must not block.
package tasks
