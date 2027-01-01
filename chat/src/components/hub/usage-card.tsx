"use client";

// The Usage page's Spend & tokens card: what the agents spent, or the
// tokens they used, in the last 24 hours, the last 7 days and a range; each
// day of the range as stacked bars split by agent, machine, provider, model
// or group (GET /api/usage/history); and a table of the same split, the
// bars' legend, with each period's figure. The range downloads as CSV.

import {useCallback, useMemo, useRef, useState} from "react";
import {ChevronDown, Download} from "lucide-react";
import {AgentMark} from "@/components/agent-mark";
import {downloadFile} from "@/lib/download";
import {getErrorMessage} from "@/lib/error-utils";
import {formatTokens, formatUSD, formatUSDShort} from "@/lib/format";
import type {HubInstance} from "@/lib/hub";
import {browserTimeZone, formatDate} from "@/lib/hub-activity";
import type {MachineUsage} from "@/lib/hub-machine-usage";
import {useHubSetting} from "@/lib/hub-settings";
import {tokenKinds} from "@/lib/hub-spend";
import {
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
  type TrendsView,
  type UsageHistory,
  type UsageMeasure,
  type UsageRange,
  type UsageSplit,
} from "@/lib/hub-usage";
import {foldRows, liveUsage, usageRows, type Figures, type LiveUsage, type UsageRow} from "@/lib/hub-usage-rows";
import {ApiError} from "@/lib/http";
import {track} from "@/lib/insights";
import {cn} from "@/lib/utils";
import {useLiveRefresh} from "./live";
import {FoldHeading, type Fold} from "./overview-cards";
import {Segmented} from "./segmented";

// useUsage reads the history of range, split by by, in the browser's time
// zone: now and after each of the hub's usage events (useLiveRefresh). A
// time zone the hub doesn't know falls back to UTC.
function useUsage(root: string, range: UsageRange, by: UsageSplit): {history?: UsageHistory; error?: string; zone: string} {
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
  const refresh = useCallback(() => void load(), [load]);
  useLiveRefresh("usage", refresh);
  // The last answer stays until the next one comes.
  return {history: state.history, error: state.error, zone: state.zone};
}

// formatMeasure is a figure of measure, in full or short.
function formatMeasure(value: number, measure: UsageMeasure, short = false): string {
  if (measure === "tokens") return formatTokens(value);
  return short ? formatUSDShort(value) : formatUSD(value);
}

// rangeLabel heads the range's column and figure.
function rangeLabel(range: UsageRange): string {
  switch (range) {
    case "month":
      return "This month";
    case "year":
      return "This year";
    default:
      return `${range.slice(0, -1)} days`;
  }
}

const NOTE = "API-equivalent, at list prices; a subscription doesn't charge it";

// UsageCard reads the usage history from the hub at root and shows it with
// what the instances and the machines' reporters report now.
export function UsageCard({
  root,
  instances,
  machineUsage,
  onOpen,
  fold,
  providerNames,
}: {
  root: string;
  instances: HubInstance[];
  machineUsage?: MachineUsage[];
  onOpen: (id: string) => void;
  fold?: Fold;
  providerNames?: ReadonlyMap<string, string>;
}) {
  const [view, setView] = useHubSetting("trends");
  const {history, error, zone} = useUsage(root, view.range, view.by);
  const live = useMemo(() => liveUsage(instances, machineUsage), [instances, machineUsage]);
  if (!history && !error && live.week.tokens.total === 0 && live.week.usd === 0) return null;
  return (
    <UsageView
      history={history}
      error={history ? undefined : error}
      live={live}
      agents={instances.length}
      view={view}
      onChange={(change) => {
        if (change.range) track("hub.trends_range", {variant: change.range});
        if (change.by) track("hub.trends_by", {variant: change.by});
        setView((last) => ({...last, ...change}));
      }}
      onOpen={onOpen}
      fold={fold}
      providerNames={providerNames}
      onExport={() => fetchUsageCSV(root, view.range, view.by, zone)}
    />
  );
}

