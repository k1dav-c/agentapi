import {afterEach, describe, expect, jest, test} from "bun:test";
import {act} from "react";
import {initialAgentStatus, type AgentStatus} from "@/lib/agent-status";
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

describe("useSuspendedStatus", () => {
  test("reads the status now and then only while watching, and counts its requests", async () => {
    jest.useFakeTimers();
    let reads = 0;
    const snapshot: StatusSnapshot = {change: {status: "running", agent_type: "claude"} as StatusSnapshot["change"], pendingRequests: 1};
    const api = {readStatus: async () => (reads++, snapshot)};
    let status: AgentStatus = initialAgentStatus;
    const update = (change: (current: AgentStatus) => AgentStatus) => void (status = change(status));
    const hook = await renderHook(({watching}: {watching: boolean}) => useSuspendedStatus(api, watching, update), {watching: false});
    unmount = hook.unmount;
    await act(async () => void jest.advanceTimersByTime(SUSPENDED_STATUS_MS * 3));
    expect(reads).toBe(0);
    expect(hook.result.current).toBeNull();

    await hook.rerender({watching: true});
    await act(async () => void jest.advanceTimersByTime(SUSPENDED_STATUS_MS));
    await settle();
    expect(reads).toBe(1);
    expect(status.serverStatus).toBe("running");
    expect(hook.result.current).toBe(1);

    await hook.rerender({watching: false});
    expect(hook.result.current).toBeNull();
    await act(async () => void jest.advanceTimersByTime(SUSPENDED_STATUS_MS * 3));
    expect(reads).toBe(1);
  });
});
