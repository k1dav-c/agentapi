// Package hub is agentapi hub serve: a server that watches many Tendyard
// instances. Instances join it with their webhook (agentapi hub join); a
// browser signs in, gets every instance and its changes from one event
// stream, and opens any instance's chat through the hub, which adds the
// instance's API token. The browser never holds an instance's token or
// reaches the instance itself.
//
// The hub builds on lib/instanceapi and lib/httpmw, never on the server
// (lib/httpapi, lib/native). The usage history (lib/hub/usage), the
// Activity card and year in review that read it (lib/hub/activity), the
// accounts' usage limits (lib/hub/limits), the protocol drift the
// instances reported (lib/hub/fleetdrift), the insights the pages and
// instances recorded (lib/hub/insights), the task cards (lib/hub/tasks), the git
// repositories the instances reported (lib/hub/repos), the
// model providers (lib/hub/providers), the login tokens (lib/hub/logins) and the machines' keys
// (lib/hub/machinekeys) are subpackages that take the hub's database, a
// clock and what they need of the store, not the [Hub]. parts.go lists
// them once with what the hub drives of each (its work in the background,
// its upkeep, its routes and its closing). The
// issue dispatch (lib/dispatch) is mounted when [Config].Dispatch is set,
// which agentapi hub serve always does. The page is
// chat/src/components/hub-view.tsx, with its logic in chat/src/lib/hub*.ts.
//
// # Instances
//
// An instance's signed instance.* events at POST /hooks add it and move it
// (webhook.go). Its insights.batch goes to lib/hub/insights, answered with
// whether the hub takes insights (receiveInsights), and its tasks.batch to
// lib/hub/tasks the same way (receiveTasks); its git.repos to lib/hub/repos
// (receiveRepos), 404 until the hub knows the instance. An agent on a joined machine
// asks for the cards at POST /api/agents/query (agent_query.go). The hub then follows its GET /events?only=summary
// (watch.go). An event must name its run (server_id). It moves an instance
// only when the hub finds its URL dead (it failed past the connect grace,
// or another Tendyard answers there), never one the hub is connected or
// connecting to, and never one added by hand (POST /api/instances).
//
// The store (store.go) keeps the instances, the hub's settings (the
// favorite prompts) and when the hub saw each instance working (work.go,
// the spans of the last 7 days). It is a state machine: a change records
// typed changes under the store's lock and hands them to the subscribers
// after it unlocks, in order (changes.go). The subscribers are the usage
// history (usage_follow.go, which also reads a scope's days before the hub
// recorded it, or while it missed it, from its instance's GET
// /spend/history; a summary's spend reaches it at least once an hour, so
// it knows when it last heard of each scope), the usage
// limits (limits_follow.go), the protocol drift (drift_follow.go), the dispatch's sightings (sightings.go), the push
// notifier (push_notify.go) and the browsers' streams (events.go). A
// subscriber may call back into the store. One upkeep ticker in [Hub.Run]
// (maintain) has each part do its own: it refreshes the work times and the machines that went offline,
// prunes the drift, and on each new hour tells the browsers' topics.
//
// The page's cards follow the browsers' stream instead of a timer
// (live.go, whose newLiveTopics lists the topics): the hub's parts call a
// function (Notify) after a change their answers show, which pokes a topic
// without blocking; each topic's goroutine broadcasts at once after a
// quiet interval, then at most once per interval (2 s to a minute), the
// changes meanwhile as one; each stream sends the topic's event. The
// limits, usage and activity events only say so, and the page reads again.
// The drift event is the drift itself, marshalled once per change; the
// insights and tasks events say whether the hub takes insights and keeps
// task cards (the first also tells the page whether to send its own),
// besides that they changed; the logins event has the login tokens with a
// last day. Each stream sends them all at first: a page knows the hub
// sends them, and one that reconnects reads what it missed.
// The usage history also takes each launcher's report of its machine
// (usage_report.go, POST /api/usage/report), signed with the machine's own
// key, with the scopes the connected instances report (liveScopes).
//
// # Persistence
//
// Everything the hub keeps is in one SQLite database (lib/hubdb) next to
// --state, named after it ([DatabasePath]: hub.db for the default
// instances.json, <name>.db for <name>.json). [OpenStorage] refuses to start
// a new database next to the JSON files of a hub before 5.17, or next to
// the hub.db of a 5.17 hub with another --state (checkLegacyFiles). Each
// part (the store, the usage history, the dispatch's counts, the usage limits, the
// protocol drift, the insights, the task cards, the git repositories, the delivery IDs, push,
// the dispatch)
// marks what changed and lib/hubdb writes them together.
//
// With [StorageOptions].Backup (agentapi hub serve sets it unless
// --backup-interval is 0), [Hub.Run] snapshots the database when it starts
// and every interval, into backups next to it by default (hubdb.Backups).
// The browsers' stream sends how that goes (the backup event, backup.go)
// at first and after each snapshot; the Inbox warns while it fails.
// agentapi hub restore (cmd/hub) puts a snapshot back with hubdb.Restore.
//
// # Locking
//
// Each part has its own lock. The store's lock (store.mu) is never held
// while subscribers run. Hub.watchMu may be taken before the store's lock
// (unwatchStopped), never inside a store update.
//
// # Trust
//
// Requests signed instead of sent with a session (/hooks, POST
// /api/providers/sync and /api/logins/sync, a launcher's token request, a
// key's rotation) are checked with the key of the machine they claim
// (signed.go, with lib/hub/machinekeys, [Config].Machines): an event's
// instance (instanceapi.ClaimedMachine), the sync's machine, the token
// request's hostname. A machine without a key of its own may sign with the
// shared secret ([Config].Secret) unless [Config].RefuseSharedSecret. An
// event for an instance the hub knows on another machine is refused
// (receiveWebhook), and so is a launcher's event that describes another
// machine. The syncs' answers are sealed with the key that signed them;
// the login tokens go only to a machine that signed with its own.
// machines_api.go has the machines' routes: enroll (a join code), rotate,
// and the signed-in list, join codes and revoke; own_key.go moves a machine
// off the shared secret through one of its instances, all of them at one
// address and new enough. Each webhook delivery ID
// is taken once while its signature holds, and the IDs survive a restart.
// These routes get 10 seconds to send their body (boundBodyRead).
//
// The hub sends an instance's token only to a URL from a signed event or
// one a signed-in user added (tokenFor: the instance's own token, its
// dispatch job's launcher token, else --instance-token). An instance URL
// must be http or https without credentials, a query or a fragment, and
// never link-local; loopback needs --allow-loopback-instances
// (instance_url.go, through lib/netguard). It is checked when an event
// names it, before every request (checkInstanceURL), and at every
// connection by the default client, which follows no redirect.
//
// Browsers sign in with the hub token for an HttpOnly, SameSite=Lax cookie
// signed with the token and the sessions' epoch, refused after 30 days
// (session.go). POST /api/session/revoke-all moves the epoch on and ends
// every session (session_epoch.go). Wrong tokens count per client address
// (an IPv6 /64): 10 in 10 minutes get 429 (signin_limit.go). Browser routes
// pass the Host check (--allowed-hosts) and cross-origin protection.
//
// The proxy (/i/{id}/..., proxy.go) forwards only to an instance it is
// connected to. It drops the browser's cookies, Authorization, Origin,
// Referer and Sec-Fetch-* headers and the instance's Set-Cookie, marks
// every answer Content-Security-Policy: sandbox, and refuses changes to an
// instance's webhook. Web Push goes only to the browsers' push services
// and --push-service-hosts (checkPushService).
//
// make gen writes the wire types to hub-schema.json ([Schema], schema.go);
// the page's types come from it.
package hub
