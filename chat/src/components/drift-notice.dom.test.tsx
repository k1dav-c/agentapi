import {afterEach, describe, expect, test} from "bun:test";
import {groupDrift} from "@/lib/drift";
import {withDOM} from "@/test/dom";
import {mount, renderHook, settle} from "@/test/render";
import {DriftNoticeView, useDrift} from "./drift-notice";
import type {components} from "@/lib/api-schema";

type WireDrift = components["schemas"]["DriftEntry"];

withDOM();

let unmount: (() => Promise<void>) | undefined;
afterEach(async () => {
  await unmount?.();
  unmount = undefined;
});

const entry = (overrides: Partial<WireDrift> = {}): WireDrift => ({
  kind: "unknown",
  agent: "claude",
  version: "2.1.346",
  key: "rate_limit_event_v2",
  count: 3,
  first_seen: "2026-12-18T09:00:00Z",
  last_seen: "2026-12-18T09:00:00Z",
  ...overrides,
});

describe("DriftNoticeView", () => {
  test("nothing without drift", async () => {
    const view = await mount(<DriftNoticeView groups={[]} />);
    unmount = view.unmount;
    expect(view.container.querySelector("[data-drift-notice]")).toBeNull();
  });

  test("a line per version, with its keys in a disclosure", async () => {
    const view = await mount(<DriftNoticeView groups={groupDrift([{id: "", drift: [entry(), entry({kind: "changed", key: "assistant message.usage", count: 1})]}])} />);
    unmount = view.unmount;
    const details = view.container.querySelector("details");
    expect(details?.open).toBe(false);
    expect(details?.querySelector("summary")?.textContent).toBe("Claude Code 2.1.346 sent 2 things this Tendyard doesn't understand");
    const keys = [...view.container.querySelectorAll("[data-drift-key]")].map((li) => li.textContent);
    expect(keys).toEqual(["Unknown typerate_limit_event_v2×3", "Changed fieldassistant message.usage×1"]);
  });
});

describe("useDrift", () => {
  test("reads once the tab shows; a failed read keeps what was read", async () => {
    const answers: {drift: WireDrift[] | Error} = {drift: [entry()]};
    let reads = 0;
    const getDrift = async () => {
      reads++;
      if (answers.drift instanceof Error) throw answers.drift;
      return answers.drift;
    };
    const hook = await renderHook(({active}) => useDrift(active, getDrift), {active: false});
    unmount = hook.unmount;
    expect(reads).toBe(0);
    await hook.rerender({active: true});
    await settle();
    expect(hook.result.current).toEqual([entry()]);
    answers.drift = new Error("404");
    await hook.rerender({active: false});
    await hook.rerender({active: true});
    await settle();
    expect(reads).toBe(2);
    expect(hook.result.current).toEqual([entry()]);
  });
});