// UsageView is the card of history and live.
export function UsageView({
  history: given,
  error,
  live,
  agents,
  view: {range, by, measure},
  onChange,
  onOpen,
  fold,
  providerNames,
  onExport,
}: {
  history?: UsageHistory;
  // error is why there is no history.
  error?: string;
  live: LiveUsage;
  // agents is how many agents the hub has.
  agents: number;
  view: TrendsView;
  onChange: (change: Partial<TrendsView>) => void;
  onOpen: (id: string) => void;
  fold?: Fold;
  providerNames?: ReadonlyMap<string, string>;
  onExport?: () => Promise<{blob: Blob; name: string}>;
}) {
  // The last answer stays until the next one comes, but for another split
  // its rows are others'.
  const history = given?.by === by ? given : undefined;
  const stack = useMemo(() => history && stackOf(history, by, measure, providerNames), [history, by, measure, providerNames]);
  const rows = useMemo(() => usageRows(live, history, stack, by, providerNames), [live, history, stack, by, providerNames]);
  const [exporting, setExporting] = useState<string | undefined>();
  const exportCSV = async () => {
    if (!onExport) return;
    setExporting("");
    try {
      const {blob, name} = await onExport();
      downloadFile(name, blob, "text/csv");
      setExporting(undefined);
    } catch (error) {
      setExporting(getErrorMessage(error));
    }
  };

  const rate = given && cacheHitRate(given.totals.tokens);
  // The bars' 7 days are whole days: they stand in for the last 168 hours,
  // rather than beside them under the same name.
  const periods: Period[] = [
    {key: "day", label: "24 hours", total: live.day},
    ...(range === "7d" && given ? [] : [{key: "week" as const, label: "7 days", total: live.week}]),
    ...(given ? [{key: "range" as const, label: rangeLabel(range), total: given.totals}] : []),
  ];
  const headline = given ? `${formatMeasure(measureOf(given.totals, measure), measure, true)} ${range === "month" || range === "year" ? "" : "in "}${rangeLabel(range).toLowerCase()}` : `${formatMeasure(measureOf(live.week, measure), measure, true)} in 7 days`;
  return (
    <section aria-labelledby="hub-usage">
      <FoldHeading id="hub-usage" title="Spend & tokens" note={NOTE} fold={fold} headline={headline} />
      {!fold?.folded && (
        <div id="hub-usage-body" className="mt-3 rounded-2xl border bg-card p-4 shadow-xs sm:p-5">
          <div className="flex flex-wrap items-center gap-2">
            <Segmented label="Measure" options={usageMeasures} value={measure} onChange={(value) => onChange({measure: value})} />
            <Segmented label="Range" options={usageRanges} value={range} onChange={(value) => onChange({range: value})} className="sm:ml-auto" />
          </div>
          <dl className="mt-5 flex flex-wrap gap-x-4 gap-y-3 sm:gap-x-10">
            {periods.map(({key, label, total}) => (
              <div key={key}>
                <dt className="text-xs text-muted-foreground">{label}</dt>
                <dd title={measure === "tokens" ? `${total.tokens.total.toLocaleString("en-US")} tokens` : formatUSD(total.usd)}>
                  <span className="block text-xl font-semibold tracking-tight tabular-nums sm:text-3xl">{formatMeasure(measureOf(total, measure), measure, true)}</span>
                  <span className="block text-xs text-muted-foreground tabular-nums">{measure === "usd" ? `${formatTokens(total.tokens.total)} tokens` : formatUSDShort(total.usd)}</span>
                </dd>
              </div>
            ))}
            {rate !== undefined && (
              <div title="The share of the range's input tokens read from the prompt cache: cache reads over input, cache reads and cache writes">
                <dt className="text-xs text-muted-foreground">Cache hits</dt>
                <dd className="text-xl font-semibold tracking-tight tabular-nums sm:text-3xl">{Math.round(rate * 100)}%</dd>
              </div>
            )}
          </dl>
          {stack ? <Bars stack={stack} measure={measure} /> : <div className="mt-5 flex h-52 items-center justify-center text-sm text-muted-foreground">{error && <>Couldn&apos;t read the usage history: {error}</>}</div>}
          <div className="mt-5 flex items-center justify-between gap-2">
            <Segmented label="Split by" options={usageSplits} value={by} onChange={(value) => onChange({by: value})} />
            {onExport && given && (
              <button
                type="button"
                onClick={() => void exportCSV()}
                disabled={exporting === ""}
                aria-label="Export CSV"
                title="Export CSV"
                className="flex shrink-0 items-center gap-1.5 rounded-lg border bg-muted/40 px-2.5 py-1 text-xs font-medium text-muted-foreground outline-none transition-colors hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:opacity-60"
              >
                <Download aria-hidden="true" className="size-3.5" />
                <span className="hidden sm:inline">Export CSV</span>
              </button>
            )}
          </div>
          {exporting && <p className="mt-2 text-xs text-destructive">Couldn&apos;t export: {exporting}</p>}
          <UsageTable key={by} rows={rows} by={by} measure={measure} periods={periods} onOpen={onOpen} />
          {measure === "tokens" && <KindTable periods={periods} />}
          <Notes live={live} agents={agents} by={by} measure={measure} since={given?.since} />
        </div>
      )}
    </section>
  );
}

