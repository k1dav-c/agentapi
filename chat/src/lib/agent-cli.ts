// The agent's CLI (Claude Code, Codex, ...) as an AgentAPI reports it: its
// version, whether Tendyard can update it, and how far an update got
// (agent_cli in GET /status and the summary). The chat's Session tab
// updates its own agent (POST /agent/update); the hub updates an
// instance's through its proxy, one at a time for the Versions card: it is
// one of the hub's Updatables (lib/hub-updatable.ts), as Tendyard is.

import {agentInfo} from "./agents";
import {displayName, type HubInstance} from "./hub";
import {currentSummary} from "./hub-version";
import type {Fetcher} from "./http";
import type {components} from "./api-schema";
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
  type Refused,
  type Updatable,
  type UpdatableAction,
  type UpdatableBadge,
} from "./hub-updatable";

// When the agent restarts into the installed CLI: once it is idle (no turn
// runs and nothing waits for an answer), or now, which interrupts the turn.
export type AgentUpdateWhen = components["schemas"]["AgentUpdateWhen"];

// The types below are the server's (AgentCLI, AgentCLIUpdate in
// api-schema.ts) as parseAgentCLI reads them: its state and when stay
// strings, as a newer AgentAPI may add values and an instance the hub
// follows may be older than this page, and an empty error is left out.
type Wire = components["schemas"];

// AgentCLIUpdate is the update asked for since the AgentAPI started:
// updating (the CLI's own update runs), waiting (for the agent to be
// idle), restarting, done (from == to: it was up to date) or failed (error
// says why). to is "" until the installed version is known.
export type AgentCLIUpdate = Omit<Wire["AgentCLIUpdate"], "state" | "when" | "error"> & {state: string; when: string; error?: string};

// AgentCLI: version is "" when the CLI doesn't say (a wrapper,
// native-demo); updatable, the agent has an update command and the
// program is that CLI.
export type AgentCLI = Omit<Wire["AgentCLI"], "$schema" | "update"> & {update?: AgentCLIUpdate};

// Every field of the two, so that a field the server adds fails to
// typecheck until parseAgentCLI reads it (or leaves it out here, on
// purpose).
const cliFields = {version: true, updatable: true, update: true} as const satisfies {[K in keyof Required<AgentCLI>]: true};
const updateFields = {state: true, when: true, from: true, to: true, error: true, at: true} as const satisfies {[K in keyof Required<AgentCLIUpdate>]: true};
void cliFields;
void updateFields;

type Fields = Record<string, unknown>;

function fields(value: unknown): Fields | undefined {
  return value !== null && typeof value === "object" && !Array.isArray(value) ? (value as Fields) : undefined;
}

const text = (value: unknown) => (typeof value === "string" ? value : "");

// parseAgentCLI reads agent_cli as a server sent it: undefined from an
// AgentAPI from before it, or for anything that isn't one.
export function parseAgentCLI(value: unknown): AgentCLI | undefined {
  const cli = fields(value);
  if (!cli) return undefined;
  const update = fields(cli.update);
  return {
    version: text(cli.version).trim(),
    updatable: cli.updatable === true,
    ...(update && text(update.state)
      ? {
          update: {
            state: text(update.state),
            when: text(update.when),
            from: text(update.from),
            to: text(update.to),
            ...(text(update.error) ? {error: text(update.error)} : {}),
            at: text(update.at),
          },
        }
      : {}),
  };
}

// parseCLIVersion reads a CLI's version: dotted numbers with or without a
// leading v, and a pre-release after a hyphen; undefined for anything else.
// The CLIs don't all have three parts.
export function parseCLIVersion(version: string | undefined): {parts: number[]; pre: string} | undefined {
  const match = /^v?(\d+(?:\.\d+)*)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/.exec(version?.trim() ?? "");
  if (!match) return undefined;
  return {parts: match[1].split(".").map(Number), pre: match[2] ?? ""};
}

