import {describe, expect, test} from "bun:test";
import {
  asActivity,
  axisDates,
  cacheHitRate,
  MAX_SERIES,
  OTHER_KEY,
  parseTrendsView,
  seriesName,
  stackOf,
  usagePath,
  type UsageHistory,
  type UsageTokens,
} from "./hub-usage";

const tokens = (input: number, cacheRead = 0, cacheWrite = 0, output = 0): UsageTokens => ({
  input,
  output,
  cache_read: cacheRead,
  cache_write: cacheWrite,
  total: input + output + cacheRead + cacheWrite,
});
const figures = (usd: number, t = 0) => ({usd, tokens: tokens(t), work_seconds: 0});

function history(series: {key: string; usd: number}[], days: {date: string; points: [string, number][]}[]): UsageHistory {
  return {
    range: "7d",
    by: "model",
    time_zone: "UTC",
    from: days[0]?.date ?? "",
    to: days.at(-1)?.date ?? "",
    since: days[0]?.date ?? "",
    totals: figures(series.reduce((sum, s) => sum + s.usd, 0)),
    series: series.map((s) => ({key: s.key, label: s.key, ...figures(s.usd, s.usd * 10)})),
    days: days.map((d) => ({
      date: d.date,
      ...figures(d.points.reduce((sum, [, usd]) => sum + usd, 0)),
      series: d.points.map(([key, usd]) => ({key, ...figures(usd, usd * 10)})),
    })),
  };
}

describe("the Trends card's bars", () => {
  test("the series the hub ordered, each with its color; past the colors, the rest in Other", () => {
    const keys = Array.from({length: MAX_SERIES + 2}, (_, i) => `m${i}`);
    const h = history(
      keys.map((key, i) => ({key, usd: 100 - i})),
      [{date: "2026-12-17", points: keys.map((key) => [key, 1])}, {date: "2026-12-18", points: [["m0", 3]]}],
    );
    const stack = stackOf(h, "model", "usd");
    expect(stack.series).toHaveLength(MAX_SERIES);
    expect(stack.series.at(-1)).toMatchObject({key: OTHER_KEY, name: "Other 3"});
    expect(stack.series.at(-1)?.color).toBeUndefined();
    expect(stack.series[0]).toMatchObject({key: "m0", color: 0});
    expect(stack.bars[0].segments.at(-1)).toEqual({key: OTHER_KEY, value: 3});
    expect(stack.bars[1]).toEqual({date: "2026-12-18", total: 3, segments: [{key: "m0", value: 3}]});
    expect(stack.max).toBe(MAX_SERIES + 2);
  });

  test("tokens keep the series' colors; one with none isn't drawn", () => {
    const h = history([{key: "a", usd: 2}, {key: "b", usd: 0}], [{date: "2026-12-18", points: [["a", 2]]}]);
    const stack = stackOf(h, "model", "tokens");
    expect(stack.series.map((s) => [s.key, s.color, s.value])).toEqual([["a", 0, 20]]);
    expect(stack.bars[0].total).toBe(0);
  });

  test("names: the agents' own provider, a group or model not reported", () => {
    const names = new Map([["gw", "Gateway"]]);
    expect(seriesName("provider", {key: "default", label: "default"}, names)).toBe("Own provider");
    expect(seriesName("provider", {key: "gw", label: "gw"}, names)).toBe("Gateway");
    expect(seriesName("provider", {key: "", label: ""})).toBe("Not reported");
    expect(seriesName("group", {key: "", label: ""})).toBe("No group");
    expect(seriesName("model", {key: "", label: ""})).toBe("Not reported");
    expect(seriesName("agent", {key: "host/api", label: "api"})).toBe("api");
  });

  test("the axis names the first, middle and last days", () => {
    const bars = ["a", "b", "c", "d", "e"].map((date) => ({date, total: 0, segments: []}));
    expect(axisDates(bars).map((d) => d.index)).toEqual([0, 2, 4]);
    expect(axisDates(bars.slice(0, 1)).map((d) => d.index)).toEqual([0]);
    expect(axisDates([])).toEqual([]);
  });
});

describe("the Trends card's figures", () => {
  test("the cache hit rate is the cache reads over the input", () => {
    expect(cacheHitRate(tokens(10, 80, 10, 500))).toBe(0.8);
    expect(cacheHitRate(tokens(0, 0, 0, 5))).toBeUndefined();
  });

  test("the year as the Activity card's heatmap reads it", () => {
    const h = history([{key: "a", usd: 1}], [{date: "2026-12-18", points: [["a", 1]]}]);
    const activity = asActivity({...h, since: ""});
    expect(activity.since).toBe("2026-12-18");
    expect(activity.days[0]).toEqual({date: "2026-12-18", usd: 1, tokens: tokens(0), work_seconds: 0});
  });

  test("the path and the view kept in the browser", () => {
    expect(usagePath("30d", "model", "Asia/Taipei", "csv")).toBe("/api/usage/history?range=30d&tz=Asia%2FTaipei&by=model&format=csv");
    expect(usagePath("365d", undefined, "UTC")).toBe("/api/usage/history?range=365d&tz=UTC");
    expect(parseTrendsView({range: "year", by: "group", measure: "tokens"})).toEqual({range: "year", by: "group", measure: "tokens"});
    expect(parseTrendsView({range: "2d", by: 3})).toEqual({range: "30d", by: "agent", measure: "usd"});
    expect(parseTrendsView(undefined)).toEqual({range: "30d", by: "agent", measure: "usd"});
  });
});
