// The hub's usage history (GET /api/usage/history) for the Usage page's
// Trends card: what the agents spent and the tokens they used each day of
// a range, split by agent, machine, provider, model or group, the year as
// a heatmap, and the range's cache hit rate. The hub keeps it for two
// years, from the summaries and, once per scope, from the instance's logs.

import type {HubWire} from "./hub";
import {hubCall} from "./hub-api";
import type {Activity} from "./hub-activity";
import {providerUsageLabel} from "./provider-usage";
import type {Fetcher} from "./http";

export type UsageHistory = HubWire["UsageHistory"];
export type UsageDay = HubWire["UsageDay"];
export type UsageSeries = HubWire["UsageSeries"];
export type UsageTokens = HubWire["SummaryTokens"];

// UsageRange is the range the bars show.
export type UsageRange = "7d" | "30d" | "90d" | "month" | "year";
export const usageRanges: {key: UsageRange; label: string; title: string}[] = [
  {key: "7d", label: "7 d", title: "The last 7 days"},
  {key: "30d", label: "30 d", title: "The last 30 days"},
  {key: "90d", label: "90 d", title: "The last 90 days"},
  {key: "month", label: "Month", title: "This month"},
  {key: "year", label: "Year", title: "This year"},
];

// UsageSplit is what splits the bars.
export type UsageSplit = "agent" | "machine" | "provider" | "model" | "group";
export const usageSplits: {key: UsageSplit; label: string}[] = [
  {key: "agent", label: "Agent"},
  {key: "machine", label: "Machine"},
  {key: "provider", label: "Provider"},
  {key: "model", label: "Model"},
  {key: "group", label: "Group"},
];

// UsageMeasure is what the bars and the heatmap measure.
export type UsageMeasure = "usd" | "tokens";
export const usageMeasures: {key: UsageMeasure; label: string}[] = [
  {key: "usd", label: "Cost"},
  {key: "tokens", label: "Tokens"},
];

// TrendsView is what the card shows, as the browser keeps it.
export interface TrendsView {
  range: UsageRange;
  by: UsageSplit;
  measure: UsageMeasure;
}

export const defaultTrendsView: TrendsView = {range: "30d", by: "agent", measure: "usd"};

// parseTrendsView reads what the browser kept; what it can't read is the
// default.
export function parseTrendsView(value: unknown): TrendsView {
  const v = (value ?? {}) as Partial<Record<keyof TrendsView, unknown>>;
  const pick = <T extends string>(given: unknown, options: {key: T}[], fallback: T): T =>
    options.some((o) => o.key === given) ? (given as T) : fallback;
  return {
    range: pick(v.range, usageRanges, defaultTrendsView.range),
    by: pick(v.by, usageSplits, defaultTrendsView.by),
    measure: pick(v.measure, usageMeasures, defaultTrendsView.measure),
  };
}

// The categorical colors of the series, in a fixed order (validated for
// adjacent stacks in both themes), and a neutral gray for Other.
export const SERIES_COLORS = {
  light: ["#257de0", "#f47230", "#00b894", "#f2a600", "#ee7fac", "#008a17", "#6a4ce2"],
  dark: ["#338ced", "#e76624", "#00a888", "#d28e05", "#e24d8b", "#0aac23", "#9887ef"],
};
// MAX_SERIES is how many series the bars draw apart; the rest add up in
// Other.
export const MAX_SERIES = SERIES_COLORS.light.length;
export const OTHER_KEY = "\u0000other";

// measureOf is a figure of measure.
export function measureOf(figures: {usd: number; tokens: UsageTokens}, measure: UsageMeasure): number {
  return measure === "usd" ? figures.usd : figures.tokens.total;
}

// cacheHitRate is the share of the input tokens read from the prompt
// cache: cache_read / (input + cache_read + cache_write); undefined
// without input.
export function cacheHitRate(tokens: UsageTokens): number | undefined {
  const input = tokens.input + tokens.cache_read + tokens.cache_write;
  return input > 0 ? tokens.cache_read / input : undefined;
}

// seriesName is how the card names a series of by.
export function seriesName(by: UsageSplit, series: {key: string; label: string}, providerNames?: ReadonlyMap<string, string>): string {
  if (series.key === OTHER_KEY) return series.label;
  switch (by) {
    case "provider":
      return series.key ? providerUsageLabel(series.key, providerNames) : "Not reported";
    case "group":
      return series.key ? series.label : "No group";
    case "model":
    case "machine":
      return series.key ? series.label : "Not reported";
    case "agent":
      return series.label || "Unnamed";
  }
}

// A series as the bars draw it: its key, name, machine (by agent) and
// color index (undefined for Other).
export interface StackSeries {
  key: string;
  name: string;
  machine?: string;
  color?: number;
  value: number;
}

