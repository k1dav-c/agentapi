"use client";

import {memo} from "react";
import {Ban, Check, Hand, RotateCcw, Trash2} from "lucide-react";
import {AgentMark} from "@/components/agent-mark";
import {formatDuration} from "@/lib/clock";
import {formatAgo, formatUSD} from "@/lib/format";
import {roundOf, taskLabel, taskSeconds, verdictLabel, type TaskSummary, type TaskVerdict} from "@/lib/hub-tasks";
import {cn} from "@/lib/utils";
import {useHubTime} from "../clock";
import {Creature, type Mood} from "../creature";

const moods: Record<NonNullable<TaskSummary["status"]>, Mood> = {
  queued: "waking",
  running: "busy",
  completed: "proud",
  failed: "hurt",
  limited: "tired",
};

// TaskGlyph is where a card stands, as a creature: queued, running (or, with
// waits, asking), completed, failed, limited, or cut off (its agent stopped
// midway).
export function TaskGlyph({task, waits, className}: {task: Pick<TaskSummary, "status" | "gone">; waits?: boolean; className?: string}) {
  return <Creature mood={task.gone ? "stopped" : waits ? "surprised" : moods[task.status ?? "completed"]} className={cn("-my-1 size-7", className)} />;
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
        on ? "border-primary bg-primary text-primary-foreground" : "bg-background text-muted-foreground hover:bg-accent hover:text-foreground",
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
      <div className="flex items-center gap-3 rounded-2xl border border-dashed px-4 py-3 text-sm text-muted-foreground" data-task-deleted>
        <Trash2 className="size-4 shrink-0" aria-hidden="true" />
        <span title={new Date(task.deleted_at).toLocaleString()}>Deleted {ago}</span>
      </div>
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
    <div
      className={cn(
        "@container relative z-10 rounded-2xl border bg-card px-4 py-3.5 transition-colors has-[[data-task-open]:hover]:border-foreground/20",
        selected && "border-foreground/30 ring-1 ring-foreground/10",
      )}
    >
      <div className="flex gap-3">
        <TaskGlyph task={task} waits={waits} />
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
          <div className="mt-2.5 flex items-center gap-2 @max-lg:flex-wrap">
            <p className="flex min-w-0 flex-1 items-center gap-1.5 @max-lg:basis-full text-xs text-muted-foreground">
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
    </div>
  );
});

// EarlierRow is a card under its agent's newest, in short: what was asked,
// how it stands, and your verdict. It opens as any other.
export const EarlierRow = memo(function EarlierRow({task, selected, onOpen}: {task: TaskSummary; selected: boolean; onOpen: (task: TaskSummary) => void}) {
  const ago = useHubTime((now) => formatAgo(task.started_at, now));
  const round = roundOf(task);
  const seconds = taskSeconds(task);
  const usd = round?.usd || task.cost?.usd;
  const Verdict = task.review && verdictIcons[task.review.verdict];
  return (
    <button
      type="button"
      data-task-open={task.id}
      aria-current={selected || undefined}
      onClick={() => onOpen(task)}
      className="flex w-full items-center gap-2.5 rounded-lg px-2 py-1.5 text-left outline-none transition-colors hover:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-[current]:bg-accent"
    >
      <TaskGlyph task={task} className="my-0 size-5" />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[13px]">{(round && task.rounds![0].prompt) || task.prompt || "(no text)"}</span>
        <span className="block truncate text-xs text-muted-foreground tabular-nums">
          {[taskLabel(task), ago, seconds !== undefined && formatDuration(seconds), usd && formatUSD(usd)].filter(Boolean).join(" · ")}
        </span>
      </span>
      {Verdict && (
        <span title={verdictLabel(task.review!.verdict)} className="shrink-0 text-muted-foreground">
          <Verdict className="size-3.5" aria-hidden="true" />
          <span className="sr-only">{verdictLabel(task.review!.verdict)}</span>
        </span>
      )}
    </button>
  );
});
