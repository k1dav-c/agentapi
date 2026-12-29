"use client";

import {memo} from "react";
import {Ban, Check, CircleAlert, CircleCheck, CircleDashed, Clock, Gauge, Hand, LoaderCircle, RotateCcw, Trash2} from "lucide-react";
import {AgentMark} from "@/components/agent-mark";
import {formatDuration} from "@/lib/clock";
import {formatAgo, formatUSD} from "@/lib/format";
import {roundOf, taskLabel, taskSeconds, verdictLabel, type TaskSummary, type TaskVerdict} from "@/lib/hub-tasks";
import {cn} from "@/lib/utils";
import {useHubTime} from "../clock";

// TaskGlyph is where a card stands: queued, running, completed, failed,
// limited, or cut off (its agent stopped midway).
export function TaskGlyph({task, className}: {task: Pick<TaskSummary, "status" | "gone">; className?: string}) {
  const shape = cn("size-4 shrink-0", className);
  if (task.gone) return <CircleDashed className={cn(shape, "text-muted-foreground")} aria-hidden="true" />;
  switch (task.status) {
    case "queued":
      return <Clock className={cn(shape, "text-muted-foreground")} aria-hidden="true" />;
    case "running":
      return <LoaderCircle className={cn(shape, "text-state-working motion-safe:animate-spin")} aria-hidden="true" />;
    case "failed":
      return <CircleAlert className={cn(shape, "text-state-fault")} aria-hidden="true" />;
    case "limited":
      return <Gauge className={cn(shape, "text-state-needs")} aria-hidden="true" />;
  }
  return <CircleCheck className={cn(shape, "text-state-ready")} aria-hidden="true" />;
}

const verdictIcons: Record<TaskVerdict, typeof Check> = {accepted: Check, redo: RotateCcw, abandoned: Ban};

// VerdictButton gives a card a verdict, or takes it back when it has it.
export function VerdictButton({verdict, label, on, busy, onReview}: {verdict: TaskVerdict; label?: string; on: boolean; busy?: boolean; onReview: (verdict: TaskVerdict | "") => void}) {
  const Icon = verdictIcons[verdict];
  const title = on ? `${verdictLabel(verdict)}: take it back` : verdictLabel(verdict);
  return (
    <button
      type="button"
      aria-pressed={on}
      aria-label={label ? undefined : verdictLabel(verdict)}
      title={title}
      disabled={busy}
      onClick={() => onReview(on ? "" : verdict)}
      className={cn(
        "inline-flex h-8 items-center justify-center gap-1.5 rounded-full border text-xs font-medium outline-none transition-colors focus-visible:ring-[3px] focus-visible:ring-ring/40 disabled:opacity-60 [&_svg]:size-3.5",
        label ? "px-3" : "w-8",
        on ? "border-foreground bg-foreground text-background" : "bg-background text-muted-foreground hover:bg-accent hover:text-foreground",
      )}
    >
      <Icon aria-hidden="true" />
      {label}
    </button>
  );
}

