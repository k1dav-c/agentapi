import {afterEach, beforeEach, describe, expect, spyOn, test} from "bun:test";
import {act} from "react";
import {toast} from "sonner";
import type {TaskSection} from "@/lib/task-timeline";
import {withDOM} from "@/test/dom";
import {renderHook, settle} from "@/test/render";
import {setFrameTask} from "../hub/frame-task";
import {useShowTask} from "./use-show-task";

withDOM();

const at = (id: number) => new Date(Date.UTC(2026, 11, 28, 9, id)).toISOString();
const section = (id: number) => ({key: `task-${id}`, prompt: {id, role: "user", content: "", time: at(id)}}) as TaskSection;
let ask = 0;
const show = (id: number, startedAt = at(id)) => act(async () => setFrameTask({id, startedAt, ask: ++ask}));

const scrolled: string[] = [];
let info: ReturnType<typeof spyOn<typeof toast, "info">>;
beforeEach(() => {
  info = spyOn(toast, "info").mockImplementation(() => 0);
  scrolled.length = 0;
  document.body.innerHTML = [1, 2, 3, 4].map((n) => `<div id="task-${n}"></div>`).join("");
  for (const element of document.querySelectorAll("div")) element.scrollIntoView = () => void scrolled.push(element.id);
});
afterEach(() => {
  info.mockRestore();
  document.body.innerHTML = "";
});

const props = (over: Partial<Parameters<typeof useShowTask>[0]> = {}) => {
  const calls = {earlier: 0, revealed: 0};
  return {
    calls,
    args: {
      tasks: [section(30), section(40)],
      earlierTasks: 2,
      loadingEarlier: false,
      replaying: false,
      loadEarlier: () => calls.earlier++,
      reveal: () => void calls.revealed++,
      scrollArea: document.body,
      ...over,
    },
  };
};
const frames = async () => {
  await act(() => new Promise((resolve) => setTimeout(resolve, 60)));
  await settle();
};

describe("useShowTask", () => {
  test("goes to a task the chat holds, by its message and time", async () => {
    const {calls, args} = props();
    const hook = await renderHook(useShowTask, args);
    await show(40);
    await frames();
    expect(calls).toEqual({earlier: 0, revealed: 1});
    expect(new Set(scrolled)).toEqual(new Set(["task-4"]));
    await hook.unmount();
  });

  test("waits for a task drawn later, and lets go when the reader scrolls", async () => {
    const {args} = props();
    const late = document.getElementById("task-4")!;
    late.remove();
    const hook = await renderHook(useShowTask, args);
    await show(40);
    await frames();
    expect(scrolled).toEqual([]);
    document.body.append(late);
    await frames();
    expect(scrolled.length).toBeGreaterThan(1);
    await act(async () => void window.dispatchEvent(new Event("wheel")));
    const count = scrolled.length;
    await frames();
    expect(scrolled.length).toBe(count);
    await hook.unmount();
  });

  test("reads the earlier tasks until it is there", async () => {
    const {calls, args} = props();
    const hook = await renderHook(useShowTask, args);
    await show(20);
    expect(calls).toEqual({earlier: 1, revealed: 0});
    await hook.rerender({...args, loadingEarlier: true});
    await hook.rerender({...args, tasks: [section(20), ...args.tasks], earlierTasks: 1});
    await frames();
    expect(new Set(scrolled)).toEqual(new Set(["task-2"]));
    expect(info).not.toHaveBeenCalled();
    await hook.unmount();
  });

  test("says so for a task of another conversation, and when the earlier ones can't be read", async () => {
    const {calls, args} = props();
    const hook = await renderHook(useShowTask, args);
    await show(40, at(39));
    expect(info).toHaveBeenCalledTimes(1);
    await show(20);
    expect(calls.earlier).toBe(1);
    // The read failed: nothing more came.
    await hook.rerender({...args, loadingEarlier: true});
    await hook.rerender({...args, loadingEarlier: false});
    expect(calls.earlier).toBe(1);
    expect(info).toHaveBeenCalledTimes(2);
    expect(scrolled).toEqual([]);
    await hook.unmount();
  });

  test("waits for the conversation, and an ask posted again counts once", async () => {
    const {calls, args} = props({replaying: true});
    const hook = await renderHook(useShowTask, args);
    await show(40);
    expect(calls.revealed).toBe(0);
    await hook.rerender({...args, replaying: false});
    await frames();
    expect(calls.revealed).toBe(1);
    await act(async () => setFrameTask({id: 40, startedAt: at(40), ask}));
    await frames();
    expect(calls.revealed).toBe(1);
    await hook.unmount();
  });
});
