import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import type {AgentCLI, AgentCLIUpdate, AgentUpdateWhen} from "@/lib/agent-cli";
import {ALLOW_AGENT_UPDATE} from "@/lib/agent-cli";
import {ApiError} from "@/lib/http";
import {withDOM} from "@/test/dom";
import {button, click, mount, renderHook, settle} from "@/test/render";
import {AgentUpdateView, useAgentCLI} from "./agent-update";

withDOM();

let unmount: (() => Promise<void>) | undefined;
afterEach(async () => {
  await unmount?.();
  unmount = undefined;
});

const update = (overrides: Partial<AgentCLIUpdate> = {}): AgentCLIUpdate => ({state: "updating", when: "idle", from: "2.1.300", to: "", at: "t", ...overrides});
const cli = (overrides: Partial<AgentCLI> = {}): AgentCLI => ({version: "2.1.300", updatable: true, ...overrides});

async function show(given: AgentCLI, props: {error?: string; sending?: boolean} = {}) {
  const asked: (AgentUpdateWhen | "cancel")[] = [];
  const view = await mount(<AgentUpdateView name="Claude Code" cli={given} onUpdate={(when) => asked.push(when)} onCancel={() => asked.push("cancel")} {...props} />);
  unmount = view.unmount;
  return {container: view.container, asked};
}

const stateLine = (container: HTMLElement) => container.querySelector("[role=status]")?.textContent;

describe("AgentUpdateView", () => {
  test("names the agent and its version, with the update when idle or now", async () => {
    const {container, asked} = await show(cli());
    expect(container.querySelector("h3")?.textContent).toBe("Claude Code2.1.300");
    expect(stateLine(container)).toBeUndefined();
    await click(button(container, "Update Claude Code"));
    await click(button(container, "Update now"));
    expect(asked).toEqual(["idle", "now"]);
  });

  test("only the version for an agent Tendyard can't update", async () => {
    const {container} = await show(cli({version: "", updatable: false}));
    expect(container.querySelector("[data-agent-version]")?.textContent).toBe("version unknown");
    expect(container.querySelectorAll("button")).toHaveLength(0);
  });

  test("while it installs, no second update", async () => {
    const {container} = await show(cli({update: update()}));
    expect(stateLine(container)).toBe("Updating Claude Code.");
    expect(button(container, "Updating…")?.disabled).toBe(true);
    expect(button(container, "Update now")).toBeUndefined();
  });

  test("while it waits for the agent, Cancel", async () => {
    const {container, asked} = await show(cli({update: update({state: "waiting", to: "2.1.302"})}));
    expect(stateLine(container)).toBe("Claude Code update waits for the task.");
    await click(button(container, "Cancel the update"));
    expect(asked).toEqual(["cancel"]);
  });

  test("a finished update says the version, or that it was the latest", async () => {
    const updated = await show(cli({version: "2.1.302", update: update({state: "done", to: "2.1.302"})}));
    expect(stateLine(updated.container)).toBe("Updated Claude Code 2.1.302 (from 2.1.300).");
    await unmount?.();
    const current = await show(cli({update: update({state: "done", to: "2.1.300"})}));
    expect(stateLine(current.container)).toBe("Claude Code 2.1.300 is the latest release.");
    expect(button(current.container, "Update Claude Code")).toBeDefined();
  });

  test("a failure says why, and the update can be tried again", async () => {
    const {container} = await show(cli({update: update({state: "failed", error: "npm ERR! 429"})}));
    expect(stateLine(container)).toBe("The Claude Code update failed: npm ERR! 429.");
    expect(button(container, "Update Claude Code")?.disabled).toBe(false);
  });

  test("a refusal shows as an alert", async () => {
    const {container} = await show(cli(), {error: ALLOW_AGENT_UPDATE});
    expect(container.querySelector("[role=alert]")?.textContent).toContain("--allow-update");
  });
});

describe("useAgentCLI", () => {
  // The calls, answering from a list the test changes.
  function calls(answers: {cli: AgentCLI | undefined; refuse?: ApiError}) {
    const log: string[] = [];
    return {
      log,
      api: {
        getAgentCLI: async () => (log.push("get"), answers.cli),
        updateAgent: async (when: AgentUpdateWhen) => {
          log.push(`update ${when}`);
          if (answers.refuse) throw answers.refuse;
          return answers.cli;
        },
        cancelAgentUpdate: async () => (log.push("cancel"), answers.cli),
      },
    };
  }

  test("reads the CLI once the tab shows", async () => {
    const answers = {cli: cli()};
    const {log, api} = calls(answers);
    const hook = await renderHook(({active}) => useAgentCLI(active, api), {active: false});
    unmount = hook.unmount;
    expect(log).toEqual([]);
    await hook.rerender({active: true});
    await settle();
    expect(hook.result.current.cli).toEqual(cli());
  });

  test("takes the update's answer, and reads again every 2 s while it is under way", async () => {
    const answers: {cli: AgentCLI | undefined} = {cli: cli()};
    const {log, api} = calls(answers);
    const timers: (() => void)[] = [];
    const realSet = window.setInterval;
    window.setInterval = ((fn: () => void, ms: number) => (expect(ms).toBe(2000), timers.push(fn), 1)) as unknown as typeof window.setInterval;
    try {
      const hook = await renderHook(({active}) => useAgentCLI(active, api), {active: true});
      unmount = hook.unmount;
      await settle();
      answers.cli = cli({update: update()});
      await act(() => hook.result.current.update("idle"));
      expect(hook.result.current.cli?.update?.state).toBe("updating");
      expect(timers).toHaveLength(1);
      answers.cli = cli({version: "2.1.302", update: update({state: "done", to: "2.1.302"})});
      await act(async () => timers[0]());
      await settle();
      expect(hook.result.current.cli?.version).toBe("2.1.302");
      expect(log).toEqual(["get", "update idle", "get"]);
    } finally {
      window.setInterval = realSet;
    }
  });

  test("a 403 says how to allow updates", async () => {
    const {api} = calls({cli: cli(), refuse: new ApiError("updates are off", 403)});
    const hook = await renderHook(({active}) => useAgentCLI(active, api), {active: true});
    unmount = hook.unmount;
    await act(() => hook.result.current.update("now"));
    expect(hook.result.current.error).toBe(ALLOW_AGENT_UPDATE);
  });
});
