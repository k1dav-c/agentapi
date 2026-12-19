"use client";

// The overview's Trends card: what the agents spent, or the tokens they
// used, each day of a range as stacked bars split by agent, machine,
// provider, model or group (GET /api/usage/history), the range's cache
// hit rate and work time, the last year as a heatmap, and the range as CSV.

import {useCallback, useEffect, useMemo, useRef, useState} from "react";
import {Download} from "lucide-react";
import {activityGrid, browserTimeZone, formatDate, levelOf, levelThresholds} from "@/lib/hub-activity";
import {formatTokens, formatUSD, formatUSDShort} from "@/lib/format";
import {formatWork} from "@/lib/hub-work";
import {useHubSetting} from "@/lib/hub-settings";
import {
  asActivity,
  axisDates,
  cacheHitRate,
  fetchUsage,
  fetchUsageCSV,
  measureOf,
  SERIES_COLORS,
  shortDate,
  stackOf,
  usageMeasures,
  usageRanges,
  usageSplits,
  type Stack,
  type StackSeries,
  type UsageHistory,
  type UsageMeasure,
  type UsageRange,
  type UsageSplit,
} from "@/lib/hub-usage";
import {ApiError} from "@/lib/http";
import {cn} from "@/lib/utils";
import {levelClass} from "./activity-card";
import {FoldHeading, type Fold} from "./overview-cards";

// How often the card reads the history again while it shows.
const REFRESH_MS = 10 * 60 * 1000;

