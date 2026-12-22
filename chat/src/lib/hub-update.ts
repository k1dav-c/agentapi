// Updating the AgentAPIs from the hub: what an instance's summary says of
// updates through its API (POST /update), what its ⋯ menu, its chip and
// the Versions card offer, and the requests, which go through the hub's
// proxy with the instance's token. It is one of the hub's Updatables
// (lib/hub-updatable.ts), as the agent's CLI is.

import {displayName, type HubInstance, type InstanceUpdate} from "./hub";
import {currentSummary, olderThanHub} from "./hub-version";
import type {Fetcher} from "./http";
import {
  NO_REASON,
  cancelInit,
  cantReason,
  count,
  proxiedURL,
  sendUpdate,
  sentences,
  sortByAction,
  updateInit,
  type CantReason,
  type Updatable,
  type UpdatableAction,
  type UpdatableBadge,
  type UpdateWhen,
} from "./hub-updatable";

export type {UpdateWhen} from "./hub-updatable";

// The config file lines the hub suggests for a machine: the first lets the
// hub update its AgentAPIs, the second keeps each one's conversation across
// a restart.
export const ALLOW_UPDATE_LINE = "allow-update: true";
export const STATE_DB_LINE = "state-db: ~/.agentapi/state/{port}.db";

// liveUpdate is the update an instance's summary reports, while the hub
// follows it.
function liveUpdate(instance: HubInstance): InstanceUpdate | undefined {
  if (instance.connection !== "connected" || !currentSummary(instance)) return undefined;
  return instance.summary?.update ?? undefined;
}

// UpdateAction is what an instance's ⋯ menu offers for its update: busy
// while it checks, downloads or restarts; blocked while it can't replace
// its binary.
export type UpdateAction = UpdatableAction<InstanceUpdate>;

// updateAction is none for an instance the hub doesn't follow now, and for
// an AgentAPI from before updates through the API: the Versions card says
// how to update those by hand.
export function updateAction(instance: HubInstance): UpdateAction | undefined {
  const update = liveUpdate(instance);
  if (!update) return undefined;
  if (!update.allowed) return {kind: "off"};
  if (update.blocked) return {kind: "blocked", ...setupCommand(update.blocked)};
  switch (update.state) {
    case "idle":
      return {kind: "update"};
    case "failed":
      return {kind: "update", failed: update.error || NO_REASON};
    case "waiting":
      return {kind: "cancel", update};
    default:
      return {kind: "busy", update};
  }
}