// compareCLIVersions is below 0 when version a is older than b, above 0
// when it is newer and 0 when they are the same; undefined when either
// isn't a version. A missing part is 0, and a pre-release is older than
// its release.
export function compareCLIVersions(a: string | undefined, b: string | undefined): number | undefined {
  const x = parseCLIVersion(a);
  const y = parseCLIVersion(b);
  if (!x || !y) return undefined;
  for (let i = 0; i < Math.max(x.parts.length, y.parts.length); i++) {
    const order = (x.parts[i] ?? 0) - (y.parts[i] ?? 0);
    if (order) return order;
  }
  if (x.pre === y.pre) return 0;
  if (!x.pre || !y.pre) return x.pre ? -1 : 1;
  return x.pre.localeCompare(y.pre, undefined, {numeric: true});
}

// agentUpdateBusy: the update is under way, and another can't start.
export function agentUpdateBusy(update: AgentCLIUpdate | undefined): boolean {
  return update?.state === "updating" || update?.state === "waiting" || update?.state === "restarting";
}

// upToDate: the update found the latest release installed already.
export function upToDate(update: AgentCLIUpdate | undefined): boolean {
  return update?.state === "done" && !!update.from && update.from === update.to;
}

// cliName names an agent type's CLI, "The agent" for one this build
// doesn't know.
export function cliName(agentType: string | undefined): string {
  return agentInfo(agentType ?? "")?.name ?? "The agent";
}

// AgentUpdateBadge is what an agent update's chip says.
export type AgentUpdateBadge = UpdatableBadge;

export function agentUpdateBadge(update: AgentCLIUpdate, name: string): AgentUpdateBadge {
  const to = update.to ? ` ${update.to}` : "";
  switch (update.state) {
    case "updating":
      return {
        label: `Updating ${name}`,
        short: "Updating",
        title: `Updating ${name}: installing its latest release${update.from ? ` (it runs ${update.from})` : ""}`,
        tone: "working",
      };
    case "waiting":
      return {
        label: `${name} update waits for the task`,
        short: "Update waits",
        title: `${name}${to} is installed; the agent restarts into it once it is idle: its task finished, nothing waiting for an answer`,
        tone: "waiting",
      };
    case "restarting":
      return {label: `Restarting into ${name}${to}`, short: "Restarting", title: `Updating ${name}: restarting the agent into${to || " the new release"}`, tone: "working"};
    case "done":
      return upToDate(update)
        ? {label: `${name} is up to date`, short: "Up to date", title: `${name} ${update.from} is the latest release`, tone: "done"}
        : {label: `Updated ${name}${to}`, short: "Updated", title: `Updated ${name}${update.from ? ` from ${update.from}` : ""}${to ? ` to${to}` : ""}`, tone: "done"};
    case "failed":
      if (agentUpdateCancelled(update)) {
        return {label: `${name} update cancelled`, short: "Cancelled", title: `The ${name} update was cancelled: the new release stays installed, and the agent starts it when it restarts`, tone: "waiting"};
      }
      return {
        label: `${name} update failed`,
        short: "Update failed",
        title: update.error ? `The ${name} update failed: ${update.error}` : `The ${name} update failed`,
        tone: "fault",
      };
    default:
      return {label: `Updating ${name}`, short: "Updating", title: `Updating ${name}: ${update.state}`, tone: "working"};
  }
}

// ALLOW_AGENT_UPDATE says why an AgentAPI refused with 403: the same
// opt-in lets clients update Tendyard and the agent.
export const ALLOW_AGENT_UPDATE =
  "Updates from clients are off on this machine. Start Tendyard with --allow-update (or add allow-update: true to ~/.agentapi/config.yaml) to allow them.";

// refusalText is what a refused update says: 403 is the opt-in.
export function refusalText(status: number, message: string): string {
  return status === 403 ? ALLOW_AGENT_UPDATE : message;
}

// The hub's side: an instance's agent CLI, of the run the hub follows.

// instanceAgentCLI is what an instance's summary says of its agent CLI,
// while the summary is of the run the hub knows; lastKnown includes one
// the hub doesn't follow now.
export function instanceAgentCLI(instance: HubInstance, lastKnown = false): AgentCLI | undefined {
  if (!currentSummary(instance)) return undefined;
  if (!lastKnown && instance.connection !== "connected") return undefined;
  return parseAgentCLI(instance.summary?.agent_cli);
}

