import {describe, expect, test} from "bun:test";
import {accountUsed, limitLine, lineAt, planName, sortAccounts, windowTone, windowUsed, type AccountLimits, type AccountLimitWindow} from "./hub-limits";

const now = Date.parse("2026-12-18T09:00:00Z");
const hours = (n: number) => new Date(now + n * 3600_000).toISOString();

const window = (id: string, used: number | undefined, resets = hours(2), status?: string): AccountLimitWindow => ({
  id,
  label: `${id} limit`,
  used_percent: used,
  resets_at: resets,
  status,
  reset: false,
  observed_at: hours(-1),
});

const account = (id: string, windows: AccountLimitWindow[], stale = false): AccountLimits => ({
  id,
  agent: "claude",
  label: `${id}@example.com`,
  names: [],
  instances: [],
  machines: [],
  stale,
  windows,
});

describe("windows", () => {
  test("a window that reset is empty", () => {
    expect(windowUsed(window("five_hour", 80, hours(-1)), now)).toBe(0);
    expect(windowTone(window("five_hour", 99, hours(-1)), now)).toBe("ok");
    expect(windowUsed(window("five_hour", 80), now)).toBe(80);
  });

  test("a limit reached without a share is full", () => {
    expect(windowUsed(window("five_hour", undefined, hours(1), "rejected"), now)).toBe(100);
    expect(windowTone(window("five_hour", undefined, hours(1), "rejected"), now)).toBe("danger");
    expect(windowTone(window("five_hour", 85), now)).toBe("warning");
  });
});

test("the closest to full first, the stale last", () => {
  const sorted = sortAccounts(
    [account("low", [window("a", 10)]), account("old", [window("a", 99)], true), account("high", [window("a", 10), window("b", 70)])],
    now,
  );
  expect(sorted.map((a) => a.id)).toEqual(["high", "low", "old"]);
  expect(accountUsed(sorted[0], now)).toBe(70);
});

test("planName", () => {
  expect(planName("max")).toBe("Max");
  expect(planName("team_plus")).toBe("Team Plus");
  expect(planName(undefined)).toBe("");
});

describe("limitLine", () => {
  const from = now - 14 * 24 * 3600_000;

  test("steps from sample to sample, and drops to 0 at a reset", () => {
    const line = limitLine(
      [
        {observed_at: hours(-10), used_percent: 20, resets_at: hours(-5)},
        {observed_at: hours(-4), used_percent: 5, resets_at: hours(1)},
      ],
      from,
      now,
    );
    expect(line).toEqual([
      {at: Date.parse(hours(-10)), used: 20},
      {at: Date.parse(hours(-5)), used: 20},
      {at: Date.parse(hours(-5)), used: 0},
      {at: Date.parse(hours(-4)), used: 0},
      {at: Date.parse(hours(-4)), used: 5},
      {at: now, used: 5},
    ]);
    expect(lineAt(line, Date.parse(hours(-6)))?.used).toBe(20);
    expect(lineAt(line, Date.parse(hours(-2)))?.used).toBe(5);
  });

  test("the sample before the days starts the line at their start", () => {
    const line = limitLine([{observed_at: new Date(from - 3600_000).toISOString(), used_percent: 40}], from, now);
    expect(line).toEqual([
      {at: from, used: 40},
      {at: now, used: 40},
    ]);
  });
});
