import {displayName, instanceState, stateLabel, stateRank, type HubInstance, type InstanceState, type InstanceUpdate} from "./hub";
import {instanceVersion} from "./hub-version";
import {parseFavorites, type Favorite} from "./hub-favorites";
import {shownUpdate} from "./hub-update";
import {agentCLIVersion, parseAgentCLI, shownAgentUpdate, type AgentCLIUpdate} from "./agent-cli";
import {appVersion} from "./app-version";

// The hub's page and the chat of the instance it opens in a frame talk with
// window messages. The chat draws the bar above itself (one bar, with its
// own actions in it, instead of the hub's bar and a row of the chat's), the
// hub tells it what to show there and the favorites for its composer, and
// hub tells it whether it shows (it keeps the chats of the agents opened
// last loaded behind the open one, lib/hub-frames.ts), and the chat asks
// the hub to go back, to cancel the instance's update, to
// open another agent of its machine, or to open the favorites in the hub's
// settings.
//
// The protocol has a version, FRAME_PROTOCOL, which the handshake carries:
// the chat's ready and the hub's instance messages have it (v) and the
// version of the Tendyard build the sender's page came with (app,
// lib/app-version.ts). A message without v is from an end before them, of
// protocol 0. Each end still reads what it knows and leaves the rest, so
// ends of different versions get along: a change that an older end would
// misread takes a new protocol version, and the end that knows both looks
// at the other's v. Protocol 1 added v and app; the messages are those of
// protocol 0. docs/architecture.md lists them.
export const FRAME_PROTOCOL = 1;

// What the hub tells the chat about the instance.
export type FrameInstance = {
  id: string;
  name: string;
  state: InstanceState;
  label: string;
  agentType?: string;
  agent?: string;
  cwd?: string;
  hostname?: string;
  // The AgentAPI version it runs, and the hub's, which marks an older one;
  // lastKnown: the hub doesn't follow it now, so it is the one it ran last.
  version?: string;
  hubVersion?: string;
  lastKnown?: boolean;
  // An update under way, or one that failed, for its chip.
  update?: InstanceUpdate;
  // Its agent's CLI version, and an update of it under way or one that
  // failed (the chat's Session tab cancels one).
  agentVersion?: string;
  agentUpdate?: AgentCLIUpdate;
  // The chat without the hub, for a tab of its own.
  tab: string;
  // The agents of its machine, itself among them, for the bar's switch;
  // none when it is the only one there. A chat from before this release
  // ignores them.
  machine?: MachineAgent[];
};

// An agent of the open instance's machine, as the bar's switch shows it.
export type MachineAgent = {
  id: string;
  name: string;
  state: InstanceState;
  label: string;
  // ran: it has run (hasRun); a hub before 3.6 doesn't say. finished:
  // when an idle one finished (finishedAt), in ms.
  ran?: boolean;
  finished?: number;
  agentType?: string;
  agent?: string;
};

// favorites: all of them, on every ready and every change; a chat before
// 3.5 ignores it, and a hub before it never sends it.
// v and app: the hub page's protocol and build, 0 and "" from a hub page
// before protocol 1.
type InstanceToFrame = {source: "agentapi.hub"; type: "instance"; v: number; app: string; instance: FrameInstance};
type FavoritesToFrame = {source: "agentapi.hub"; type: "favorites"; favorites: Favorite[]};
// shown: false while the hub keeps the chat loaded behind another agent's
// (or a page), true again when it shows it; a chat shows until told
// otherwise.
type ShownToFrame = {source: "agentapi.hub"; type: "shown"; shown: boolean};
// task: show the conversation's task that the user's message id started at
// startedAt; ask counts the asks, so the same one again is another.
export type TaskToShow = {id: number; startedAt: string; ask: number};
type TaskToFrame = {source: "agentapi.hub"; type: "task"; task: TaskToShow};
export type ToFrame = InstanceToFrame | FavoritesToFrame | ShownToFrame | TaskToFrame;
export type FrameAsk = "back" | "home" | "cancel-update" | "manage-favorites";
// ready: the chat loaded (a reload too), with its protocol and the build
// it loaded, 0 and "" from a chat before protocol 1.
export type ReadyFromFrame = {source: "agentapi.hub"; type: "ready"; v: number; app: string};
export type FromFrame = ReadyFromFrame | {source: "agentapi.hub"; type: FrameAsk} | {source: "agentapi.hub"; type: "open"; id: string};

const SOURCE = "agentapi.hub";