// agentCLIVersion is the version an instance's agent CLI ran last, "" when
// it doesn't say.
export function agentCLIVersion(instance: HubInstance): string {
  return instanceAgentCLI(instance, true)?.version ?? "";
}

// shownAgentUpdate is the agent update a row's chip shows: one under way
// or one that failed, while the hub follows the instance.
export function shownAgentUpdate(instance: HubInstance): AgentCLIUpdate | undefined {
  const update = instanceAgentCLI(instance)?.update;
  return update && (agentUpdateBusy(update) || (update.state === "failed" && !agentUpdateCancelled(update))) ? update : undefined;
}

// AgentUpdateAction is what an instance's ⋯ menu offers for its agent's
// CLI: busy while it installs or restarts. A CLI is never blocked: its
// update command installs it where it is.
export type AgentUpdateAction = Exclude<UpdatableAction<AgentCLIUpdate>, {kind: "blocked"}>;

// agentUpdateAction is none for an instance the hub doesn't follow now,
// one from before agent_cli, and an agent Tendyard can't update.
export function agentUpdateAction(instance: HubInstance): AgentUpdateAction | undefined {
  const cli = instanceAgentCLI(instance);
  if (!cli?.updatable) return undefined;
  // The opt-in is the summary's update.allowed; an AgentAPI that doesn't
  // say answers 403, which the dialog explains.
  if (instance.summary?.update?.allowed === false) return {kind: "off"};
  const update = cli.update;
  if (update?.state === "waiting") return {kind: "cancel", update};
  if (update && agentUpdateBusy(update)) return {kind: "busy", update};
  if (update?.state === "failed" && !agentUpdateCancelled(update)) return {kind: "update", failed: update.error || NO_REASON};
  return {kind: "update"};
}

// agentUpdateURL is an instance's /agent/update, through the hub's proxy.
export function agentUpdateURL(root: string, id: string): string {
  return proxiedURL(root, id, "/agent/update");
}

// AgentUpdateAnswer is what an AgentAPI answered: its agent_cli, or why it
// refused (403: updates are off; 409: the agent can't update, or one is
// under way); status 0 when nothing answered.
export type AgentUpdateAnswer = {ok: true; cli?: AgentCLI} | Refused;

function send(fetcher: Fetcher, url: string, init: RequestInit): Promise<AgentUpdateAnswer> {
  return sendUpdate(fetcher, url, init, (body) => ({cli: parseAgentCLI(body)}), refusalText);
}

// requestAgentUpdate asks an instance to update its agent's CLI;
// cancelAgentUpdate cancels one that waits for the agent to be idle.
export function requestAgentUpdate(root: string, id: string, when: AgentUpdateWhen, fetcher: Fetcher = fetch): Promise<AgentUpdateAnswer> {
  return send(fetcher, agentUpdateURL(root, id), updateInit(when));
}

export function cancelAgentUpdate(root: string, id: string, fetcher: Fetcher = fetch): Promise<AgentUpdateAnswer> {
  return send(fetcher, agentUpdateURL(root, id), cancelInit());
}

// agentCLIUpdatable is the agent's CLI as one of the hub's Updatables.
export const agentCLIUpdatable: Updatable<AgentCLIUpdate> = {
  name: (instance) => cliName(instance.agent_type),
  action: agentUpdateAction,
  badge: (update, instance) => agentUpdateBadge(update, cliName(instance.agent_type)),
  request: async (root, id, when) => {
    const answer = await requestAgentUpdate(root, id, when);
    return answer.ok ? {ok: true, upToDate: upToDate(answer.cli?.update)} : answer;
  },
  cancel: (root, id) => cancelAgentUpdate(root, id),
};

// agentUpToDateText is what the hub says of an instance whose agent runs
// the latest CLI already.
export function agentUpToDateText(instance: HubInstance): string {
  return `${displayName(instance)} runs the latest ${cliName(instance.agent_type)} already`;
}

// The Versions card: the CLI versions per agent type.

// A version of an agent type's CLI, as the card counts it.
export interface CLIVersionCount {
  // version is as the instances say it; "" for those that don't.
  version: string;
  // older than the newest version the hub saw of the agent type.
  older: boolean;
  instances: number;
  machines: string[];
}