// TaskRow is a card in the list: what was asked, how the agent answered,
// who worked on it, and the review a click away.
export const TaskRow = memo(function TaskRow({
  task,
  selected,
  busy,
  waits,
  onOpen,
  onReview,
  children,
}: {
  task: TaskSummary;
  selected: boolean;
  busy: boolean;
  // waits: its agent asks the user something.
  waits?: boolean;
  onOpen: (task: TaskSummary) => void;
  onReview: (task: TaskSummary, verdict: TaskVerdict | "") => void;
  // children is what the card asks for: what to redo.
  children?: React.ReactNode;
}) {
  const ago = useHubTime((now) => formatAgo(task.deleted_at ?? task.started_at, now));
  if (task.deleted_at) {
    return (
      <li className="flex items-center gap-3 rounded-2xl border border-dashed px-4 py-3 text-sm text-muted-foreground" data-task-deleted>
        <Trash2 className="size-4 shrink-0" aria-hidden="true" />
        <span title={new Date(task.deleted_at).toLocaleString()}>Deleted {ago}</span>
      </li>
    );
  }
  const seconds = taskSeconds(task);
  // Why it failed says more than the reply so far.
  const failure = task.status === "failed" || !task.excerpt ? task.errors?.[0] : undefined;
  // Done again: one card for all its rounds, called what was asked first.
  const round = roundOf(task);
  const first = round && round.round > 1 ? task.rounds![0].prompt : undefined;
  const queued = task.status === "queued";
  const meta = [round && `Round ${round.round} of ${round.of}`, task.machine, ago, seconds !== undefined && formatDuration(seconds), round ? round.usd > 0 && `${formatUSD(round.usd)} in all` : task.cost && formatUSD(task.cost.usd)].filter(Boolean);
  return (
    <li
      className={cn(
        "relative rounded-2xl border bg-card px-4 py-3.5 transition-colors has-[[data-task-open]:hover]:border-foreground/20",
        selected && "border-foreground/30 ring-1 ring-foreground/10",
      )}
    >
      <div className="flex gap-3">
        <TaskGlyph task={task} className="mt-0.5" />
        <div className="min-w-0 flex-1">
          <button
            type="button"
            data-task-open={task.id}
            aria-current={selected || undefined}
            onClick={() => onOpen(task)}
            // The whole card opens it; the verdicts lie above.
            className="block w-full text-left text-sm font-medium outline-none after:absolute after:inset-0 after:rounded-2xl focus-visible:after:ring-[3px] focus-visible:after:ring-ring/50"
          >
            <span className="line-clamp-2 break-words">{first || task.prompt || "(no text)"}</span>
            <span className="sr-only">, {taskLabel(task)}</span>
          </button>
          {first && (
            <p className="mt-1 line-clamp-2 text-[13px] break-words" data-task-redo>
              <span className="text-muted-foreground">Then: </span>
              {task.prompt}
            </p>
          )}
          {(queued || waits) && (
            <p className={cn("mt-1 flex items-center gap-1.5 text-[13px] text-muted-foreground", (waits || task.gone) && "text-state-needs")}>
              {waits && <Hand className="size-3.5 shrink-0" aria-hidden="true" />}
              {waits ? "Waits for your answer" : task.gone ? "Not started: its agent doesn't have it" : "In its agent's queue"}
            </p>
          )}
          {(failure || task.excerpt) && (
            <p className={cn("mt-1 line-clamp-2 text-[13px] break-words text-muted-foreground", failure && "text-state-fault")}>{failure || task.excerpt}</p>
          )}
          <div className="mt-2.5 flex items-center gap-2 max-sm:flex-wrap">
            <p className="flex min-w-0 flex-1 items-center max-sm:basis-full gap-1.5 text-xs text-muted-foreground">
              {task.agent && <AgentMark agentType={task.agent} className="size-3 shrink-0" />}
              <span className="min-w-0 truncate">
                <span className="font-medium text-foreground/80">{task.instance_name || task.instance}</span>
                {meta.map((part) => (
                  <span key={String(part)} className="tabular-nums">
                    {" · "}
                    {part}
                  </span>
                ))}
              </span>
            </p>
            {!queued && (task.status !== "running" || task.gone) && (
              <div className="relative z-10 flex shrink-0 gap-1.5">
                {task.review?.verdict === "abandoned" && <VerdictButton verdict="abandoned" label={verdictLabel("abandoned")} on busy={busy} onReview={(verdict) => onReview(task, verdict)} />}
                <VerdictButton verdict="accepted" label={task.review?.verdict === "accepted" ? verdictLabel("accepted") : "Accept"} on={task.review?.verdict === "accepted"} busy={busy} onReview={(verdict) => onReview(task, verdict)} />
                <VerdictButton verdict="redo" label={verdictLabel("redo")} on={task.review?.verdict === "redo"} busy={busy} onReview={(verdict) => onReview(task, verdict)} />
              </div>
            )}
          </div>
          {children && <div className="relative z-10 mt-3">{children}</div>}
        </div>
      </div>
    </li>
  );
});
