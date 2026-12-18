import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {click, mount, settle} from "@/test/render";
import type {UsageHistory} from "@/lib/hub-usage";
import {TrendsCard} from "./trends-card";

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

describe("the Trends card", () => {
  test("shows the range's bars by agent, the cache hit rate and the year, and keeps what is picked", async () => {
    const calls = routeFetch({"/hub/api/usage/history": (request) => json(answer(new URL(request.url, "http://hub.test")))});
    const card = await mount(<TrendsCard root="/hub" />);
    await settle();
    const urls = calls.map((c) => new URL(c.url, "http://hub.test").searchParams.toString());
    expect(urls.some((u) => u.includes("range=30d") && u.includes("by=agent"))).toBe(true);
    expect(urls.some((u) => u.includes("range=365d") && !u.includes("by="))).toBe(true);

    const text = card.container.textContent ?? "";
    expect(text).toContain("Spend$6.00");
    expect(text).toContain("Cache hit rate80%");
    expect(text).toContain("Work time1h");
    expect(text).toContain("Kept since");
    const bars = card.container.querySelectorAll<HTMLElement>("[data-bar]");
    expect(bars).toHaveLength(2);
    expect(bars[1].getAttribute("aria-label")).toBe("Fri, Dec 18, 2026: $5.00; api $5.00");
    expect(bars[1].tabIndex).toBe(0);
    await act(async () => bars[1].focus());
    expect(card.container.querySelector('[role="tooltip"]')?.textContent).toContain("api");

    const legend = card.container.querySelector('[aria-label="Series"]')?.textContent ?? "";
    expect(legend).toContain("apihost-a$5.00");

    await click([...card.container.querySelectorAll('[role="radio"]')].find((b) => b.textContent === "Model"));
    await settle();
    expect(calls.some((c) => c.url.includes("by=model"))).toBe(true);
    await click([...card.container.querySelectorAll('[role="radio"]')].find((b) => b.textContent === "Tokens"));
    expect(JSON.parse(localStorage.getItem("agentapi.hub.trends") ?? "{}")).toEqual({range: "30d", by: "model", measure: "tokens"});
    expect(card.container.querySelector('[role="img"][aria-label^="Tokens each day of the last year"]')).not.toBeNull();
  });

  test("says why when the hub can't answer", async () => {
    routeFetch({"/hub/api/usage/history": () => json({code: "not_found", message: "no database"}, 404)});
    const card = await mount(<TrendsCard root="/hub" />);
    await settle();
    expect(card.container.textContent).toContain("Couldn't read the usage history");
  });
});