// Period is a column of the card's tables: its rows' figures and their
// total.
interface Period {
  key: "day" | "week" | "range";
  label: string;
  total: Figures;
}

// rowFigure is a row's figure of a period: "–" for one it doesn't have, and
// for a provider or model whose calls have no known price, that.
function rowFigure(figures: Figures | undefined, by: UsageSplit, measure: UsageMeasure): string {
  if (!figures) return "–";
  if (measure === "usd" && (by === "provider" || by === "model") && figures.usd === 0 && figures.tokens.total > 0) return "no price";
  return formatMeasure(measureOf(figures, measure), measure, true);
}

const splitLabel = (by: UsageSplit) => usageSplits.find((split) => split.key === by)?.label ?? "";

// PeriodHead is the head of the card's tables: what the rows are, and the
// periods.
function PeriodHead({first, periods}: {first: string; periods: Period[]}) {
  return (
    <thead>
      <tr className="text-left text-xs text-muted-foreground">
        <th className="pb-2 font-normal">{first}</th>
        {periods.map(({key, label}) => (
          <th key={key} className="w-16 pb-2 pl-2 text-right font-normal whitespace-nowrap sm:w-24">
            {label}
          </th>
        ))}
      </tr>
    </thead>
  );
}

const figureCell = "py-2 pl-2 text-right tabular-nums whitespace-nowrap";

// UsageTable is the rows of by, each with its color in the bars; those the
// bars have in Other fold into one.
function UsageTable({rows, by, measure, periods, onOpen}: {rows: UsageRow[]; by: UsageSplit; measure: UsageMeasure; periods: Period[]; onOpen: (id: string) => void}) {
  const [all, setAll] = useState(false);
  // A model has figures of the range alone.
  const columns = by === "model" ? periods.filter(({key}) => key === "range") : periods;
  const {shown, rest, other} = foldRows(rows);
  if (rows.length === 0) return <p className="mt-4 text-xs text-muted-foreground">Nothing recorded in this range.</p>;
  const line = (row: UsageRow, name: React.ReactNode) => (
    <tr key={row.key} className="border-t" data-usage-row={row.key}>
      <td className="max-w-0 py-2">{name}</td>
      {columns.map(({key}) => (
        <td key={key} className={cn(figureCell, !row[key] && "text-muted-foreground")} title={row[key] && `${formatUSD(row[key].usd)}, ${row[key].tokens.total.toLocaleString("en-US")} tokens`}>
          {rowFigure(row[key], by, measure)}
        </td>
      ))}
    </tr>
  );
  return (
    <table className="mt-3 w-full text-sm" aria-label={`By ${splitLabel(by).toLowerCase()}`}>
      <PeriodHead first={splitLabel(by)} periods={columns} />
      <tbody>
        {shown.map((row) => line(row, <RowName row={row} onOpen={onOpen} />))}
        {all && rest.map((row) => line(row, <RowName row={row} onOpen={onOpen} />))}
        {other &&
          line(
            all ? {key: other.key, name: ""} : other,
            <button
              type="button"
              onClick={() => setAll((last) => !last)}
              aria-expanded={all}
              className="flex items-center gap-2 rounded text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
            >
              <Swatch />
              {all ? "Show fewer" : other.name}
              <ChevronDown aria-hidden="true" className={cn("size-3.5 transition-transform", all && "rotate-180")} />
            </button>,
          )}
      </tbody>
    </table>
  );
}

