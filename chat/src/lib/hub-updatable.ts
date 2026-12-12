// What the hub updates on an instance through its proxy, in one model: the
// AgentAPI itself (lib/hub-update.ts: POST /update) and the agent's CLI
// (lib/agent-cli.ts: POST /agent/update). Each is an Updatable, an adapter
// that says what the instance's summary offers (its action), how its update
// under way reads (its badge) and how to ask for one or cancel it; the
// row's menu item, the dialog and the Versions card's parts take one
// (components/hub/updatable.tsx).

import type {HubInstance} from "./hub";
import {ApiError, call, jsonInit, type Fetcher} from "./http";

// When the update restarts: once the agent is idle (the task finished and
// nothing waits for an answer), or now, which interrupts the task.
export type UpdateWhen = "idle" | "now";

// UpdatableAction is what an instance's ⋯ menu offers for an update.
export type UpdatableAction<U> =
  // The update; failed says why the last attempt failed.
  | {kind: "update"; failed?: string}
  // One waits for the agent to be idle: it can be cancelled.
  | {kind: "cancel"; update: U}
  // One is under way.
  | {kind: "busy"; update: U}
  // It can't update until a one-time setup on its machine: why, and the
  // command to run there.
  | {kind: "blocked"; reason: string; command?: string}
  // Updates from clients are off on its machine (--allow-update).
  | {kind: "off"};

// UpdatableBadge is what an update's chip says: a label, a shorter one for
// a phone's bar, the whole of it for a tooltip and screen readers, and its
// tone.
export interface UpdatableBadge {
  label: string;
  short: string;
  title: string;
  tone: "working" | "waiting" | "done" | "fault";
}

// The reason a failed update gives when it gives none.
export const NO_REASON = "It didn't say why.";

// A request the instance (or the hub) refused: status 0 when nothing
// answered.
export type Refused = {ok: false; status: number; error: string};

// UpdatableAnswer is what an instance answered a request for an update:
// upToDate when it runs the latest release already.
export type UpdatableAnswer = {ok: true; upToDate: boolean} | Refused;

// Updatable is one thing the hub updates on its instances.
export interface Updatable<U> {
  // name names the thing on instance: "Tendyard", "Claude Code".
  name(instance: HubInstance): string;
  // action is none while the hub can't offer one: it doesn't follow the
  // instance now, or the instance can't take this update.
  action(instance: HubInstance): UpdatableAction<U> | undefined;
  badge(update: U, instance: HubInstance): UpdatableBadge;
  request(root: string, id: string, when: UpdateWhen): Promise<UpdatableAnswer>;
  cancel(root: string, id: string): Promise<{ok: true} | Refused>;
}

// proxiedURL is path of the instance id, through the hub's proxy.
export function proxiedURL(root: string, id: string, path: string): string {
  return `${root}/i/${encodeURIComponent(id)}${path}`;
}

// updateInit asks for an update; cancelInit cancels one that waits for the
// agent to be idle.
export function updateInit(when: UpdateWhen): RequestInit {
  return {...jsonInit("POST", {when}), credentials: "same-origin"};
}

export function cancelInit(): RequestInit {
  return {method: "DELETE", credentials: "same-origin"};
}

// sendUpdate sends a request of an update and reads its answer's body with
// read; refusal words a refusal (the instance's error, or the hub's: its
// proxy, the session).
export async function sendUpdate<T extends object>(
  fetcher: Fetcher,
  url: string,
  init: RequestInit,
  read: (body: unknown) => T,
  refusal: (status: number, message: string) => string = (_, message) => message,
): Promise<({ok: true} & T) | Refused> {
  let response: Response;
  try {
    response = await call(fetcher, url, init, {unanswered: "The hub didn't answer.", refused: (status) => `It answered ${status}.`});
  } catch (error) {
    const {status, message} = error as ApiError;
    return {ok: false, status, error: refusal(status, message)};
  }
  return {ok: true, ...read(await response.json().catch(() => null))};
}

// sortByAction puts each instance in the bucket its action goes to (none:
// left out).
export function sortByAction<A extends {kind: string}, B extends string>(
  instances: Iterable<HubInstance>,
  action: (instance: HubInstance) => A | undefined,
  bucket: (action: A | undefined) => B | undefined,
  buckets: Record<B, HubInstance[]>,
): Record<B, HubInstance[]> {
  for (const instance of instances) {
    const into = bucket(action(instance));
    if (into !== undefined) buckets[into].push(instance);
  }
  return buckets;
}

// machines names the hosts of instances, each once, sorted.
export function machines(instances: HubInstance[]): string[] {
  return [...new Set(instances.map((instance) => instance.hostname ?? "").filter(Boolean))].sort((a, b) => a.localeCompare(b));
}

// count is n with the word that goes with it: "1 agent", "2 agents", "1
// needs", "2 need".
export function count(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`;
}

// A reason some older instances can't update, with the machines it names
// (the page names them in elements of their own).
export interface CantReason {
  text: string;
  hosts: string[];
}

// cantReason is a reason for instances, false when there are none.
export function cantReason(instances: HubInstance[], text: (n: number) => string, named = true): CantReason | false {
  return instances.length > 0 && {text: text(instances.length), hosts: named ? machines(instances) : []};
}

// sentences joins the parts that apply into sentences; "" when none do.
export function sentences(parts: (string | false)[]): string {
  const said = parts.filter(Boolean);
  return said.length > 0 ? `${said.join(". ")}.` : "";
}
