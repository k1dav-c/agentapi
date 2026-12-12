"use client";

import {useSyncExternalStore} from "react";
import type {InstanceState} from "@/lib/hub";

// The instance's state as the hub's own stream has it, which the hub sends
// the chat in its frame with the instance (FrameBar): undefined until it
// does, so also outside the hub. A suspended chat has no stream of its own,
// and alerts from these (BackgroundAlerts, lib/chat-activity.ts).
let state: InstanceState | undefined;
const listeners = new Set<(previous: InstanceState | undefined, current: InstanceState) => void>();

export function setFrameState(next: InstanceState) {
  if (next === state) return;
  const previous = state;
  state = next;
  for (const listener of [...listeners]) listener(previous, next);
}

// inHubFrame is whether the hub told the chat of its instance: the chat is
// in the hub's frame, whose stream carries the instance's state.
export function inHubFrame(): boolean {
  return state !== undefined;
}

// onFrameState calls listener with each change; it returns what stops it.
export function onFrameState(listener: (previous: InstanceState | undefined, current: InstanceState) => void): () => void {
  listeners.add(listener);
  return () => void listeners.delete(listener);
}

// resetFrameState forgets the state; for tests.
export function resetFrameState() {
  state = undefined;
  listeners.clear();
}

// useInHubFrame is inHubFrame, for a render.
export function useInHubFrame(): boolean {
  return useSyncExternalStore(subscribe, inHubFrame, () => false);
}

function subscribe(listener: () => void): () => void {
  return onFrameState(listener);
}
