import {afterEach, describe, expect, mock, test} from "bun:test";
import React from "react";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {click, mount, settle, type} from "@/test/render";
import {personLink, spendStack, type Stats} from "@/lib/org-stats";
import {StatsPage} from "./stats-page";

withDOM();
mock.module("@radix-ui/react-use-layout-effect", () => ({useLayoutEffect: React.useLayoutEffect}));
afterEach(() => {
  restoreFetch();
  document.body.innerHTML = "";
});

const figures = {usd: 12.5, tokens: 3_000_000, work_seconds: 7200, completed: 4, failed: 1, limited: 0, handed_out: 2};
const nothing = {usd: 0, tokens: 0, work_seconds: 0, completed: 0, failed: 0, limited: 0, handed_out: 0};
const lists = {
  agents: [{key: "claude", people: 1, ...figures}],
  models: [{key: "other", people: 1, ...figures}],
  features: [{name: "file.open", surface: "chat", people: 1, count: 9}],
};
const stats = {
  organization: "Acme",
  range: "30d",
  active: 1,
  keep_days: 400,
  ...figures,
  ...lists,
  days: [
    {day: "2027-01-03", usd: 0},
    {day: "2027-01-04", usd: 12.5},
  ],
  people: [
    {id: "a", name: "Robin", active_days: 3, phone: 3, desktop: 1, reported_at: "2027-01-05T00:10:00Z", ...figures, ...lists},
    {id: "b", name: "Sam", active_days: 0, phone: 0, desktop: 0, ...nothing, agents: [], models: [], features: []},
  ],
  unused: [{name: "chat.search", surface: "chat"}],
} as unknown as Stats;

const button = (name: string) => [...document.querySelectorAll("button")].find((b) => b.textContent?.trim().startsWith(name))!;

describe("the organization's statistics", () => {
  test("signs in, then shows everyone's figures and a person's", async () => {
    let signedIn = false;
    routeFetch({
      "GET /api/stats": () => (signedIn ? json(stats) : json({error: "sign in"}, 401)),
      "POST /api/session": () => {
        signedIn = true;
        return json({authenticated: true});
      },
    });
    const page = await mount(<StatsPage />);
    await settle();
    await type(document.querySelector("#stats-token"), "t");
    await click(button("Sign in"));
    await settle();
    const text = () => page.container.textContent ?? "";
    expect(text()).toContain("1 of 2 report");
    expect(text()).toContain("4 done · 1 failed · 0 hit a limit");
    expect(text()).toContain("Other models");
    expect(text()).toContain("Used by nobody: 1");
    expect(text()).toContain("Samnot reporting");
    await click(button("Robin"));
    expect(text()).toContain("75% on a phone");
    await page.unmount();
  });

  test("a person's link shows once, after adding them", async () => {
    const calls = routeFetch({
      "GET /api/stats": () => json(stats),
      "POST /api/people": () => json({id: "c", name: "Kim", key: "tds_secret"}),
    });
    const page = await mount(<StatsPage />);
    await settle();
    await type(document.querySelector('[aria-label="Name"]'), "Kim");
    await click(button("Add"));
    await settle();
    expect(JSON.parse(String(calls.find((call) => call.init.method === "POST")?.init.body))).toEqual({name: "Kim"});
    expect(document.querySelector("[data-person-link]")?.textContent).toEndWith("/join#tds_secret");
    await page.unmount();
  });
});

test("the link and the bars", () => {
  expect(personLink("https://stats.example.com", "tds_x")).toBe("https://stats.example.com/join#tds_x");
  const stack = spendStack(stats);
  expect(stack.max).toBe(12.5);
  expect(stack.bars.map((bar) => bar.segments.length)).toEqual([0, 1]);
});
