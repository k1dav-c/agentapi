import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {click, mount, settle} from "@/test/render";
import type {UsageHistory} from "@/lib/hub-usage";
import type {HubInstance} from "@/lib/hub";
import {hubInstance, summary} from "@/lib/hub-fixtures";
import {UsageCard} from "./usage-card";

withDOM();

afterEach(() => {
  restoreFetch();
  localStorage.clear();
});

const tokens = (input: number, cacheRead: number) => ({input, output: 0, cache_read: cacheRead, cache_write: 0, total: input + cacheRead});

// The history of range, split by by: two agents on two days.
function answer(url: URL): UsageHistory {
  const range = url.searchParams.get("range") ?? "30d";
  const by = url.searchParams.get("by") ?? undefined;
  const split = by !== undefined;
  return {
    range,
    by,
    time_zone: "UTC",
    from: "2026-12-17",
    to: "2026-12-18",
    since: "2026-10-01",
    totals: {usd: 6, tokens: tokens(20, 80), work_seconds: 3600},
    series: split
      ? [
          {key: "host-a/api", label: "api", machine: "host-a", usd: 5, tokens: tokens(10, 40), work_seconds: 3600},
          {key: "host-b/web", label: "web", machine: "host-b", usd: 1, tokens: tokens(10, 40), work_seconds: 0},
        ]
      : [],
    days: [
      {date: "2026-12-17", usd: 1, tokens: tokens(10, 40), work_seconds: 0, series: split ? [{key: "host-b/web", usd: 1, tokens: tokens(10, 40), work_seconds: 0}] : undefined},
      {date: "2026-12-18", usd: 5, tokens: tokens(10, 40), work_seconds: 3600, series: split ? [{key: "host-a/api", usd: 5, tokens: tokens(10, 40), work_seconds: 3600}] : undefined},
    ],
  };
}

// api, which has a day and a week now beside its range.
const api = (overrides: Partial<HubInstance> = {}) =>
  hubInstance("a", {
    name: "api",
    hostname: "host-a",
    agent_type: "claude",
    summary: summary({spend: {day_usd: 2, week_usd: 4, scope: "s1", updated_at: "2026-12-18T11:00:00Z", day_tokens: tokens(4, 6), week_tokens: tokens(20, 30)}}),
    ...overrides,
  });

const history = (request: {url: string}) => json(answer(new URL(request.url, "http://hub.test")));
const radio = (container: HTMLElement, label: string) => [...container.querySelectorAll('[role="radio"]')].find((b) => b.textContent === label);
const row = (container: HTMLElement, key: string) => [...(container.querySelector(`[data-usage-row="${key}"]`)?.querySelectorAll("td") ?? [])].map((td) => td.textContent);

describe("the Spend & tokens card", () => {
  test("shows each period, the range's bars and each agent's figures beside its color, and keeps what is picked", async () => {
    const calls = routeFetch({"/hub/api/usage/history": history});
    const opened: string[] = [];
    const card = await mount(<UsageCard root="/hub" instances={[api()]} onOpen={(id) => opened.push(id)} />);
    await settle();
    expect(calls.map((c) => c.url)).toHaveLength(1);
    expect(calls[0].url).toContain("range=30d");

    const text = card.container.textContent ?? "";
    expect(text).toContain("24 hours$2.0010 tokens");
    expect(text).toContain("7 days$4.0050 tokens");
    expect(text).toContain("30 days$6.00100 tokens");
    expect(text).toContain("Cache hits80%");
    expect(text).toContain("1 of 1 agents report spend; kept since");
    const bars = card.container.querySelectorAll<HTMLElement>("[data-bar]");
    expect(bars).toHaveLength(2);
    expect(bars[1].getAttribute("aria-label")).toBe("Fri, Dec 18, 2026: $5.00; api $5.00");
    await act(async () => bars[1].focus());
    expect(card.container.querySelector('[role="tooltip"]')?.textContent).toContain("api");

    // web isn't connected: it has the range alone.
    expect(row(card.container, "host-a/api")).toEqual(["apihost-a", "$2.00", "$4.00", "$5.00"]);
    expect(row(card.container, "host-b/web")).toEqual(["webhost-b", "–", "–", "$1.00"]);
    await click(card.container.querySelector('[data-usage-row="host-a/api"] button'));
    expect(opened).toEqual(["a"]);

    await click(radio(card.container, "Tokens"));
    expect(row(card.container, "host-a/api")).toEqual(["apihost-a", "10", "50", "50"]);
    expect(card.container.querySelector('[aria-label="By kind"]')?.textContent).toContain("Cache read63080");
    await click(radio(card.container, "Model"));
    await settle();
    expect(calls.some((c) => c.url.includes("by=model"))).toBe(true);
    // A model has figures of the range alone.
    expect(card.container.querySelector('[aria-label="By model"] thead')?.textContent).toBe("Model30 days");
    expect(JSON.parse(localStorage.getItem("agentapi.hub.trends") ?? "{}")).toEqual({range: "30d", by: "model", measure: "tokens"});
    await card.unmount();
  });

  test("7 days are the range's, once", async () => {
    localStorage.setItem("agentapi.hub.trends", JSON.stringify({range: "7d", by: "agent", measure: "usd"}));
    routeFetch({"/hub/api/usage/history": history});
    const card = await mount(<UsageCard root="/hub" instances={[api()]} onOpen={() => {}} />);
    await settle();
    expect(card.container.querySelector("thead")?.textContent).toBe("Agent24 hours7 days");
    expect(row(card.container, "host-a/api")).toEqual(["apihost-a", "$2.00", "$5.00"]);
    await card.unmount();
  });

  test("without a history, says why and shows what the agents report", async () => {
    routeFetch({"/hub/api/usage/history": () => json({code: "not_found", message: "no database"}, 404)});
    const card = await mount(<UsageCard root="/hub" instances={[api()]} onOpen={() => {}} />);
    await settle();
    expect(card.container.textContent).toContain("Couldn't read the usage history: no database");
    expect(row(card.container, "host-a/api")).toEqual(["apihost-a", "$2.00", "$4.00"]);
    await card.unmount();
  });

  test("folded, its title and the range's figure", async () => {
    routeFetch({"/hub/api/usage/history": history});
    const card = await mount(<UsageCard root="/hub" instances={[api()]} onOpen={() => {}} fold={{folded: true, onToggle() {}}} />);
    await settle();
    expect(card.container.textContent).toContain("$6.00 in 30 days");
    expect(card.container.querySelector("table")).toBeNull();
    await card.unmount();
  });
});
