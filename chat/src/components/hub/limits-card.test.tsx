import {describe, expect, test} from "bun:test";
import {renderToStaticMarkup} from "react-dom/server";
import type {AccountLimits} from "@/lib/hub-limits";
import {LimitsView, Sparkline} from "./limits-card";

const now = Date.parse("2026-12-18T09:00:00Z");
const at = (hours: number) => new Date(now + hours * 3600_000).toISOString();

const accounts: AccountLimits[] = [
  {
    id: "dev",
    agent: "claude",
    label: "dev@example.com",
    email: "dev@example.com",
    plan: "max",
    names: ["default", "work"],
    instances: [
      {id: "a", name: "api", hostname: "m1", account: "default", connected: true, last_seen: at(0)},
      {id: "b", name: "web", hostname: "m2", account: "work", connected: true, last_seen: at(0)},
    ],
    machines: ["m1", "m2"],
    stale: false,
    observed_at: at(-0.1),
    windows: [
      {id: "seven_day", label: "Weekly limit", used_percent: 40, resets_at: at(50), window_seconds: 7 * 24 * 3600, reset: false, observed_at: at(0)},
      {id: "five_hour", label: "5-hour limit", used_percent: 91, resets_at: at(2 + 1 / 6), status: "allowed_warning", reset: false, observed_at: at(0)},
    ],
  },
  {
    id: "old",
    agent: "codex",
    label: "old@example.com",
    names: [],
    instances: [],
    machines: [],
    stale: true,
    observed_at: at(-72),
    windows: [{id: "primary", label: "5-hour limit", used_percent: 99, resets_at: at(-60), window_seconds: 5 * 3600, reset: true, observed_at: at(-72)}],
  },
];

const text = (html: string) => html.replace(/<[^>]+>/g, " ").replace(/\s+/g, " ");

describe("LimitsView", () => {
  test("nothing without accounts", () => {
    expect(renderToStaticMarkup(<LimitsView root="" accounts={[]} now={now} />)).toBe("");
  });

  test("an account per row, the fullest window first, the stale dimmed last", () => {
    const html = renderToStaticMarkup(<LimitsView root="" accounts={[...accounts].reverse()} now={now} />);
    const shown = text(html);
    expect(shown).toContain("Limits");
    expect(shown.indexOf("dev@example.com")).toBeLessThan(shown.indexOf("old@example.com"));
    expect(shown.indexOf("5-hour limit")).toBeLessThan(shown.indexOf("Weekly limit"));
    expect(shown).toContain("91%");
    expect(shown).toContain("resets in 2h 10m");
    expect(shown).toContain("Max");
    expect(shown).toContain("2 agents on 2 machines");
    expect(shown).toContain("as default, work");
    expect(shown).toContain("last seen 3d ago");
    expect(shown).toContain("reset");
    expect(html).toContain('data-stale="true"');
    expect(html).toContain("bg-status-warning");
  });

  test("a tick at now in the windows whose length is known", () => {
    const html = renderToStaticMarkup(<LimitsView root="" accounts={accounts} now={now} />);
    // Not in the 5-hour one, without a length, nor in the one that reset.
    expect(html.match(/data-usage-now/g)).toHaveLength(1);
    expect(text(html)).toContain("Now: day 5 of 7");
  });

  test("folded, the fullest of the fresh accounts", () => {
    const html = renderToStaticMarkup(<LimitsView root="" accounts={accounts} now={now} fold={{folded: true, onToggle: () => {}}} />);
    expect(text(html)).toContain("91% at most");
    expect(html).not.toContain("data-limits-account");
  });
});

test("Sparkline draws the window's line", () => {
  const html = renderToStaticMarkup(
    <Sparkline window={accounts[0].windows[1]} samples={[{observed_at: at(-30), used_percent: 20, resets_at: at(-25)}, {observed_at: at(-3), used_percent: 91}]} now={now} />,
  );
  expect(html).toContain("<path");
  expect(html).toContain("at most 91% used");
  expect(text(html)).toContain("now · 91%");
});