export interface AgentCLITotals {
  agentType: string;
  name: string;
  // newest is the newest version the hub saw of it, "" for none.
  newest: string;
  // versions has the newest first, then the others by name, then none.
  versions: CLIVersionCount[];
  // older counts the instances on an older version than newest.
  older: number;
}

// connectedCLIs are the instances the hub follows that report their
// agent's CLI, with it.
function connectedCLIs(instances: Iterable<HubInstance>): {instance: HubInstance; cli: AgentCLI}[] {
  const listed: {instance: HubInstance; cli: AgentCLI}[] = [];
  for (const instance of instances) {
    const cli = instanceAgentCLI(instance);
    if (cli && instance.agent_type) listed.push({instance, cli});
  }
  return listed;
}

// newestCLIVersions is the newest CLI version the hub saw of each agent
// type, among the instances it follows.
export function newestCLIVersions(instances: Iterable<HubInstance>): Map<string, string> {
  const newest = new Map<string, string>();
  for (const {instance, cli} of connectedCLIs(instances)) {
    const known = newest.get(instance.agent_type);
    if (!parseCLIVersion(cli.version)) continue;
    if (known === undefined || (compareCLIVersions(cli.version, known) ?? 0) > 0) newest.set(instance.agent_type, cli.version);
  }
  return newest;
}

// olderCLI reports whether an instance's agent runs an older CLI than the
// newest the hub saw of its type (newest).
export function olderCLI(version: string, newest: string | undefined): boolean {
  return (compareCLIVersions(version, newest) ?? 0) < 0;
}

export function agentCLITotals(instances: Iterable<HubInstance>): AgentCLITotals[] {
  const all = [...instances];
  const newest = newestCLIVersions(all);
  const byType = new Map<string, Map<string, {instances: number; machines: Set<string>}>>();
  for (const {instance, cli} of connectedCLIs(all)) {
    const versions = byType.get(instance.agent_type) ?? new Map();
    const entry = versions.get(cli.version) ?? {instances: 0, machines: new Set<string>()};
    entry.instances++;
    if (instance.hostname) entry.machines.add(instance.hostname);
    versions.set(cli.version, entry);
    byType.set(instance.agent_type, versions);
  }
  return [...byType]
    .map(([agentType, versions]) => {
      const top = newest.get(agentType) ?? "";
      const counts: CLIVersionCount[] = [...versions].map(([version, entry]) => ({
        version,
        older: olderCLI(version, top),
        instances: entry.instances,
        machines: [...entry.machines].sort((a, b) => a.localeCompare(b)),
      }));
      counts.sort((a, b) => newestFirst(a.version, b.version));
      return {agentType, name: cliName(agentType), newest: top, versions: counts, older: counts.reduce((sum, count) => sum + (count.older ? count.instances : 0), 0)};
    })
    .sort((a, b) => a.name.localeCompare(b.name));
}

function newestFirst(a: string, b: string): number {
  const order = compareCLIVersions(b, a);
  if (order !== undefined) return order;
  const known = Number(!!parseCLIVersion(b)) - Number(!!parseCLIVersion(a));
  return known || Number(!a) - Number(!b) || a.localeCompare(b);
}

// OlderAgents sorts the instances on an older CLI than the newest of their
// type by what the Versions card can do for them.
export interface OlderAgents {
  // targets can update from here now.
  targets: HubInstance[];
  // updating have an update under way.
  updating: HubInstance[];
  // off have updates from clients off; fixed run a CLI Tendyard can't
  // update (a wrapper, an agent without an update command).
  off: HubInstance[];
  fixed: HubInstance[];
}

export function olderAgents(instances: Iterable<HubInstance>): OlderAgents {
  const all = [...instances];
  const newest = newestCLIVersions(all);
  const older = connectedCLIs(all)
    .filter(({instance, cli}) => olderCLI(cli.version, newest.get(instance.agent_type)))
    .map(({instance}) => instance);
  return sortByAction(older, agentUpdateAction, (action) => agentBucket[action?.kind ?? "none"], {targets: [], updating: [], off: [], fixed: []});
}

const agentBucket: Record<AgentUpdateAction["kind"] | "none", keyof OlderAgents> = {
  none: "fixed",
  off: "off",
  update: "targets",
  cancel: "updating",
  busy: "updating",
};

