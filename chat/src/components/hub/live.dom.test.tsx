import {afterEach, describe, expect, jest, test} from "bun:test";
import {act} from "react";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {mount, settle} from "@/test/render";
import {LimitsCard} from "./limits-card";
import {TrendsCard} from "./trends-card";
import {HubLiveContext, type HubLive} from "./live";

withDOM();

afterEach(() => {
  jest.useRealTimers();
  restoreFetch();
  localStorage.clear();
  setHidden(false);
});

function setHidden(hidden: boolean) {
  Object.defineProperty(document, "visibilityState", {configurable: true, get: () => (hidden ? "hidden" : "visible")});
  document.dispatchEvent(new Event("visibilitychange"));
}

const account = {
  id: "acct",
  agent: "claude",
  label: "dev@example.com",
  names: [],
  instances: [],
  machines: [],
  stale: false,
  windows: [{id: "five_hour", label: "5-hour", used_percent: 40}],
};

function limitsCalls() {
  return routeFetch({"/hub/api/accounts/limits": () => json({accounts: [account]})});
}

const withLive = (live: HubLive | undefined) => (
  <HubLiveContext.Provider value={live}>
    <LimitsCard root="/hub" />
  </HubLiveContext.Provider>
);

describe("the overview's cards and the hub's events", () => {
  test("the Limits card reads again on a limits event, not on a timer", async () => {
    jest.useFakeTimers();
    const calls = limitsCalls();
    const card = await mount(withLive({limits: 0}));
    await settle();
    expect(calls).toHaveLength(1);
    expect(card.container.querySelector("[data-limits-account]")).not.toBeNull();

    await act(async () => void jest.advanceTimersByTime(10 * 60_000));
    expect(calls).toHaveLength(1);

    await card.rerender(withLive({limits: 1}));
    await settle();
    expect(calls).toHaveLength(2);
    // Another topic's event isn't its.
    await card.rerender(withLive({limits: 1, usage: 3}));
    await settle();
    expect(calls).toHaveLength(2);
    await card.unmount();
  });

  test("the first event of a hub reads nothing again; an event while hidden waits until the page shows", async () => {
    const calls = limitsCalls();
    const card = await mount(withLive({}));
    await settle();
    expect(calls).toHaveLength(1);
    await card.rerender(withLive({limits: 0}));
    await settle();
    expect(calls).toHaveLength(1);

    setHidden(true);
    await card.rerender(withLive({limits: 1}));
    await card.rerender(withLive({limits: 2}));
    await settle();
    expect(calls).toHaveLength(1);
    await act(async () => setHidden(false));
    await settle();
    expect(calls).toHaveLength(2);
    await card.unmount();
  });

  test("with a hub that sends no events, the card reads on its timer", async () => {
    jest.useFakeTimers();
    const calls = limitsCalls();
    const card = await mount(withLive(undefined));
    await settle();
    expect(calls).toHaveLength(1);
    await act(async () => void jest.advanceTimersByTime(60_000));
    await settle();
    expect(calls).toHaveLength(2);
    await card.unmount();
  });

  test("the Trends card reads its two histories again on a usage event", async () => {
    jest.useFakeTimers();
    const calls = routeFetch({"/hub/api/usage/history": () => json({code: "not_found", message: "no database"}, 404)});
    const trends = (live: HubLive) => (
      <HubLiveContext.Provider value={live}>
        <TrendsCard root="/hub" />
      </HubLiveContext.Provider>
    );
    const card = await mount(trends({usage: 4}));
    await settle();
    expect(calls).toHaveLength(2);
    await act(async () => void jest.advanceTimersByTime(60 * 60_000));
    expect(calls).toHaveLength(2);
    await card.rerender(trends({usage: 5}));
    await settle();
    expect(calls).toHaveLength(4);
    await card.unmount();
  });
});