// A day's bar: its segments, bottom first, in the order of the series.
export interface StackBar {
  date: string;
  total: number;
  segments: {key: string; value: number}[];
}

export interface Stack {
  series: StackSeries[];
  bars: StackBar[];
  max: number;
}

// stackOf lays the history out as stacked bars of measure: the series with
// the most spent first (the hub's order, whichever the measure, so a
// series keeps its color when the measure changes), at most MAX_SERIES of
// them, the rest in Other. A day's bar is its total, also where the
// series don't split it all.
export function stackOf(history: UsageHistory, by: UsageSplit, measure: UsageMeasure, providerNames?: ReadonlyMap<string, string>): Stack {
  const shown = history.series.filter((s) => measureOf(s, measure) > 0);
  const kept = shown.length > MAX_SERIES ? shown.slice(0, MAX_SERIES - 1) : shown;
  const keptKeys = new Set(kept.map((s) => s.key));
  const rest = shown.slice(kept.length);
  const series: StackSeries[] = kept.map((s, i) => ({key: s.key, name: seriesName(by, s, providerNames), machine: s.machine || undefined, color: i, value: measureOf(s, measure)}));
  if (rest.length > 0) {
    series.push({
      key: OTHER_KEY,
      name: `Other ${rest.length}`,
      value: rest.reduce((sum, s) => sum + measureOf(s, measure), 0),
    });
  }
  let max = 0;
  const bars = history.days.map((day): StackBar => {
    const values = new Map<string, number>();
    for (const point of day.series ?? []) {
      const key = keptKeys.has(point.key) ? point.key : OTHER_KEY;
      const value = measureOf(point, measure);
      if (value > 0) values.set(key, (values.get(key) ?? 0) + value);
    }
    const total = measureOf(day, measure);
    max = Math.max(max, total);
    return {date: day.date, total, segments: series.filter((s) => values.has(s.key)).map((s) => ({key: s.key, value: values.get(s.key) ?? 0}))};
  });
  return {series, bars, max};
}

// asActivity is the year's history as the Activity card's heatmap reads it.
export function asActivity(history: UsageHistory): Activity {
  return {
    days: history.days.map((d) => ({date: d.date, usd: d.usd, tokens: d.tokens, work_seconds: d.work_seconds})),
    since: history.since || history.to,
    time_zone: history.time_zone,
  };
}

// axisDates are the dates the bars' axis names: the first, the middle and
// the last.
export function axisDates(bars: StackBar[]): {index: number; date: string}[] {
  if (bars.length === 0) return [];
  const picks = bars.length < 3 ? [0, bars.length - 1] : [0, Math.floor((bars.length - 1) / 2), bars.length - 1];
  return [...new Set(picks)].map((index) => ({index, date: bars[index].date}));
}

// shortDate is a day as the axis says it: "Nov 10".
export function shortDate(date: string): string {
  return new Date(`${date}T00:00:00Z`).toLocaleDateString("en-US", {month: "short", day: "numeric", timeZone: "UTC"});
}

// parseUsage checks the hub's answer; undefined when it isn't one.
export function parseUsage(body: unknown): UsageHistory | undefined {
  const v = body as Partial<UsageHistory> | null;
  if (!v || !Array.isArray(v.days) || !Array.isArray(v.series) || typeof v.totals?.usd !== "number") return undefined;
  return v as UsageHistory;
}

// usagePath is the history's path for range, split by by (none for the
// totals only), in timeZone, as format.
export function usagePath(range: UsageRange | "365d", by: UsageSplit | undefined, timeZone: string, format?: "csv"): string {
  const query = new URLSearchParams({range, tz: timeZone});
  if (by) query.set("by", by);
  if (format) query.set("format", format);
  return `/api/usage/history?${query}`;
}

// fetchUsage reads the history; it throws ApiError.
export async function fetchUsage(root: string, range: UsageRange | "365d", by: UsageSplit | undefined, timeZone: string, fetcher?: Fetcher): Promise<UsageHistory> {
  const response = await hubCall(root, fetcher)(usagePath(range, by, timeZone));
  const history = parseUsage(await response.json().catch(() => null));
  if (!history) throw new Error("The hub's answer has no usage history.");
  return history;
}

// fetchUsageCSV reads the history as CSV, with the file name the hub
// gives it.
export async function fetchUsageCSV(root: string, range: UsageRange, by: UsageSplit, timeZone: string, fetcher?: Fetcher): Promise<{blob: Blob; name: string}> {
  const response = await hubCall(root, fetcher)(usagePath(range, by, timeZone, "csv"));
  const name = /filename="([^"]+)"/.exec(response.headers.get("Content-Disposition") ?? "")?.[1] ?? "tendyard-usage.csv";
  return {blob: await response.blob(), name};
}
