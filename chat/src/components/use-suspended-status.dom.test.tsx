import {afterEach, describe, expect, jest, test} from "bun:test";
import {act} from "react";
import {initialAgentStatus, type AgentStatus} from "@/lib/agent-status";
import {onAlert} from "@/lib/alert-bus";
import type {BackgroundAlert} from "@/lib/background-alerts";
import type {StatusSnapshot} from "@/lib/chat-api";
import {withDOM} from "@/test/dom";
import {renderHook, settle} from "@/test/render";
import {SUSPENDED_STATUS_MS, useSuspendedStatus} from "./use-suspended-status";

withDOM();

let unmount: (() => Promise<void>) | undefined;
afterEach(async () => {
  await unmount?.();
  unmount = undefined;
  jest.useRealTimers();
});

const snapshot = (status: string, turn: number, pendingRequests = 0): StatusSnapshot => ({
  change: {status, agent_type: "claude", turn} as StatusSnapshot["change"],
  pendingRequests,
});

async function mount(answers: StatusSnapshot[]) {
  jest.useFakeTimers();
  let reads = 0;
  const api = {readStatus: async () => answers[Math.min(reads++, answers.length - 1)]};
  let status: AgentStatus = initialAgentStatus;
  const update = (change: (current: AgentStatus) => AgentStatus) => void (status = change(status));
  const hook = await renderHook(({watching}: {watching: boolean}) => useSuspendedStatus(api, watching, update), {watching: false});
  unmount = hook.unmount;
  const tick = async () => {
    await act(async () => void jest.advanceTimersByTime(SUSPENDED_STATUS_MS));
    await settle();
  };
  return {hook, reads: () => reads, status: () => status, tick};
}

describe("useSuspendedStatus", () => {
  test("reads the status only while watching, at once and then now and then, and counts its requests", async () => {
    const {hook, reads, status, tick} = await mount([snapshot("running", 1, 1)]);
    await act(async () => void jest.advanceTimersByTime(SUSPENDED_STATUS_MS * 3));
    expect(reads()).toBe(0);
    expect(hook.result.current).toBeNull();

    await hook.rerender({watching: true});
    await settle();
    expect(reads()).toBe(1);
    expect(status().serverStatus).toBe("running");
    expect(hook.result.current).toBe(1);
    await tick();
    expect(reads()).toBe(2);

    await hook.rerender({watching: false});
    expect(hook.result.current).toBeNull();
    await act(async () => void jest.advanceTimersByTime(SUSPENDED_STATUS_MS * 3));
    expect(reads()).toBe(2);
  });

  test("a turn that started and ended between two reads raises the finished alert, once", async () => {
    const alerts: BackgroundAlert[] = [];
    const stop = onAlert((alert) => alerts.push(alert));
    const {hook, tick} = await mount([snapshot("stable", 4), snapshot("stable", 4), snapshot("stable", 5), snapshot("stable", 5)]);
    await hook.rerender({watching: true});
    await settle();
    await tick();
    expect(alerts).toEqual([]);
    await tick();
    expect(alerts).toEqual(["finished"]);
    await tick();
    expect(alerts).toEqual(["finished"]);
    stop();
  });
});