// setupCommand splits blocked, which says why an AgentAPI can't replace its
// binary and how to fix that once, into the reason and the command to run:
// the one in backquotes, else the text from its mkdir -p to the end of the
// sentence.
export function setupCommand(blocked: string): {reason: string; command?: string} {
  const text = blocked.trim();
  for (const quoted of text.matchAll(/`([^`]+)`/g)) {
    if (/mkdir|ln -s|&&/.test(quoted[1])) return split(text, quoted.index, quoted.index + quoted[0].length, quoted[1]);
  }
  const start = text.search(/\bmkdir -p\s/);
  if (start < 0) return {reason: text};
  const end = text.slice(start).search(/\.(\s+[A-Z]|\s*$)/);
  const stop = end < 0 ? text.length : start + end;
  return split(text, start, stop, text.slice(start, stop));
}

// split takes the command out of text; a short lead-in that ends in a colon
// ("once:", "Run once:") goes with it.
function split(text: string, start: number, stop: number, command: string): {reason: string; command: string} {
  const before = text
    .slice(0, start)
    .replace(/(^|([.;])\s+)[^.;:]{0,30}:\s*$/, "$2")
    .replace(/\s+/g, " ")
    .replace(/[\s:;,–—-]+$/, "");
  const after = text.slice(stop).replace(/^[\s.]+/, "").trim();
  const reason = before && after ? `${before}${/[.!?]$/.test(before) ? "" : "."} ${after}` : before || after;
  return {reason, command: command.trim()};
}

// shownUpdate is the update an instance's chip shows: one under way or one
// that failed, of the run the hub follows. A restarting one stays while the
// hub reconnects; the new run has none under way.
export function shownUpdate(instance: HubInstance): InstanceUpdate | undefined {
  const update = instance.summary?.update;
  if (!update || update.state === "idle" || !currentSummary(instance)) return undefined;
  if (instance.connection === "connected") return update;
  return instance.connection === "connecting" && update.state === "restarting" ? update : undefined;
}

// UpdateBadge is what an update's chip says; an AgentAPI's update is never
// done, as it restarts into the new release.
export type UpdateBadge = UpdatableBadge & {tone: Exclude<UpdatableBadge["tone"], "done">};

export function updateBadge(update: InstanceUpdate): UpdateBadge {
  const target = update.target ? `v${update.target}` : "";
  switch (update.state) {
    case "checking":
      return {label: "Checking for update", short: "Updating", title: "Updating Tendyard: checking for the latest release", tone: "working"};
    case "downloading":
      return {
        label: target ? `Downloading ${target}` : "Downloading update",
        short: "Updating",
        title: `Updating Tendyard: downloading ${target || "the latest release"}`,
        tone: "working",
      };
    case "waiting":
      return {
        label: "Update waits for the task",
        short: "Update waits",
        title: `Updating Tendyard${target ? ` to ${target}` : ""} once the agent is idle: its task finished, nothing waiting for an answer`,
        tone: "waiting",
      };
    case "restarting":
      return {label: target ? `Restarting into ${target}` : "Restarting", short: "Restarting", title: `Updating Tendyard: restarting into ${target || "the new release"}`, tone: "working"};
    case "failed":
      return {label: "Update failed", short: "Update failed", title: update.error ? `The Tendyard update failed: ${update.error}` : "The Tendyard update failed", tone: "fault"};
    default:
      return {label: "Updating", short: "Updating", title: `Updating Tendyard: ${update.state}`, tone: "working"};
  }
}

// updateURL is an instance's /update, through the hub's proxy.
export function updateURL(root: string, id: string): string {
  return proxiedURL(root, id, "/update");
}

// updateRequest asks an instance to update; cancelRequest cancels an update
// that waits for the agent to be idle.
export const updateRequest = updateInit;
export const cancelRequest = cancelInit;

// UpdateAnswer is what an instance answered: the state its update is in
// (upToDate: it runs the latest release already), or why it refused (403:
// updates are off; 409: blocked, or restarting already); status 0 when
// nothing answered.
export type UpdateAnswer = {ok: true; state: string; target?: string; upToDate: boolean} | {ok: false; status: number; error: string};

export function requestUpdate(root: string, id: string, when: UpdateWhen, fetcher: Fetcher = fetch): Promise<UpdateAnswer> {
  return send(fetcher, updateURL(root, id), updateRequest(when));
}

export function cancelUpdate(root: string, id: string, fetcher: Fetcher = fetch): Promise<UpdateAnswer> {
  return send(fetcher, updateURL(root, id), cancelRequest());
}

// An answer's body: the update's state. A refusal is huma's error, or the
// hub's own (its proxy, the session).
interface AnswerBody {
  state?: string;
  target?: string;
  up_to_date?: boolean;
}

function send(fetcher: Fetcher, url: string, init: RequestInit): Promise<UpdateAnswer> {
  return sendUpdate(fetcher, url, init, (value) => {
    const body = value as AnswerBody | null;
    return {state: body?.state || "idle", target: body?.target || undefined, upToDate: body?.up_to_date === true};
  });
}

// OlderUpdates sorts the instances older than the hub by what the Versions
// card can do for them.
export interface OlderUpdates {
  // targets can update from here now.
  targets: HubInstance[];
  // updating have an update under way.
  updating: HubInstance[];
  // The others can't: their machine needs a one-time setup (blocked), has
  // updates through the API off, or they run an AgentAPI from before them.
  blocked: HubInstance[];
  off: HubInstance[];
  unsupported: HubInstance[];
}

export function olderUpdates(instances: Iterable<HubInstance>, hubVersion: string | undefined): OlderUpdates {
  const older = [...instances].filter((instance) => olderThanHub(instance, hubVersion));
  return sortByAction(older, updateAction, (action) => bucket[action?.kind ?? "none"], {targets: [], updating: [], blocked: [], off: [], unsupported: []});
}

const bucket: Record<UpdateAction["kind"] | "none", keyof OlderUpdates> = {
  none: "unsupported",
  off: "off",
  blocked: "blocked",
  update: "targets",
  cancel: "updating",
  busy: "updating",
};

// UpdateResults is what the instances asked to update answered.
export interface UpdateResults {
  asked: HubInstance[];
  upToDate: HubInstance[];
  // refused: each with what it said and its answer's status (0: none).
  refused: {instance: HubInstance; error: string; status: number}[];
}

// requestUpdates asks each instance to update once its agent is idle, all
// at once: the AgentAPIs of one machine take turns themselves.
export async function requestUpdates(root: string, instances: HubInstance[], fetcher: Fetcher = fetch): Promise<UpdateResults> {
  const answers = await Promise.all(instances.map((instance) => requestUpdate(root, instance.id, "idle", fetcher)));
  const results: UpdateResults = {asked: [], upToDate: [], refused: []};
  answers.forEach((answer, i) => {
    if (!answer.ok) results.refused.push({instance: instances[i], error: answer.error, status: answer.status});
    else if (answer.upToDate) results.upToDate.push(instances[i]);
    else results.asked.push(instances[i]);
  });
  return results;
}

export interface CantUpdate {
  // reasons: why some can't, each with the machines it names.
  reasons: CantReason[];
  // fix: where to look for the fix, or "".
  fix: string;
}

// cantUpdate says which older instances the hub can't update, and why; no
// reasons when it can update them all. The page names the machines in
// elements of their own.
export function cantUpdate(older: OlderUpdates): CantUpdate {
  const reasons = [
    cantReason(older.blocked, (n) => `${count(n, "needs", "need")} a one-time setup`),
    cantReason(older.off, (n) => `${count(n, "has", "have")} updates from the hub off`),
    cantReason(older.unsupported, (n) => `${count(n, "runs", "run")} a version from before updates from the hub`, false),
  ].filter((reason) => reason !== false);
  const fix = older.blocked.length + older.off.length > 0 ? "The ⋯ menu of each agent says how to fix its machine." : "";
  return {reasons, fix};
}

// cantUpdateText is cantUpdate as one sentence; "" when the hub can update
// them all.
export function cantUpdateText(older: OlderUpdates): string {
  const {reasons, fix} = cantUpdate(older);
  if (reasons.length === 0) return "";
  const named = reasons.map(({text, hosts}) => (hosts.length > 0 ? `${text} (${hosts.join(", ")})` : text));
  return `Can't update from here: ${named.join("; ")}.${fix ? ` ${fix}` : ""}`;
}

