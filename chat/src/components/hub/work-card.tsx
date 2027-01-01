"use client";

// The Usage page's Work card: how long the agents worked, as the hub saw
// it, and a heatmap of each day of the last year (GET /api/activity),
// shaded by the work time, the tokens or the spend. A cell's tooltip says
// all three.

import {lazy, Suspense, useCallback, useLayoutEffect, useMemo, useRef, useState} from "react";
import {Ellipsis, Sprout} from "lucide-react";
import {
  activityGrid,
  activityMetrics,
  activityTotal,
  browserTimeZone,
  cellText,
  defaultWrappedYear,
  fetchActivity,
  formatDate,
  formatMetric,
  levelOf,
  levelThresholds,
  metricValue,
  workHighlights,
  yearInSeason,
  type Activity,
  type ActivityCell,
  type ActivityMetric,
} from "@/lib/hub-activity";
import {formatTokens, formatUSD} from "@/lib/format";
import {displayName, type HubInstance} from "@/lib/hub";
import {groupSubtotals, type GroupSubtotal} from "@/lib/hub-groups";
import {machineOf, machineSubtotals, type MachineSubtotal} from "@/lib/hub-machines";
import {formatWork, workSeconds, workTitle, workTotals} from "@/lib/hub-work";
import {useHubSetting} from "@/lib/hub-settings";
import {cn} from "@/lib/utils";
import {AgentMark} from "@/components/agent-mark";
import {useHubTime} from "./clock";
import {useLiveRefresh} from "./live";
import {DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger} from "@/components/ui/dropdown-menu";
import {Segmented} from "./segmented";
import {FoldHeading, type Fold} from "./overview-cards";
import {dialogPart} from "../lazy-part";
import {ApiError} from "@/lib/http";

// The year in review loads when first opened, with its card and the
// drawing of its picture, so neither adds to the hub's first load.
const loadWrapped = dialogPart(
  () => import("./wrapped-dialog").then((module) => module.WrappedDialog),
  (props) => props.open,
);
const WrappedDialog = lazy(() => loadWrapped().then((component) => ({default: component})));

// The shades of the levels 0 to 4, from the theme: the hue of finished
// work, stronger by level, over a faint neutral for none.
export const levelClass = ["bg-foreground/[0.07]", "bg-state-ready/30", "bg-state-ready/55", "bg-state-ready/80", "bg-state-ready"] as const;

// useActivity reads the activity in the browser's time zone: now and after
// each of the hub's activity events (useLiveRefresh). A time zone the hub
// doesn't know falls back to UTC.
export function useActivity(root: string): {activity?: Activity; error?: string} {
  const [state, setState] = useState<{activity?: Activity; error?: string}>({});
  const load = useCallback(async () => {
    const zone = browserTimeZone();
    try {
      let activity: Activity;
      try {
        activity = await fetchActivity(root, zone);
      } catch (error) {
        if (!(error instanceof ApiError && error.status === 400) || zone === "UTC") throw error;
        activity = await fetchActivity(root, "UTC");
      }
      setState({activity});
    } catch (error) {
      setState((last) => ({...last, error: error instanceof Error ? error.message : String(error)}));
    }
  }, [root]);
  const refresh = useCallback(() => void load(), [load]);
  useLiveRefresh("activity", refresh);
  return state;
}

// The rows a weekday is named on: Monday, Wednesday and Friday, as GitHub.
const weekdayLabels = new Map([
  [1, "Mon"],
  [3, "Wed"],
  [5, "Fri"],
]);

// WrappedEntry opens the year in review: this year's, or in January the
// one that just ended. A button while it is news, in December and January,
// and a menu's item the rest of the year.
function WrappedEntry({root}: {root: string}) {
  const {year, season} = useHubTime(
    (now) => ({year: defaultWrappedYear(new Date(now)), season: yearInSeason(new Date(now))}),
    (a, b) => a.year === b.year && a.season === b.season,
  );
  // Mounted from the first opening on, so the dialog closes as it should.
  const [opened, setOpened] = useState(false);
  const [open, setOpen] = useState(false);
  const show = () => {
    setOpened(true);
    setOpen(true);
  };
  return (
    <>
      {season ? (
        <button
          type="button"
          onClick={show}
          className="flex items-center gap-1.5 rounded-lg border bg-muted/40 px-2.5 py-1 text-xs font-medium text-muted-foreground outline-none transition-colors hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          <Sprout aria-hidden="true" className="size-3.5" />
          Your {year}
        </button>
      ) : (
        <DropdownMenu>
          <DropdownMenuTrigger
            aria-label="More about the work"
            className="flex rounded-lg p-1.5 text-muted-foreground outline-none transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
          >
            <Ellipsis aria-hidden="true" className="size-4" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem onSelect={show}>
              <Sprout aria-hidden="true" />
              Your {year}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      )}
      {opened && (
        <Suspense fallback={null}>
          <WrappedDialog root={root} year={year} open={open} onOpenChange={setOpen} />
        </Suspense>
      )}
    </>
  );
}