// agentCantUpdate says which older agents the hub can't update, and why.
export function agentCantUpdate(older: OlderAgents): CantReason[] {
  return [
    cantReason(older.off, (n) => `${n} ${n === 1 ? "has" : "have"} updates from the hub off`),
    cantReason(older.fixed, (n) => `${n} ${n === 1 ? "runs a CLI" : "run CLIs"} Tendyard can't update`),
  ].filter((reason) => reason !== false);
}

// The queue the Versions card updates the older agents with: one at a
// time, each after the one before installed its CLI, with a gap, as the
// installers download from npm and GitHub, which limit the rate.

export const QUEUE_GAP_MS = 2000;

export type Sleep = (ms: number) => Promise<void>;

export const sleep: Sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// runOneAtATime runs run on each item in turn, waiting gapMs between one's
// end and the next's start, and returns their results in order; stopped
// (checked before each) ends it early. onStart says which one starts.
export async function runOneAtATime<T, R>(
  items: readonly T[],
  run: (item: T, index: number) => Promise<R>,
  {gapMs = QUEUE_GAP_MS, wait = sleep, onStart, stopped}: {gapMs?: number; wait?: Sleep; onStart?: (item: T, index: number) => void; stopped?: () => boolean} = {},
): Promise<R[]> {
  const results: R[] = [];
  for (const [index, item] of items.entries()) {
    if (stopped?.()) break;
    if (index > 0) await wait(gapMs);
    if (stopped?.()) break;
    onStart?.(item, index);
    results.push(await run(item, index));
  }
  return results;
}

// waitUntil checks check every intervalMs until it holds or timeoutMs
// passed, and reports whether it held.
export async function waitUntil(check: () => boolean, {intervalMs = 1000, timeoutMs = 10 * 60_000, wait = sleep}: {intervalMs?: number; timeoutMs?: number; wait?: Sleep} = {}): Promise<boolean> {
  for (let waited = 0; ; waited += intervalMs) {
    if (check()) return true;
    if (waited >= timeoutMs) return false;
    await wait(intervalMs);
  }
}

// AgentUpdateOutcome is how one of the queue's updates ended: asked (it
// installed; the agent restarts into it, now or once idle), upToDate, or
// failed with why.
export type AgentUpdateOutcome = {instance: HubInstance; result: "asked" | "upToDate"} | {instance: HubInstance; result: "failed"; error: string};

// outcomeOf reads how an update ended from the agent_cli it ended with:
// undefined while it still installs, and for an update from before since
// (the at of the one asked for), which a summary may still have.
export function outcomeOf(instance: HubInstance, cli: AgentCLI | undefined, since = ""): AgentUpdateOutcome | undefined {
  const update = cli?.update;
  if (!update || update.state === "updating") return undefined;
  if (since && Date.parse(update.at) < Date.parse(since)) return undefined;
  if (update.state === "failed") return {instance, result: "failed", error: update.error || NO_REASON};
  return {instance, result: upToDate(update) ? "upToDate" : "asked"};
}

// agentResultsText says how the queue's updates ended.
export function agentResultsText(outcomes: AgentUpdateOutcome[]): string {
  const asked = outcomes.filter((outcome) => outcome.result === "asked").length;
  const current = outcomes.filter((outcome) => outcome.result === "upToDate").length;
  const failed = outcomes.filter((outcome) => outcome.result === "failed").length;
  return sentences([
    asked > 0 && `Updated ${count(asked, "agent", "agents")}; each restarts into it once its task ends`,
    current > 0 && `${count(current, "runs", "run")} the latest release already`,
    failed > 0 && `${failed} failed`,
  ]);
}

// agentConfirmText asks before the hub updates targets.
export function agentConfirmText(targets: HubInstance[]): string {
  return `Update the CLI of ${count(targets.length, "agent", "agents")}, one at a time? Each restarts into it once its task ends.`;
}

// agentUpdateCancelled reports whether a failed update was cancelled while
// it waited (DELETE /agent/update), which the server reports as failed
// with an error that starts "cancelled:".
export function agentUpdateCancelled(update: AgentCLIUpdate): boolean {
  return update.state === "failed" && (update.error ?? "").startsWith("cancelled:");
}
