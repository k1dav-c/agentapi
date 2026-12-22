import { describe, expect, test } from "bun:test";
import { coldCache, contextPercent, formatResetIn, fullestLimit, usageTone, windowPace } from "./usage";

describe("usage", () => {
  test("context percent", () => {
    expect(contextPercent({ used: 41000, size: 200000 })).toBeCloseTo(20.5);
    expect(contextPercent({ used: 5, size: 0 })).toBe(0);
    expect(contextPercent({ used: 300, size: 200 })).toBe(100);
  });

  test("tone", () => {
    expect(usageTone(12)).toBe("ok");
    expect(usageTone(12, "allowed_warning")).toBe("warning");
    expect(usageTone(85)).toBe("warning");
    expect(usageTone(96)).toBe("danger");
    expect(usageTone(undefined, "rejected")).toBe("danger");
  });

  test("reset", () => {
    const now = Date.parse("2026-10-17T10:00:00Z");
    expect(formatResetIn("2026-10-17T10:30:00Z", now)).toBe("in 30m");
    expect(formatResetIn("2026-10-17T12:13:00Z", now)).toBe("in 2h 13m");
    expect(formatResetIn("2026-10-20T14:00:00Z", now)).toBe("in 3d 4h");
    expect(formatResetIn("2026-10-17T09:00:00Z", now)).toBe("resetting");
    expect(formatResetIn(undefined, now)).toBe("");
  });

  test("where now is in a window", () => {
    const now = Date.parse("2026-10-17T10:00:00Z");
    const week = 7 * 24 * 3600;
    expect(windowPace({ resets_at: "2026-10-18T00:00:00Z", window_seconds: week }, now)?.label).toBe("day 7 of 7");
    expect(windowPace({ resets_at: "2026-10-20T22:00:00Z", window_seconds: week }, now)).toEqual({ percent: 50, label: "day 4 of 7" });
    expect(windowPace({ resets_at: "2026-10-17T12:30:00Z", window_seconds: 5 * 3600 }, now)).toEqual({ percent: 50, label: "hour 3 of 5" });
    expect(windowPace({ resets_at: "2026-10-17T10:15:00Z", window_seconds: 1800 }, now)).toEqual({ percent: 50, label: "minute 16 of 30" });
    // Just started, by a clock ahead of this one.
    expect(windowPace({ resets_at: "2026-10-17T15:01:00Z", window_seconds: 5 * 3600 }, now)).toEqual({ percent: 0, label: "hour 1 of 5" });
    // Over, or not known.
    expect(windowPace({ resets_at: "2026-10-17T10:00:00Z", window_seconds: 1800 }, now)).toBeUndefined();
    expect(windowPace({ resets_at: "2026-10-18T00:00:00Z" }, now)).toBeUndefined();
    expect(windowPace({ window_seconds: week }, now)).toBeUndefined();
  });

  test("fullest limit", () => {
    expect(fullestLimit([{ id: "a", label: "A", used_percent: 12 }, { id: "b", label: "B", used_percent: 27 }])?.id).toBe("b");
    expect(fullestLimit([{ id: "a", label: "A" }])?.id).toBe("a");
    expect(fullestLimit(undefined)).toBeUndefined();
  });
  test("cold cache", () => {
    const now = Date.parse("2026-10-17T10:00:00Z");
    const usage = {
      context: { used: 120_000, size: 200_000 },
      prompt_cache: { ttl_seconds: 3600, expires_at: "2026-10-17T09:48:00Z" },
    };
    expect(coldCache(usage, now)).toEqual({ expiredAt: Date.parse("2026-10-17T09:48:00Z"), tokens: 120_000 });
    // Still warm.
    expect(coldCache(usage, Date.parse("2026-10-17T09:47:00Z"))).toBeNull();
    // Too little context to bother.
    expect(coldCache({ ...usage, context: { used: 8_000, size: 200_000 } }, now)).toBeNull();
    // Agents that don't report their cache.
    expect(coldCache({ context: usage.context }, now)).toBeNull();
    expect(coldCache(null, now)).toBeNull();
  });
});