// toFrame tells the chat of the instance, with this page's protocol and
// build (app).
export function toFrame(instance: FrameInstance, {v = FRAME_PROTOCOL, app = appVersion()}: {v?: number; app?: string} = {}): InstanceToFrame {
  return {source: SOURCE, type: "instance", v, app, instance};
}

// favoritesToFrame tells the chat the favorites for its composer.
export function favoritesToFrame(favorites: Favorite[]): FavoritesToFrame {
  return {source: SOURCE, type: "favorites", favorites};
}

// shownToFrame tells the chat whether the hub shows it.
export function shownToFrame(shown: boolean): ShownToFrame {
  return {source: SOURCE, type: "shown", shown};
}

// taskToFrame asks the chat to show a task of its conversation.
export function taskToFrame({id, startedAt, ask}: TaskToShow): TaskToFrame {
  return {source: SOURCE, type: "task", task: {id, startedAt, ask}};
}

export function fromFrame(type: FrameAsk): FromFrame {
  return {source: SOURCE, type};
}

// readyFromFrame says the chat is ready, with its protocol and build.
export function readyFromFrame({v = FRAME_PROTOCOL, app = appVersion()}: {v?: number; app?: string} = {}): ReadyFromFrame {
  return {source: SOURCE, type: "ready", v, app};
}

// openFromFrame asks the hub to open the agent id instead.
export function openFromFrame(id: string): FromFrame {
  return {source: SOURCE, type: "open", id};
}

// frameInstance is what the hub tells the chat of instance: agent is the
// agent's name, tab the chat's address without the hub.
export function frameInstance(
  instance: HubInstance,
  {hubVersion, agent, tab, machine}: {hubVersion: string; agent: string; tab: string; machine?: MachineAgent[]},
): FrameInstance {
  return {
    id: instance.id,
    name: displayName(instance),
    state: instanceState(instance),
    label: stateLabel(instance),
    agentType: instance.agent_type || undefined,
    agent: agent || undefined,
    cwd: instance.cwd || undefined,
    hostname: instance.hostname || undefined,
    version: instanceVersion(instance) || undefined,
    hubVersion: hubVersion || undefined,
    lastKnown: instance.connection !== "connected",
    update: shownUpdate(instance),
    agentVersion: agentCLIVersion(instance) || undefined,
    agentUpdate: shownAgentUpdate(instance),
    tab,
    ...(machine && machine.length > 1 ? {machine} : {}),
  };
}

// The parsers below read a message of the protocol from what the other end
// posted: undefined for anything else (another source, a message of
// another type, a field missing or of the wrong type), so neither end
// takes the other's word for its shape. A field a newer end adds is left
// out; a state this end doesn't know is unknown.

type Fields = Record<string, unknown>;

function fields(value: unknown): Fields | undefined {
  return value !== null && typeof value === "object" && !Array.isArray(value) ? (value as Fields) : undefined;
}

function text(value: unknown): string | undefined {
  return typeof value === "string" ? value : undefined;
}

// protocolOf reads a message's protocol version: 0 without one (an end
// before protocol 1) or with one that isn't a whole number.
function protocolOf(value: unknown): number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0 ? value : 0;
}

function stateOf(value: unknown): InstanceState {
  return typeof value === "string" && value !== "unknown" && Object.hasOwn(stateRank, value) ? (value as InstanceState) : "unknown";
}

// Every field of InstanceUpdate (the schema's UpdateStatus), so that a field
// the server adds fails to typecheck until parseUpdate reads it.
const updateFields = {allowed: true, state: true, keeps_conversation: true, keeps_session: true, target: true, error: true, blocked: true} as const satisfies {
  [K in keyof Required<InstanceUpdate>]: true;
};
void updateFields;

// parseUpdate reads an update's chip: its state, and what the chip says.
function parseUpdate(value: unknown): InstanceUpdate | undefined {
  const update = fields(value);
  if (!update || typeof update.state !== "string" || typeof update.allowed !== "boolean") return undefined;
  return {
    allowed: update.allowed,
    state: update.state,
    keeps_conversation: update.keeps_conversation === true,
    keeps_session: update.keeps_session === true,
    ...(text(update.target) !== undefined ? {target: text(update.target)} : {}),
    ...(text(update.error) !== undefined ? {error: text(update.error)} : {}),
    ...(text(update.blocked) !== undefined ? {blocked: text(update.blocked)} : {}),
  };
}