const NOTE = "How long the agents worked, as the hub saw it";

// What splits the card's table.
type WorkSplit = "agent" | "machine" | "group";

// WorkCard is how long the agents worked, as the hub saw it: the last 24
// hours and 7 days, each day of the last year as a heatmap, which the
// tokens or the spend can shade too, and the agents, machines or groups
// that worked the most. It reads the hub's clock for the spans going on,
// and the year from the hub at root.
export function WorkCard({root, instances, onOpen, fold}: {root: string; instances: HubInstance[]; onOpen: (id: string) => void; fold?: Fold}) {
  const view = useHubTime((now) => workView(instances, now), sameView);
  const {activity, error} = useActivity(root);
  const [metric, setMetric] = useHubSetting("activityMetric");
  if (!view && !activity && !error) return null;
  return (
    <section aria-labelledby="hub-work">
      <FoldHeading id="hub-work" title="Work" note={NOTE} fold={fold} headline={`${view?.week ?? "0m"} in 7 days`}>
        <span className="ml-auto">
          <WrappedEntry root={root} />
        </span>
      </FoldHeading>
      {!fold?.folded && (
        <div id="hub-work-body" className="mt-3 rounded-2xl border bg-card p-4 shadow-xs sm:p-5">
          <dl className="flex flex-wrap items-end gap-x-6 gap-y-3 sm:gap-x-10">
            <Figure label="24 hours" value={view?.day ?? "0m"} />
            <Figure label="7 days" value={view?.week ?? "0m"} />
            <p className="pb-1 text-xs text-muted-foreground">
              {view?.counted ?? 0} of {instances.length} agents worked this week
            </p>
          </dl>
          {activity && <YearGrid activity={activity} metric={metric} onMetric={setMetric} />}
          {error && !activity && <p className="mt-5 text-sm text-muted-foreground">Couldn&apos;t read the activity: {error}</p>}
          {view && <WorkTable view={view} instances={instances} onOpen={onOpen} />}
        </div>
      )}
    </section>
  );
}

// WorkTable is who worked the most this week, by agent, or by machine or
// group once there are several.
function WorkTable({view, instances, onOpen}: {view: WorkView; instances: HubInstance[]; onOpen: (id: string) => void}) {
  const [picked, setBy] = useState<WorkSplit>("agent");
  const splits = [
    {key: "agent" as const, label: "Agent"},
    ...(view.machines.length > 0 ? [{key: "machine" as const, label: "Machine"}] : []),
    ...(view.groups.length > 0 ? [{key: "group" as const, label: "Group"}] : []),
  ];
  const by = splits.some(({key}) => key === picked) ? picked : "agent";
  const byID = new Map(instances.map((instance) => [instance.id, instance]));
  return (
    <div className="mt-6">
      {splits.length > 1 && (
        <div className="mb-3 flex">
          <Segmented label="Work by" options={splits} value={by} onChange={setBy} />
        </div>
      )}
      {by === "group" && <GroupTable groups={view.groups} />}
      {by === "machine" && <MachineTable machines={view.machines} />}
      {by === "agent" && (
        <PeriodTable first="Worked the most this week">
          {view.top.map((row) => {
            const instance = byID.get(row.id);
            return instance && <PeriodRow key={row.id} cell={<InstanceCell instance={instance} onOpen={onOpen} />} day={row.day} week={row.week} title={row.title} />;
          })}
        </PeriodTable>
      )}
    </div>
  );
}

// Figure is a card's total, large; title says it in full.
function Figure({label, value, title}: {label: string; value: string; title?: string}) {
  return (
    <div title={title}>
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="text-3xl font-semibold tracking-tight tabular-nums">{value}</dd>
    </div>
  );
}

// PeriodTable is a table of the last 24 hours and 7 days, its first column
// headed first.
function PeriodTable({first, children}: {first: string; children: React.ReactNode}) {
  return (
    <table className="w-full text-sm">
      <thead>
        <tr className="text-left text-xs text-muted-foreground">
          <th className="pb-2 font-normal">{first}</th>
          <th className="pb-2 text-right font-normal">24 hours</th>
          <th className="pb-2 text-right font-normal">7 days</th>
        </tr>
      </thead>
      <tbody>{children}</tbody>
    </table>
  );
}

