// Package webhook sends a Tendyard instance's webhook events (--webhook-url, PUT
// /webhook): Dispatcher queues, signs and delivers them, with retries,
// heartbeats and the {ip} in the public URL; Observe turns the
// conversation's events, read from a convstate.EventEmitter like an /events
// client, into task, request, message and tool events. lib/httpapi wires it
// to the emitter, serves its configuration and checks it with [Check].
//
// [Dispatcher] delivers one event at a time from a queue of 1024, signed
// with --webhook-secret (instanceapi.SignRequestAt, so a retry keeps the
// time the event was made), retrying with writeretry.Backoff up to 30 s
// between attempts. It sends instance.started, a heartbeat (every 60 s by
// default) and instance.stopped, which shutdown waits for at most 2 s.
// Queuing never blocks, so the emitter queues run.status_changed under its
// lock ([Dispatcher.StatusChanged]).
//
// {ip} in the public URL is the source address of the route to the
// receiver (netaddr.Resolver). [Dispatcher.RefreshIP] looks it up outside
// any lock the events are built under: before the first event, after a
// configuration change, before every heartbeat and every 30 s. The events,
// the summary and the registry entry read the last address found
// ([Dispatcher.Instance]).
//
// [Dispatcher.SendsToHub] says the webhook goes to a hub (signed, with
// instance.* events); [Dispatcher.Deliver] sends one event at once,
// outside the queue, and returns the answer: lib/httpapi sends its
// insights.batch, tasks.batch and git.repos that way, whatever the events chosen, and
// reads whether the hub takes them.
//
// [Dispatcher.Observe] runs an observer only while the webhook sends one of
// the conversation's events (a hub's webhook sends only instance.*). The
// observer subscribes through [Source] and resumes from the seq it got to
// when the emitter ends a subscription. It doesn't send what the emitter
// held when it subscribed. It keeps only how far it got, the open requests,
// and at most 64 tool calls waiting for a result.
package webhook