// startsFresh: the instance's agent starts a new session after a restart.
// Without a state DB, AgentAPIs that keep the session say so
// (keeps_session); earlier ones don't.
export function startsFresh(update: InstanceUpdate | null | undefined): boolean {
  return !update?.keeps_conversation && !update?.keeps_session;
}

// confirmText asks before the hub asks targets to update.
export function confirmText(targets: HubInstance[]): string {
  const fresh = targets.filter((instance) => instance.summary?.update && startsFresh(instance.summary.update)).length;
  const ask = `Update ${count(targets.length, "agent", "agents")} once each one's task ends?`;
  if (fresh === 0) return ask;
  return `${ask} ${count(fresh, "runs", "run")} without a state DB, so ${fresh === 1 ? "its conversation starts" : "their conversations start"} fresh after the restart.`;
}

// resultsText says what the instances asked to update answered.
export function resultsText(results: UpdateResults): string {
  return sentences([
    results.asked.length > 0 && `Asked ${count(results.asked.length, "agent", "agents")} to update; each restarts once its task ends`,
    results.upToDate.length > 0 && `${count(results.upToDate.length, "runs", "run")} the latest release already`,
    results.refused.length > 0 && `${results.refused.length} refused`,
  ]);
}

// tendyard is the AgentAPI's own update as one of the hub's Updatables.
export const tendyard: Updatable<InstanceUpdate> = {
  name: () => "Tendyard",
  action: updateAction,
  badge: (update) => updateBadge(update),
  request: (root, id, when) => requestUpdate(root, id, when),
  cancel: (root, id) => cancelUpdate(root, id),
};

// upToDateText is what the hub says of an instance that runs the latest
// release already.
export function upToDateText(instance: HubInstance): string {
  return `${displayName(instance)} runs the latest release already`;
}