function parseMachineAgent(value: unknown): MachineAgent | undefined {
  const agent = fields(value);
  const id = text(agent?.id);
  if (!agent || !id || text(agent.name) === undefined || text(agent.label) === undefined) return undefined;
  return {
    id,
    name: text(agent.name)!,
    state: stateOf(agent.state),
    label: text(agent.label)!,
    ...(typeof agent.ran === "boolean" ? {ran: agent.ran} : {}),
    ...(typeof agent.finished === "number" && Number.isFinite(agent.finished) ? {finished: agent.finished} : {}),
    ...(text(agent.agentType) ? {agentType: text(agent.agentType)} : {}),
    ...(text(agent.agent) ? {agent: text(agent.agent)} : {}),
  };
}

// parseFrameInstance reads what the hub tells of the instance: its ID,
// name, state, label and tab at least.
function parseFrameInstance(value: unknown): FrameInstance | undefined {
  const instance = fields(value);
  const id = text(instance?.id);
  if (!instance || !id || text(instance.name) === undefined || text(instance.label) === undefined || text(instance.tab) === undefined) return undefined;
  const optional = (key: keyof FrameInstance) => (text(instance[key]) ? {[key]: text(instance[key])} : {});
  const machine = Array.isArray(instance.machine) ? instance.machine.map(parseMachineAgent).filter((agent) => agent !== undefined) : [];
  const update = parseUpdate(instance.update);
  const agentUpdate = parseAgentCLI({update: instance.agentUpdate})?.update;
  return {
    id,
    name: text(instance.name)!,
    state: stateOf(instance.state),
    label: text(instance.label)!,
    ...optional("agentType"),
    ...optional("agent"),
    ...optional("cwd"),
    ...optional("hostname"),
    ...optional("version"),
    ...optional("hubVersion"),
    ...(typeof instance.lastKnown === "boolean" ? {lastKnown: instance.lastKnown} : {}),
    ...(update ? {update} : {}),
    ...optional("agentVersion"),
    ...(agentUpdate ? {agentUpdate} : {}),
    tab: text(instance.tab)!,
    ...(machine.length > 1 ? {machine} : {}),
  };
}

// parseToFrame reads a message the hub posted to the chat in its frame.
export function parseToFrame(data: unknown): ToFrame | undefined {
  const message = fields(data);
  if (message?.source !== SOURCE) return undefined;
  switch (message.type) {
    case "instance": {
      const instance = parseFrameInstance(message.instance);
      return instance && toFrame(instance, {v: protocolOf(message.v), app: text(message.app) ?? ""});
    }
    case "favorites": {
      const favorites = parseFavorites(message.favorites);
      return favorites && favoritesToFrame(favorites);
    }
    case "shown":
      return typeof message.shown === "boolean" ? shownToFrame(message.shown) : undefined;
    case "task": {
      const task = fields(message.task);
      const startedAt = text(task?.startedAt);
      return typeof task?.id === "number" && startedAt && typeof task.ask === "number" ? taskToFrame({id: task.id, startedAt, ask: task.ask}) : undefined;
    }
    default:
      return undefined;
  }
}

const asks: readonly FrameAsk[] = ["back", "home", "cancel-update", "manage-favorites"];

// parseFromFrame reads a message the chat in the frame posted to the hub.
export function parseFromFrame(data: unknown): FromFrame | undefined {
  const message = fields(data);
  if (message?.source !== SOURCE) return undefined;
  if (message.type === "ready") return readyFromFrame({v: protocolOf(message.v), app: text(message.app) ?? ""});
  if (message.type === "open") {
    const id = text(message.id);
    return id ? openFromFrame(id) : undefined;
  }
  const ask = asks.find((type) => type === message.type);
  return ask && fromFrame(ask);
}

// messageFromHub is what the page that frames the chat (parent) posted to
// it, of the same origin: the hub and the chat it frames are served by the
// same hub.
export function messageFromHub(event: Pick<MessageEvent, "origin" | "data" | "source">, parent: unknown, origin = window.location.origin): ToFrame | undefined {
  return event.source === parent && event.origin === origin ? parseToFrame(event.data) : undefined;
}

// messageFromFrame is what the chat in the hub's frame (its window, frame)
// posted to the hub, of the same origin.
export function messageFromFrame(event: Pick<MessageEvent, "origin" | "data" | "source">, frame: unknown, origin = window.location.origin): FromFrame | undefined {
  return !!frame && event.source === frame && event.origin === origin ? parseFromFrame(event.data) : undefined;
}
