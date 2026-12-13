// How a message is delivered while the agent works (POST /message
// dispatch_mode), and what the composer offers for it.

import { isImeComposing, type ImeKeyEvent } from "./keys";
import type {WaitingFor} from "./session-status";
import type {components} from "./api-schema";

export type DispatchMode = "queue" | "steer" | "interrupt";

// The agent's optional operations, as the server's schema has them
// (Capabilities in api-schema.ts): settings (the permission mode, model and
// effort can change, GET/PUT /settings) and compact (POST /compact) are
// missing from servers that predate them.
type WireCapabilities = components["schemas"]["Capabilities"];
export type Capabilities = Omit<WireCapabilities, "settings" | "compact"> & Partial<Pick<WireCapabilities, "settings" | "compact">>;

export interface DispatchContext {
  // Optional operations of the agent; null while it starts, when there is
  // no turn to steer or stop.
  capabilities: Capabilities | null;
  serverStatus: string;
  // Requests the agent waits on; the turn is still open while it waits.
  pendingRequestCount: number;
}

// Whether the agent is in the middle of a turn: working, or waiting on an
// answer to a request it made during the turn.
export function turnActive(context: DispatchContext): boolean {
  return context.serverStatus === "running" || context.pendingRequestCount > 0;
}

// Whether the running turn can be stopped with POST /interrupt.
export function canInterrupt(context: DispatchContext): boolean {
  return Boolean(context.capabilities?.interrupt) && turnActive(context);
}

// Whether Stop can stop what the agent is doing: POST /interrupt.
export function canStop(context: DispatchContext): boolean {
  return canInterrupt(context);
}

// Whether a message can be added to the turn the agent is working on. Not
// while it waits on a request: answer that first.
export function canSteer(context: DispatchContext): boolean {
  return Boolean(context.capabilities?.steer) && context.serverStatus === "running";
}

// The ways to send a message now, the default first.
export function dispatchModes(context: DispatchContext): DispatchMode[] {
  const modes: DispatchMode[] = ["queue"];
  if (canSteer(context)) modes.push("steer");
  if (canInterrupt(context)) modes.push("interrupt");
  return modes;
}

// The mode an Enter key press sends with: Enter queues, ⌘/Ctrl+Enter
// steers and ⌘/Ctrl+Shift+Enter interrupts and sends, when available.
// null for keys that don't send (Shift+Enter is a new line, and an Enter
// that picks an IME candidate only ends the composition).
export function dispatchModeForKey(
  event: {key: string; shiftKey: boolean; metaKey: boolean; ctrlKey: boolean} & ImeKeyEvent,
  modes: DispatchMode[],
): DispatchMode | null {
  if (event.key !== "Enter" || isImeComposing(event)) return null;
  const mod = event.metaKey || event.ctrlKey;
  if (event.shiftKey && !mod) return null;
  if (mod && event.shiftKey) return modes.includes("interrupt") ? "interrupt" : "queue";
  if (mod) return modes.includes("steer") ? "steer" : "queue";
  return "queue";
}

// What to tell the user once a message was accepted, or null when it went
// out as a new turn.
export function sendNotice(result: {queued: boolean; steered?: boolean}, mode: DispatchMode): string | null {
  if (result.steered) return "Added to the current turn";
  if (!result.queued) return null;
  return mode === "interrupt" ? "Stopping the agent; your message goes next" : "Task queued";
}

// The queue order after moving the message id by delta places, or null if
// it can't move that way.
export function moveInQueue(ids: number[], id: number, delta: number): number[] | null {
  const from = ids.indexOf(id);
  const to = from + delta;
  if (from < 0 || to < 0 || to >= ids.length || delta === 0) return null;
  const next = ids.slice();
  next.splice(from, 1);
  next.splice(to, 0, id);
  return next;
}

// composerPlaceholder returns what the empty composer says: what a message
// sent now does. Short on a phone, to fit its one row; there waiting on a
// login or an answer only shows while the agent is idle.
export function composerPlaceholder({
  phone,
  serverStatus,
  waitingFor,
  steerable,
}: {
  phone: boolean;
  serverStatus: string;
  // What the agent waits on before it runs the queue.
  waitingFor: WaitingFor;
  // A message can steer the turn the agent works on (canSteer).
  steerable: boolean;
}): string {
  const waiting = waitingFor === "login" || waitingFor === "answer";
  if (phone) {
    if (serverStatus === "stable") return waiting ? "Queue a task…" : "Describe a task…";
    return serverStatus === "running" ? "Queue a follow-up…" : "Reconnecting…";
  }
  if (waitingFor === "login") return "Queue a task (runs after the agent is logged in)…";
  if (waitingFor === "answer") return "Queue a task (runs after you answer)…";
  if (serverStatus === "running") return steerable ? "Queue a follow-up, or steer the agent…" : "Queue a follow-up…";
  if (serverStatus === "stable") return "Describe a task…";
  return "Reconnecting… Your draft is saved.";
}