// useUsage reads the history of range, split by by, in the browser's time
// zone: now, every REFRESH_MS, and when the page comes back into view. A
// time zone the hub doesn't know falls back to UTC.
function useUsage(root: string, range: UsageRange | "365d", by: UsageSplit | undefined): {history?: UsageHistory; error?: string; zone: string} {
  const [state, setState] = useState<{history?: UsageHistory; error?: string; zone: string}>({zone: "UTC"});
  const load = useCallback(async () => {
    let zone = browserTimeZone();
    try {
      let history: UsageHistory;
      try {
        history = await fetchUsage(root, range, by, zone);
      } catch (error) {
        if (!(error instanceof ApiError && error.status === 400) || zone === "UTC") throw error;
        zone = "UTC";
        history = await fetchUsage(root, range, by, zone);
      }
      setState({history, zone});
    } catch (error) {
      setState((last) => ({...last, error: error instanceof Error ? error.message : String(error)}));
    }
  }, [root, range, by]);
  useEffect(() => {
    void load();
    const timer = setInterval(() => void load(), REFRESH_MS);
    const onVisible = () => {
      if (document.visibilityState === "visible") void load();
    };
    window.addEventListener("focus", onVisible);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      clearInterval(timer);
      window.removeEventListener("focus", onVisible);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [load]);
  // The last answer stays until the next one comes.
  return {history: state.history, error: state.error, zone: state.zone};
}

// formatMeasure is a figure of measure, in full or short.
function formatMeasure(value: number, measure: UsageMeasure, short = false): string {
  if (measure === "tokens") return formatTokens(value);
  return short ? formatUSDShort(value) : formatUSD(value);
}

// rangeWords says a range after a figure: "in 30 days", "this month".
function rangeWords(range: UsageRange): string {
  switch (range) {
    case "month":
      return "this month";
    case "year":
      return "this year";
    default:
      return `in ${range.slice(0, -1)} days`;
  }
}

// TrendsCard reads the usage history from the hub at root and shows it.
export function TrendsCard({root, fold, providerNames}: {root: string; fold?: Fold; providerNames?: ReadonlyMap<string, string>}) {
  const [view, setView] = useHubSetting("trends");
  const {history, error, zone} = useUsage(root, view.range, view.by);
  const {history: year} = useUsage(root, "365d", undefined);
  if (!history) {
    if (!error) return null;
    return (
      <section className="mt-10" aria-labelledby="hub-trends">
        <FoldHeading id="hub-trends" title="Trends" note="Spend and tokens each day, kept for two years" fold={fold} headline="" />
        {!fold?.folded && <p className="mt-3 text-sm text-muted-foreground">Couldn&apos;t read the usage history: {error}</p>}
      </section>
    );
  }
  return (
    <TrendsView
      history={history}
      year={year}
      range={view.range}
      by={view.by}
      measure={view.measure}
      onChange={(change) => setView((last) => ({...last, ...change}))}
      fold={fold}
      providerNames={providerNames}
      onExport={() => fetchUsageCSV(root, view.range, view.by, zone)}
    />
  );
}

// Segmented is a row of choices, one picked.
function Segmented<T extends string>({label, options, value, onChange}: {label: string; options: {key: T; label: string; title?: string}[]; value: T; onChange: (value: T) => void}) {
  return (
    <div role="radiogroup" aria-label={label} className="flex rounded-lg border bg-muted/40 p-0.5 text-xs">
      {options.map((o) => (
        <button
          key={o.key}
          type="button"
          role="radio"
          aria-checked={value === o.key}
          title={o.title}
          onClick={() => onChange(o.key)}
          className={cn(
            "rounded-md px-2.5 py-1 font-medium whitespace-nowrap text-muted-foreground outline-none transition-colors hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50",
            value === o.key && "bg-background text-foreground shadow-xs",
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

// seriesStyle colors a series' mark in both themes; Other is gray.
function seriesStyle(series: StackSeries | undefined): {className: string; style?: React.CSSProperties} {
  if (series?.color === undefined) return {className: "bg-muted-foreground/40"};
  return {
    className: "bg-(--series-light) dark:bg-(--series-dark)",
    style: {"--series-light": SERIES_COLORS.light[series.color], "--series-dark": SERIES_COLORS.dark[series.color]} as React.CSSProperties,
  };
}

// TrendsView is the card of history, with year's heatmap.
export function TrendsView({
  history,
  year,
  range,
  by,
  measure,
  onChange,
  fold,
  providerNames,
  onExport,
}: {
  history: UsageHistory;
  year?: UsageHistory;
  range: UsageRange;
  by: UsageSplit;
  measure: UsageMeasure;
  onChange: (change: Partial<{range: UsageRange; by: UsageSplit; measure: UsageMeasure}>) => void;
  fold?: Fold;
  providerNames?: ReadonlyMap<string, string>;
  onExport?: () => Promise<{blob: Blob; name: string}>;
}) {
  const stack = useMemo(() => stackOf(history, by, measure, providerNames), [history, by, measure, providerNames]);
  const total = measureOf(history.totals, measure);
  const rate = cacheHitRate(history.totals.tokens);
  const [exporting, setExporting] = useState<string | undefined>();

  const exportCSV = async () => {
    if (!onExport) return;
    setExporting("");
    try {
      const {blob, name} = await onExport();
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = name;
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      setExporting(undefined);
    } catch (error) {
      setExporting(error instanceof Error ? error.message : String(error));
    }
  };

  return (
    <section className="mt-10" aria-labelledby="hub-trends">
      <FoldHeading id="hub-trends" title="Trends" note="Spend and tokens each day, kept for two years" fold={fold} headline={`${formatMeasure(total, measure)} ${rangeWords(range)}`}>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Segmented label="Range" options={usageRanges} value={range} onChange={(value) => onChange({range: value})} />
          <Segmented label="Measure" options={usageMeasures} value={measure} onChange={(value) => onChange({measure: value})} />
        </div>
      </FoldHeading>
      {!fold?.folded && (
        <div id="hub-trends-body" className="mt-3 rounded-2xl border bg-card p-5 shadow-xs">
          <div className="flex flex-wrap items-end justify-between gap-x-8 gap-y-3">
            <dl className="flex flex-wrap gap-x-8 gap-y-3">
              <div>
                <dt className="text-xs text-muted-foreground">{measure === "usd" ? "Spend" : "Tokens"}</dt>
                <dd className="text-3xl font-semibold tracking-tight tabular-nums" title={measure === "tokens" ? `${history.totals.tokens.total.toLocaleString("en-US")} tokens` : undefined}>
                  {formatMeasure(total, measure)}
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">{measure === "usd" ? "Tokens" : "Spend"}</dt>
                <dd className="text-xl font-semibold tabular-nums">{measure === "usd" ? formatTokens(history.totals.tokens.total) : formatUSD(history.totals.usd)}</dd>
              </div>
              <div title="The share of the input tokens read from the prompt cache: cache reads over input, cache reads and cache writes">
                <dt className="text-xs text-muted-foreground">Cache hit rate</dt>
                <dd className="text-xl font-semibold tabular-nums">{rate === undefined ? "–" : `${Math.round(rate * 100)}%`}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Work time</dt>
                <dd className="text-xl font-semibold tabular-nums">{formatWork(history.totals.work_seconds)}</dd>
              </div>
            </dl>
            <div className="flex flex-wrap items-center gap-2">
              <Segmented label="Split by" options={usageSplits} value={by} onChange={(value) => onChange({by: value})} />
              {onExport && (
                <button
                  type="button"
                  onClick={() => void exportCSV()}
                  disabled={exporting === ""}
                  className="flex items-center gap-1.5 rounded-lg border bg-muted/40 px-2.5 py-1 text-xs font-medium text-muted-foreground outline-none transition-colors hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:opacity-60"
                >
                  <Download aria-hidden="true" className="size-3.5" />
                  Export CSV
                </button>
              )}
            </div>
          </div>
          {exporting && <p className="mt-2 text-xs text-destructive">Couldn&apos;t export: {exporting}</p>}
          <Bars stack={stack} measure={measure} />
          <Legend stack={stack} measure={measure} />
          {year && <YearHeatmap year={year} measure={measure} />}
          <p className="mt-3 text-xs text-muted-foreground">
            {history.since ? `Kept since ${formatDate(history.since)}` : "Nothing kept yet"}; each scope&apos;s spend counts once, at list prices. Work time isn&apos;t split by provider or model.
          </p>
        </div>
      )}
    </section>
  );
}

// Bars are the days' stacked bars, one tab stop: the arrow keys move
// along them, each one's figures in its tooltip and label.
function Bars({stack, measure}: {stack: Stack; measure: UsageMeasure}) {
  const {bars, max, series} = stack;
  const byKey = useMemo(() => new Map(series.map((s) => [s.key, s])), [series]);
  const [active, setActive] = useState(bars.length - 1);
  const [tip, setTip] = useState<{index: number; left: number; right: number} | undefined>();
  const wrapper = useRef<HTMLDivElement>(null);
  const dense = bars.length > 60;
  const at = Math.min(active, bars.length - 1);

  const label = (index: number) => {
    const bar = bars[index];
    const parts = bar.segments.map((s) => `${byKey.get(s.key)?.name ?? s.key} ${formatMeasure(s.value, measure)}`);
    return `${formatDate(bar.date)}: ${formatMeasure(bar.total, measure)}${parts.length > 0 ? `; ${parts.join(", ")}` : ""}`;
  };
  const show = (index: number, element: HTMLElement) => {
    const box = wrapper.current?.getBoundingClientRect();
    const cell = element.getBoundingClientRect();
    if (box) setTip({index, left: cell.left - box.left, right: cell.right - box.left});
  };
  const move = (index: number) => {
    const next = Math.max(0, Math.min(bars.length - 1, index));
    setActive(next);
    const element = wrapper.current?.querySelector<HTMLElement>(`[data-bar="${next}"]`);
    element?.focus();
    if (element) show(next, element);
  };
  const onKeyDown = (event: React.KeyboardEvent) => {
    const step: Record<string, number> = {ArrowLeft: -1, ArrowRight: 1};
    if (event.key in step) move(at + step[event.key]);
    else if (event.key === "Home") move(0);
    else if (event.key === "End") move(bars.length - 1);
    else return;
    event.preventDefault();
  };

  const tipBar = tip ? bars[tip.index] : undefined;
  const width = wrapper.current?.clientWidth ?? 0;
  return (
    <div ref={wrapper} className="relative mt-5">
      <div className="flex items-baseline justify-between text-[10px] text-muted-foreground tabular-nums" aria-hidden="true">
        <span>{max > 0 ? formatMeasure(max, measure, true) : ""}</span>
      </div>
      <div
        role="group"
        aria-label={`${measure === "usd" ? "Spend" : "Tokens"} each day`}
        onKeyDown={onKeyDown}
        onMouseLeave={() => setTip(undefined)}
        className={cn("relative flex h-44 items-end border-b", bars.length > 120 ? "gap-0" : dense ? "gap-px" : "gap-[3px]")}
      >
        <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-0 border-t border-dashed border-border" />
        {bars.map((bar, index) => (
          <div
            key={bar.date}
            data-bar={index}
            role="img"
            tabIndex={index === at ? 0 : -1}
            aria-label={label(index)}
            onMouseEnter={(event) => show(index, event.currentTarget)}
            onFocus={(event) => {
              setActive(index);
              show(index, event.currentTarget);
            }}
            onBlur={() => setTip(undefined)}
            className="flex h-full min-w-0 flex-1 flex-col justify-end rounded-t-[4px] outline-none focus-visible:ring-2 focus-visible:ring-ring hover:bg-foreground/[0.04]"
          >
            {bar.total > 0 && (
              <div
                className={cn("flex min-h-px flex-col-reverse overflow-hidden rounded-t-[4px]", dense ? "gap-0" : "gap-[2px]")}
                style={{height: `${(bar.total / max) * 100}%`}}
              >
                {bar.segments.length === 0 ? (
                  <div className="grow bg-muted-foreground/40" />
                ) : (
                  bar.segments.map((segment) => {
                    const {className, style} = seriesStyle(byKey.get(segment.key));
                    return <div key={segment.key} className={cn("min-h-0 basis-0", className)} style={{...style, flexGrow: segment.value}} />;
                  })
                )}
              </div>
            )}
          </div>
        ))}
      </div>
      <div className="relative mt-1 h-4 text-[10px] text-muted-foreground" aria-hidden="true">
        {axisDates(bars).map(({index, date}) => (
          <span
            key={date}
            className={cn("absolute whitespace-nowrap", index === 0 ? "left-0" : index === bars.length - 1 ? "right-0" : "-translate-x-1/2")}
            style={index === 0 || index === bars.length - 1 ? undefined : {left: `${((index + 0.5) / bars.length) * 100}%`}}
          >
            {shortDate(date)}
          </span>
        ))}
      </div>
      {tipBar && tip && <BarTooltip bar={tipBar} byKey={byKey} measure={measure} left={tip.left} right={tip.right} width={width} />}
    </div>
  );
}

// BarTooltip says a day's total and its series, the most first: beside
// its bar, toward the middle of the chart, so it covers neither the bar
// nor the controls above.
function BarTooltip({
  bar,
  byKey,
  measure,
  left,
  right,
  width,
}: {
  bar: Stack["bars"][number];
  byKey: Map<string, StackSeries>;
  measure: UsageMeasure;
  // The bar's edges in the chart.
  left: number;
  right: number;
  width: number;
}) {
  const tipWidth = 208;
  const gap = 8;
  const x = left + right < width ? Math.min(right + gap, Math.max(0, width - tipWidth)) : Math.max(0, left - gap - tipWidth);
  const segments = [...bar.segments].sort((a, b) => b.value - a.value);
  return (
    <div
      role="tooltip"
      className="pointer-events-none absolute top-6 z-10 w-52 rounded-lg border bg-popover px-3 py-2 text-xs text-popover-foreground shadow-md"
      style={{left: x}}
    >
      <p className="flex justify-between gap-3 font-semibold">
        <span>{formatDate(bar.date)}</span>
        <span className="tabular-nums">{formatMeasure(bar.total, measure)}</span>
      </p>
      {segments.length > 0 && (
        <ul className="mt-1 space-y-0.5">
          {segments.map((segment) => {
            const series = byKey.get(segment.key);
            const {className, style} = seriesStyle(series);
            return (
              <li key={segment.key} className="flex items-center gap-2 text-muted-foreground">
                <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-[2px]", className)} style={style} />
                <span className="min-w-0 flex-1 truncate">{series?.name ?? segment.key}</span>
                <span className="tabular-nums text-foreground">{formatMeasure(segment.value, measure)}</span>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

// Legend names the series and their figures over the range.
function Legend({stack, measure}: {stack: Stack; measure: UsageMeasure}) {
  if (stack.series.length === 0) return <p className="mt-3 text-xs text-muted-foreground">Nothing recorded in this range.</p>;
  return (
    <ul className="mt-3 flex flex-wrap gap-x-5 gap-y-1.5 text-xs" aria-label="Series">
      {stack.series.map((series) => {
        const {className, style} = seriesStyle(series);
        return (
          <li key={series.key} className="flex min-w-0 items-center gap-1.5">
            <span aria-hidden="true" className={cn("size-2.5 shrink-0 rounded-[3px]", className)} style={style} />
            <span className="max-w-48 truncate font-medium" title={series.name}>
              {series.name}
            </span>
            {series.machine && series.machine !== series.name && (
              <span className="max-w-32 truncate text-muted-foreground" data-hub-host title={series.machine}>
                {series.machine}
              </span>
            )}
            <span className="text-muted-foreground tabular-nums">{formatMeasure(series.value, measure)}</span>
          </li>
        );
      })}
    </ul>
  );
}

// YearHeatmap is the last year's days, a column a week, shaded by measure
// as the Activity card shades.
function YearHeatmap({year, measure}: {year: UsageHistory; measure: UsageMeasure}) {
  const activity = useMemo(() => asActivity(year), [year]);
  const grid = useMemo(() => activityGrid(activity), [activity]);
  const thresholds = useMemo(() => levelThresholds(year.days.map((d) => measureOf(d, measure))), [year, measure]);
  const scroller = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const element = scroller.current;
    if (element) element.scrollLeft = element.scrollWidth;
  }, [year]);
  const total = measureOf(year.totals, measure);
  return (
    <div className="mt-6">
      <p className="mb-2 text-xs text-muted-foreground">
        The last year: {formatMeasure(total, measure)}
      </p>
      <div ref={scroller} className="overflow-x-auto pb-1">
        <div
          role="img"
          aria-label={`${measure === "usd" ? "Spend" : "Tokens"} each day of the last year: ${formatMeasure(total, measure)} in all`}
          className="grid min-w-[40rem] gap-[3px]"
          style={{gridTemplateColumns: `repeat(${grid.weeks.length}, minmax(0, 1fr))`, maxWidth: `${grid.weeks.length * 1.1}rem`}}
        >
          {grid.months.map((month) => (
            <span key={month.column} aria-hidden="true" className="text-[10px] leading-4 whitespace-nowrap text-muted-foreground" style={{gridColumn: `${month.column + 1} / span 3`, gridRow: 1}}>
              {month.label}
            </span>
          ))}
          {grid.weeks.flat().map((cell, index) => {
            const style = {gridColumn: Math.floor(index / 7) + 1, gridRow: (index % 7) + 2};
            if (cell.future) return <span key={cell.date} aria-hidden="true" style={style} />;
            const value = cell.day ? measureOf(cell.day, measure) : 0;
            const level = cell.before || !cell.day ? undefined : levelOf(value, thresholds);
            return (
              <span
                key={cell.date}
                aria-hidden="true"
                title={level === undefined ? `${formatDate(cell.date)}: not recorded` : `${formatDate(cell.date)}: ${formatMeasure(value, measure)}`}
                data-level={level ?? "none"}
                className={cn("aspect-square min-w-[9px] rounded-[3px]", level === undefined ? "bg-foreground/[0.025]" : levelClass[level])}
                style={style}
              />
            );
          })}
        </div>
      </div>
    </div>
  );
}