// PeriodRow is a row of a PeriodTable: what it counts (cell, its first
// cell) and its figures; title says them in full.
function PeriodRow({cell, day, week, title}: {cell: React.ReactNode; day: React.ReactNode; week: React.ReactNode; title: string}) {
  return (
    <tr className="border-t" title={title}>
      {cell}
      <td className="py-2 text-right tabular-nums">{day}</td>
      <td className="py-2 pl-4 text-right tabular-nums">{week}</td>
    </tr>
  );
}

// InstanceCell names an instance in a PeriodRow, a button that opens it,
// and its machine, which tells apart instances of the same name.
function InstanceCell({instance, onOpen}: {instance: HubInstance; onOpen: (id: string) => void}) {
  const name = displayName(instance);
  const machine = machineOf(instance);
  return (
    <td className="max-w-0 py-2 pr-3">
      <button
        type="button"
        onClick={() => onOpen(instance.id)}
        className="group/cell flex w-full min-w-0 items-baseline gap-2 rounded text-left outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        {instance.agent_type && <AgentMark agentType={instance.agent_type} className="size-3.5 shrink-0 self-center" />}
        <span className="max-w-[60%] shrink-0 truncate font-medium group-hover/cell:underline">{name}</span>
        {machine && machine !== name && (
          <span className="min-w-0 truncate text-xs text-muted-foreground" title={machine} data-hub-host>
            {machine}
          </span>
        )}
      </button>
    </td>
  );
}

// A row of the card's tables, its figures formatted.
interface GroupRow {
  name: string;
  day: string;
  week: string;
  title: string;
}

function groupRows(groups: GroupSubtotal[], format: (n: number) => string, title: (day: number, week: number) => string): GroupRow[] {
  return groups.map((group) => ({name: group.name, day: format(group.day), week: format(group.week), title: title(group.day, group.week)}));
}

// GroupTable is the By group table.
function GroupTable({groups}: {groups: GroupRow[]}) {
  return (
    <PeriodTable first="By group">
      {groups.map((group) => (
        <PeriodRow
          key={group.name}
          cell={<td className={cn("max-w-0 truncate py-2 pr-3", group.name ? "font-medium" : "text-muted-foreground")}>{group.name || "Ungrouped"}</td>}
          day={group.day}
          week={group.week}
          title={group.title}
        />
      ))}
    </PeriodTable>
  );
}

// A row of the By machine table; others, when set, is the rest of the
// machines in one.
interface MachineRow extends GroupRow {
  others?: number;
}

function machineRows(machines: MachineSubtotal[], format: (n: number) => string, title: (day: number, week: number) => string): MachineRow[] {
  return machines.map((machine) => ({...groupRows([machine], format, title)[0], others: machine.others}));
}

// MachineTable is the By machine table, the most this week first.
function MachineTable({machines}: {machines: MachineRow[]}) {
  return (
    <PeriodTable first="By machine">
      {machines.map((machine) => (
        <PeriodRow
          key={machine.others ? " others" : machine.name}
          cell={
            <td className={cn("max-w-0 truncate py-2 pr-3", machine.name ? "font-medium" : "text-muted-foreground")}>
              {machine.others ? `Other ${machine.others} machines` : machine.name ? <span data-hub-host>{machine.name}</span> : "Not reported"}
            </td>
          }
          day={machine.day}
          week={machine.week}
          title={machine.title}
        />
      ))}
    </PeriodTable>
  );
}

// The work time the card shows at a moment, its figures formatted: it
// renders again when one of them changes, not at every tick of the clock.
interface WorkView {
  day: string;
  week: string;
  counted: number;
  top: {id: string; day: string; week: string; title: string}[];
  groups: GroupRow[];
  machines: MachineRow[];
}

function workView(instances: HubInstance[], now: number): WorkView | undefined {
  const totals = workTotals(instances, now);
  if (totals.week <= 0) return undefined;
  const each = instances.map((instance) => ({instance, ...workSeconds(instance, now)}));
  const top = each
    .filter(({week}) => week > 0)
    .sort((a, b) => b.week - a.week)
    .slice(0, 5)
    .map(({instance, day, week}) => ({id: instance.id, day: formatWork(day), week: formatWork(week), title: workTitle(day, week)}));
  return {
    day: formatWork(totals.day),
    week: formatWork(totals.week),
    counted: totals.counted,
    top,
    groups: groupRows(groupSubtotals(each), formatWork, workTitle),
    machines: machineRows(machineSubtotals(each), formatWork, workTitle),
  };
}

const sameView = (a: WorkView | undefined, b: WorkView | undefined) => JSON.stringify(a) === JSON.stringify(b);

const MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];

// YearGrid is the last year's days as a heatmap, shaded by metric.
function YearGrid({
  activity,
  metric,
  onMetric,
}: {
  activity: Activity;
  metric: ActivityMetric;
  onMetric: (metric: ActivityMetric) => void;
}) {
  const grid = useMemo(() => activityGrid(activity), [activity]);
  const thresholds = useMemo(() => levelThresholds(activity.days.filter((day) => day.date >= activity.since).map((day) => metricValue(day, metric))), [activity, metric]);
  const total = activityTotal(activity, metric);
  const cells = grid.weeks.flat();
  const today = cells.findLastIndex((cell) => !cell.future);
  const [active, setActive] = useState(today);
  const [tip, setTip] = useState<{index: number; left: number; top: number} | undefined>();
  const wrapper = useRef<HTMLDivElement>(null);
  const scroller = useRef<HTMLDivElement>(null);

  // The latest weeks in view where the card is narrower than the year.
  useLayoutEffect(() => {
    const element = scroller.current;
    if (element) element.scrollLeft = element.scrollWidth;
  }, [activity]);

  const show = (index: number, element: HTMLElement) => {
    const box = wrapper.current?.getBoundingClientRect();
    const cell = element.getBoundingClientRect();
    if (!box) return;
    setTip({index, left: cell.left - box.left + cell.width / 2, top: cell.top - box.top});
  };
  const move = (index: number) => {
    const next = Math.max(0, Math.min(today, index));
    setActive(next);
    const element = scroller.current?.querySelector<HTMLElement>(`[data-cell="${next}"]`);
    element?.focus();
    if (element) show(next, element);
  };
  const onKeyDown = (event: React.KeyboardEvent) => {
    const step: Record<string, number> = {ArrowLeft: -7, ArrowRight: 7, ArrowUp: -1, ArrowDown: 1};
    if (event.key in step) move(active + step[event.key]);
    else if (event.key === "Home") move(0);
    else if (event.key === "End") move(today);
    else return;
    event.preventDefault();
  };

  const highlights = useMemo(() => workHighlights(activity), [activity]);
  const label = activityMetrics.find((m) => m.key === metric)?.label ?? "";
  const busiest = activity.days.reduce<{date: string; value: number} | undefined>((best, day) => {
    const value = metricValue(day, metric);
    return value > 0 && (!best || value > best.value) ? {date: day.date, value} : best;
  }, undefined);
  const tipCell = tip ? cells[tip.index] : undefined;

  return (
    <div className="mt-6">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <p className="text-xs text-muted-foreground">
          The last year: <span className="font-medium text-foreground tabular-nums">{formatMetric(total, metric)}</span>
          {metric === "tokens" && " tokens"}
        </p>
        <Segmented label="Shade by" options={activityMetrics} value={metric} onChange={onMetric} />
      </div>
      <p className="sr-only">
        {label}: {formatMetric(total, metric)} over the last year
        {busiest ? `; the most on ${formatDate(busiest.date)}, ${formatMetric(busiest.value, metric)}` : ""}. Use the arrow keys in the grid to read each day.
      </p>
      <div ref={wrapper} className="relative">
        <div ref={scroller} className="overflow-x-auto pb-1" onScroll={() => setTip(undefined)}>
          <div
            role="grid"
            aria-label={`${label} each day of the last year`}
            onKeyDown={onKeyDown}
            onMouseLeave={() => setTip(undefined)}
            className="grid min-w-[44rem] gap-[3px]"
            style={{gridTemplateColumns: `1.75rem repeat(${grid.weeks.length}, minmax(0, 1fr))`, maxWidth: `${grid.weeks.length * 1.25 + 1.75}rem`}}
          >
            {grid.months.map((month) => (
              <span
                key={month.column}
                aria-hidden="true"
                className="text-[10px] leading-4 whitespace-nowrap text-muted-foreground"
                style={{gridColumn: `${month.column + 2} / span 3`, gridRow: 1}}
              >
                {month.label}
              </span>
            ))}
            {/* The weekdays stay in view while the weeks scroll under them. */}
            {Array.from({length: 8}, (_, row) => (
              <span
                key={row}
                aria-hidden="true"
                className="sticky left-0 z-[1] -mr-[3px] flex items-center bg-card pr-[3px] text-[10px] leading-none text-muted-foreground"
                style={{gridColumn: 1, gridRow: row + 1}}
              >
                {row > 0 && weekdayLabels.get(row - 1)}
              </span>
            ))}
            {cells.map((cell, index) => (
              <Cell
                key={cell.date}
                cell={cell}
                index={index}
                level={cell.before || !cell.day ? undefined : levelOf(metricValue(cell.day, metric), thresholds)}
                focusable={index === active}
                onShow={show}
                onFocus={() => setActive(index)}
                onHide={() => setTip(undefined)}
              />
            ))}
          </div>
        </div>
        {tipCell && tip && <Tooltip cell={tipCell} metric={metric} left={tip.left} top={tip.top} width={wrapper.current?.clientWidth ?? 0} />}
      </div>
      {highlights && (
        <p className="mt-3 flex flex-wrap gap-x-6 gap-y-1 text-sm">
          <span>
            <span className="text-muted-foreground">Busiest month</span> <span className="font-medium">{MONTHS[Number(highlights.month.slice(5)) - 1]}</span>{" "}
            <span className="text-muted-foreground tabular-nums">{formatWork(highlights.seconds)}</span>
          </span>
          <span>
            <span className="text-muted-foreground">Longest streak</span> <span className="font-medium tabular-nums">{highlights.streak === 1 ? "1 day" : `${highlights.streak} days`}</span>
          </span>
        </p>
      )}
      <div className="mt-3 flex flex-wrap items-center justify-between gap-x-6 gap-y-2 text-xs text-muted-foreground">
        <span>{activity.since > (activity.days[0]?.date ?? "") ? `Kept since ${formatDate(activity.since)}` : "The last year"}; each agent&apos;s work adds up, each scope&apos;s spend counts once</span>
        <span className="flex items-center gap-1" aria-hidden="true">
          Less
          {levelClass.map((shade) => (
            <span key={shade} className={cn("size-[11px] rounded-[3px]", shade)} />
          ))}
          More
        </span>
      </div>
    </div>
  );
}

