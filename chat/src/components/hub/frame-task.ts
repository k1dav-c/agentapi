"use client";

import {useSyncExternalStore} from "react";
import type {TaskToShow} from "@/lib/hub-frame-messages";

// The task of the conversation the hub asked the chat in its frame to show
// (FrameBar takes it from its messages), from the task's card; the message
// list goes to it, and is done with it (frameTaskShown).
let task: TaskToShow | undefined;
// The last ask taken: the hub posts it again when the chat says it is
// ready again.
let done = 0;
const listeners = new Set<() => void>();

function tell() {
  for (const listener of listeners) listener();
}

export function setFrameTask(next: TaskToShow) {
  if (next.ask <= done && done > 0) return;
  task = next;
  tell();
}

// frameTaskShown says the list showed the task, or can't.
export function frameTaskShown() {
  if (!task) return;
  done = task.ask;
  task = undefined;
  tell();
}

const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => listeners.delete(listener);
};

// useFrameTask is the task to show, if any.
export function useFrameTask(): TaskToShow | undefined {
  return useSyncExternalStore(subscribe, () => task, () => undefined);
}
