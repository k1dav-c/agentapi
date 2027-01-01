"use client";

import {useCallback, useState} from "react";
import {formatUSD} from "@/lib/format";
import {browserTimeZone, formatDate} from "@/lib/hub-activity";
import {fetchTasksOverview, type TaskFilter, type TasksDay, type TasksOverview} from "@/lib/hub-tasks";
import {formatWork} from "@/lib/hub-work";
import {cn} from "@/lib/utils";
import {useLiveRefresh} from "../live";
import {REFRESH_MS} from "./use-tasks";

const totalOf = ({completed, failed, limited}: TasksDay) => completed + failed + limited;

const weekday = (date: string) => new Date(`${date}T00:00:00Z`).toLocaleDateString("en-US", {weekday: "short", timeZone: "UTC"});

// TasksOverviewCard is where the tasks stand, over the list of them: what
// runs and what waits for your review, each the way to those tasks, what
// today came to, and how many ended on each of the last days. Nothing until
// the hub answers, or when it can't: the list says what is wrong.
export function TasksOverviewCard({root, onFilter}: {root: string; onFilter: (status: TaskFilter) => void}) {
  const [overview, setOverview] = useState<TasksOverview>();
  const load = useCallback(() => {
    fetchTasksOverview(root, browserTimeZone()).then(setOverview, () => undefined);
  }, [root]);
  useLiveRefresh("tasks", load, REFRESH_MS);
  if (!overview) return null;
  const today = overview.days[overview.days.length - 1];
  const bad = today.failed + today.limited;
  if (overview.running + overview.to_review + overview.days.reduce((sum, day) => sum + totalOf(day), 0) === 0) return null;
  return (
    <section aria-label="Overview" className="mb-6 grid gap-x-8 gap-y-5 rounded-2xl border bg-card p-4 @3xl:grid-cols-[minmax(0,1fr)_minmax(0,20rem)] @3xl:px-5" data-tasks-overview>
      <dl className="grid grid-cols-3 content-center gap-x-4 gap-y-4 @5xl:grid-cols-6">
        <Figure label="Running" value={overview.running} onOpen={() => onFilter("running")} />
        <Figure label="To review" value={overview.to_review} onOpen={() => onFilter("open")} title="Handed out from the hub, neither accepted nor abandoned yet" />
        <Figure label="Done today" value={today.completed} />
        <Figure label="Failed today" value={bad} title={today.limited > 0 ? `${today.limited} stopped at a usage limit` : undefined} className={bad > 0 ? "text-state-fault" : undefined} />
        <Figure label="Work today" value={formatWork(today.seconds)} title="How long today's tasks took, added up" />
        <Figure label="Cost today" value={formatUSD(today.usd)} title="At list prices" />
      </dl>
      <Week days={overview.days} />
    </section>
  );
}

function Figure({label, value, title, className, onOpen}: {label: string; value: number | string; title?: string; className?: string; onOpen?: () => void}) {
  const figure = <span className={cn("text-2xl font-semibold tracking-tight tabular-nums", className)}>{value}</span>;
  return (
    <div title={title} className="min-w-0">
      <dt className="truncate text-xs text-muted-foreground">{label}</dt>
      <dd>
        {onOpen && value !== 0 ? (
          <button type="button" onClick={onOpen} aria-label={`${value} ${label.toLowerCase()}: show them`} className="rounded-md underline decoration-muted-foreground/40 decoration-dotted underline-offset-4 outline-none hover:decoration-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50">
            {figure}
          </button>
        ) : (
          figure
        )}
      </dd>
    </div>
  );
}

// Week is how many tasks ended each day, a bar a day with its number; what
// failed of them is in its title. A phone keeps its room for the tasks.
function Week({days}: {days: TasksDay[]}) {
  const max = Math.max(1, ...days.map(totalOf));
  return (
    <ol aria-label="Tasks ended each day" className="hidden h-20 grid-cols-7 gap-1.5 @xl:grid">
      {days.map((day, i) => {
        const total = totalOf(day);
        const bad = day.failed + day.limited;
        const says = `${formatDate(day.date)}: ${total} ${total === 1 ? "task" : "tasks"}${bad > 0 ? `, ${bad} failed or stopped at a limit` : ""}, ${formatUSD(day.usd)}`;
        return (
          <li key={day.date} title={says} className="flex min-w-0 flex-col items-center text-[10px] leading-4 text-muted-foreground tabular-nums">
            <span className="sr-only">{says}</span>
            <span aria-hidden="true" className="flex w-full min-h-0 flex-1 flex-col items-center justify-end">
              {total > 0 && total}
              <span className={cn("w-full max-w-8 shrink-0 rounded-t-[4px]", total > 0 ? "bg-primary/45" : "bg-border", i === days.length - 1 && total > 0 && "bg-primary")} style={{height: total > 0 ? `${Math.max(2, (total / max) * 44)}px` : "1px"}} />
            </span>
            <span aria-hidden="true" className={cn(i === days.length - 1 && "font-medium text-foreground")}>{i === days.length - 1 ? "Today" : weekday(day.date)}</span>
          </li>
        );
      })}
    </ol>
  );
}
