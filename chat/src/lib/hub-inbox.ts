// The hub's inbox: what waits for the user, in the order to go through it.
// First the agents that can't go on without them, those with a question they
// can answer here before a usage limit that only passes, the longest waiting
// first; then the tasks that finished unseen, the latest first.

import {instanceState, type HubInstance} from "./hub";
import {activity} from "./hub-format";
import type {TaskSummary} from "./hub-tasks";

export interface Inbox {
  waiting: HubInstance[];
  finished: HubInstance[];
}

// urgency is where a waiting agent goes: a request, then what its chat
// settles (a login, an exit), then a usage limit.
const urgency = (instance: HubInstance) => {
  const attention = instance.summary?.attention;
  return attention === "request" ? 0 : attention === "limit" ? 2 : 1;
};

export function inboxOf(instances: Iterable<HubInstance>): Inbox {
  const since = (instance: HubInstance) => Date.parse(activity(instance).since ?? "") || 0;
  const waiting: HubInstance[] = [];
  const finished: HubInstance[] = [];
  for (const instance of instances) {
    const state = instanceState(instance);
    if (state === "needs-you") waiting.push(instance);
    else if (state === "unread") finished.push(instance);
  }
  const byID = (a: HubInstance, b: HubInstance) => a.id.localeCompare(b.id);
  return {
    // One that doesn't say since when (a login) goes last.
    waiting: waiting.sort((a, b) => urgency(a) - urgency(b) || (since(a) || Infinity) - (since(b) || Infinity) || byID(a, b)),
    finished: finished.sort((a, b) => since(b) - since(a) || byID(a, b)),
  };
}

// cardOf is the task card of an instance's latest task; none while the hub
// has none (its cards are off, or an instance before 6.6).
export function cardOf(instance: HubInstance, cards: readonly TaskSummary[]): TaskSummary | undefined {
  const task = instance.summary?.task;
  if (!task) return undefined;
  const started = Date.parse(task.started_at);
  // The card keeps the start to the millisecond.
  return cards.find((card) => card.instance === instance.id && card.message_id === task.id && !card.deleted_at && Math.abs(Date.parse(card.started_at) - started) < 2);
}