// Cell is a day of the heatmap: focusable while it is the grid's active
// cell (one tab stop for the grid), its figures in its label.
function Cell({
  cell,
  index,
  level,
  focusable,
  onShow,
  onFocus,
  onHide,
}: {
  cell: ActivityCell;
  index: number;
  level?: number;
  focusable: boolean;
  onShow: (index: number, element: HTMLElement) => void;
  onFocus: () => void;
  onHide: () => void;
}) {
  const week = Math.floor(index / 7);
  const style = {gridColumn: week + 2, gridRow: (index % 7) + 2};
  if (cell.future) return <span aria-hidden="true" style={style} />;
  return (
    <span
      role="gridcell"
      data-cell={index}
      data-level={level ?? "none"}
      tabIndex={focusable ? 0 : -1}
      aria-label={cellText(cell)}
      onMouseEnter={(event) => onShow(index, event.currentTarget)}
      onFocus={(event) => {
        onFocus();
        onShow(index, event.currentTarget);
      }}
      onBlur={onHide}
      className={cn(
        "aspect-square min-w-[10px] rounded-[3px] outline-none focus-visible:ring-2 focus-visible:ring-ring",
        level === undefined ? "bg-foreground/[0.025]" : levelClass[level],
      )}
      style={style}
    />
  );
}

// Tooltip says a day's three figures, above its cell, the one shaded by in
// bold; kept within the card.
function Tooltip({cell, metric, left, top, width}: {cell: ActivityCell; metric: ActivityMetric; left: number; top: number; width: number}) {
  const rows: [ActivityMetric, string, string][] = cell.day
    ? [
        ["work", "Work time", formatWork(cell.day.work_seconds)],
        ["tokens", "Tokens", formatTokens(cell.day.tokens.total)],
        ["spend", "Spend", formatUSD(cell.day.usd)],
      ]
    : [];
  const half = 88;
  const x = width > 2 * half ? Math.max(half, Math.min(width - half, left)) : left;
  return (
    <div
      role="tooltip"
      className="pointer-events-none absolute z-10 w-44 -translate-x-1/2 -translate-y-full rounded-lg border bg-popover px-3 py-2 text-xs text-popover-foreground shadow-md"
      style={{left: x, top: top - 6}}
    >
      <p className="font-semibold">{formatDate(cell.date)}</p>
      {cell.before || !cell.day ? (
        <p className="mt-1 text-muted-foreground">Before the hub kept its activity</p>
      ) : (
        <dl className="mt-1 grid grid-cols-[1fr_auto] gap-x-3 gap-y-0.5">
          {rows.map(([key, name, value]) => (
            <div key={key} className={cn("contents", key === metric ? "font-semibold text-foreground" : "text-muted-foreground")}>
              <dt>{name}</dt>
              <dd className="text-right tabular-nums">{value}</dd>
            </div>
          ))}
        </dl>
      )}
    </div>
  );
}
