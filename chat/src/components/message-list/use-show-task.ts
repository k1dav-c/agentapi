"use client";

import {useEffect, useRef, useState} from "react";
import {toast} from "sonner";
import type {TaskSection} from "@/lib/task-timeline";
import {useLatest} from "@/lib/use-stable-callback";
import {frameTaskShown, useFrameTask} from "../hub/frame-task";

// How long a conversation may take to load before its task counts as not
// there.
const GIVE_UP_MS = 15_000;
// How long the list must stay still for the task to be in its place, and
// the longest it is held there.
const SETTLED_MS = 400;
const HOLD_MS = 5_000;

// sameTime compares two times to the millisecond, as the hub keeps them.
function sameTime(a: string | undefined, b: string): boolean {
  return !!a && Date.parse(a) === Date.parse(b);
}

// useShowTask goes to the task the hub asked for (frame-task.ts): it reads
// the earlier tasks until the chat holds it, has the list draw every task
// (reveal), scrolls there and lights it up for a moment. A task of another
// conversation, one the agent has left since, isn't there: it says so.
export function useShowTask({
  tasks,
  earlierTasks,
  loadingEarlier,
  replaying,
  loadEarlier,
  reveal,
  scrollArea,
}: {
  tasks: readonly TaskSection[];
  earlierTasks: number;
  loadingEarlier: boolean;
  replaying: boolean;
  loadEarlier: () => unknown;
  reveal: () => void;
  scrollArea: HTMLElement | null;
}) {
  const asked = useFrameTask();
  const latest = useLatest({loadEarlier, reveal});
  // The number of the task to scroll to, once it is drawn.
  const [target, setTarget] = useState<number>();
  // How many earlier tasks there were at the last read: a read that didn't
  // change it failed.
  const readAt = useRef<number>(undefined);

  useEffect(() => {
    readAt.current = undefined;
    if (!asked) return;
    const timer = setTimeout(notHere, GIVE_UP_MS);
    return () => clearTimeout(timer);
  }, [asked]);

  useEffect(() => {
    if (!asked || replaying || loadingEarlier || tasks.length === 0) return;
    const index = tasks.findIndex((task) => task.prompt.id === asked.id && sameTime(task.prompt.time, asked.startedAt));
    if (index >= 0) {
      latest.current.reveal();
      setTarget(earlierTasks + index + 1);
      frameTaskShown();
      return;
    }
    const first = tasks[0].prompt;
    const before = first.id !== undefined && first.id > asked.id && Date.parse(first.time ?? "") > Date.parse(asked.startedAt);
    if (!before || earlierTasks === 0 || readAt.current === earlierTasks) {
      notHere();
      return;
    }
    readAt.current = earlierTasks;
    latest.current.loadEarlier();
  }, [asked, tasks, earlierTasks, loadingEarlier, replaying, latest]);

  useEffect(() => {
    if (target === undefined || !scrollArea) return;
    // The list draws the earlier tasks a few at a time, and each that gets
    // its height moves the rest: hold the task at the top until nothing has
    // moved it for a while, or the reader scrolls.
    let frame = 0;
    let lit = false;
    const started = performance.now();
    let moved = started;
    const release = () => setTarget(undefined);
    const hold = () => {
      const now = performance.now();
      const element = document.getElementById(`task-${target}`);
      if (element) {
        const from = scrollArea.scrollTop;
        element.scrollIntoView({block: "start"});
        if (Math.abs(scrollArea.scrollTop - from) > 1) moved = now;
        if (!lit) {
          lit = true;
          moved = now;
          element.animate?.([{backgroundColor: "color-mix(in oklch, var(--state-working) 16%, transparent)"}, {backgroundColor: "transparent"}], {duration: 1800, easing: "ease-out"});
        }
      }
      if ((lit && now - moved > SETTLED_MS) || now - started > HOLD_MS) release();
      else frame = requestAnimationFrame(hold);
    };
    frame = requestAnimationFrame(hold);
    const inputs = ["wheel", "touchstart", "pointerdown", "keydown"] as const;
    for (const input of inputs) window.addEventListener(input, release, {passive: true});
    return () => {
      cancelAnimationFrame(frame);
      for (const input of inputs) window.removeEventListener(input, release);
    };
  }, [target, scrollArea]);
}

function notHere() {
  frameTaskShown();
  toast.info("This task isn't in the open conversation", {description: "The agent has moved to another one since. Look for it in Earlier sessions."});
}