// Swatch is a row's color in the bars; gray for what is in Other.
function Swatch({color}: {color?: number}) {
  const {className, style} = seriesStyle(color);
  return <span aria-hidden="true" className={cn("size-2.5 shrink-0 rounded-[3px]", className)} style={style} />;
}

// RowName names a row: its color, its name, which opens an agent, and its
// machine.
function RowName({row, onOpen}: {row: UsageRow; onOpen: (id: string) => void}) {
  const {instance, machine} = row;
  const name = (
    <>
      <Swatch color={row.color} />
      {instance?.agent_type && <AgentMark agentType={instance.agent_type} className="size-3.5 shrink-0" />}
      <span className="flex min-w-0 flex-col sm:flex-row sm:items-baseline sm:gap-2">
        <span className={cn("truncate font-medium", instance && "group-hover/cell:underline")} title={row.name}>
          {row.name}
        </span>
        {machine && machine !== row.name && (
          <span className="min-w-0 truncate text-xs text-muted-foreground" title={machine} data-hub-host>
            {machine}
          </span>
        )}
        {row.whole && (
          <span className="shrink-0 text-xs text-muted-foreground" title="Its usage reporter counts every session on it, those outside Tendyard too" data-hub-whole-machine>
            all sessions
          </span>
        )}
      </span>
    </>
  );
  if (!instance) return <span className="flex min-w-0 items-center gap-2">{name}</span>;
  return (
    <button type="button" onClick={() => onOpen(instance.id)} className="group/cell flex w-full min-w-0 items-center gap-2 rounded text-left outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50">
      {name}
    </button>
  );
}

// KindTable is the tokens of each period by kind.
function KindTable({periods}: {periods: Period[]}) {
  return (
    <table className="mt-5 w-full text-sm" aria-label="By kind">
      <PeriodHead first="Kind" periods={periods} />
      <tbody>
        {tokenKinds.map(({key, label}) => (
          <tr key={key} className="border-t">
            <td className="py-2">{label}</td>
            {periods.map((period) => (
              <td key={period.key} className={figureCell} title={`${period.total.tokens[key].toLocaleString("en-US")} tokens`}>
                {formatTokens(period.total.tokens[key])}
              </td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  );
}

// Notes says what the figures count, where that isn't what they look like.
function Notes({live, agents, by, measure, since}: {live: LiveUsage; agents: number; by: UsageSplit; measure: UsageMeasure; since?: string}) {
  const elsewhere = measureOf(live.elsewhere, measure);
  return (
    <p className="mt-4 text-xs leading-5 text-muted-foreground">
      {live.counted} of {agents} agents report spend{since ? `; kept since ${formatDate(since)}` : ""}.
      {elsewhere > 0 && ` ${formatMeasure(elsewhere, measure, true)}${measure === "tokens" ? " tokens" : ""} of the last 7 days ran outside the connected agents, as the machines' usage reporters found.`}
      {elsewhere > 0 && by === "provider" && " By provider, 24 hours and 7 days leave that out."}
    </p>
  );
}

// seriesStyle colors a mark of the bars in both themes; Other, without a
// color, is gray.
function seriesStyle(color: number | undefined): {className: string; style?: React.CSSProperties} {
  if (color === undefined) return {className: "bg-muted-foreground/40"};
  return {
    className: "bg-(--series-light) dark:bg-(--series-dark)",
    style: {"--series-light": SERIES_COLORS.light[color], "--series-dark": SERIES_COLORS.dark[color]} as React.CSSProperties,
  };
}

// Bars are the days' stacked bars, one tab stop: the arrow keys move
// along them, each one's figures in its tooltip and label.
export function Bars({stack, measure}: {stack: Stack; measure: UsageMeasure}) {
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
                    const {className, style} = seriesStyle(byKey.get(segment.key)?.color);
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
            const {className, style} = seriesStyle(series?.color);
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
