"use client";

import {useEffect, useState} from "react";
import {MessageSquare, Trash2, X} from "lucide-react";
import {MarkdownDocument} from "@/components/processed-message";
import {Button} from "@/components/ui/button";
import {knownAgentName} from "@/lib/agents";
import {formatDuration} from "@/lib/clock";
import {formatTokens, formatUSD} from "@/lib/format";
import {formatTimeAndDay} from "@/lib/hub-format";
import {issueIn} from "@/lib/hub-issues";
import {roundOf, taskLabel, taskSeconds, verdictLabel, verdicts, type TaskDetail, type TaskSummary, type TaskVerdict} from "@/lib/hub-tasks";
import {useStableCallback} from "@/lib/use-stable-callback";
import {cn} from "@/lib/utils";
import {useHubTime} from "../clock";
import {TaskComment} from "../issues/task-comment";
import {sectionClass} from "../styles";
import {TaskGlyph, VerdictButton} from "./task-row";

// A reply's relative links and images point into the agent's directory,
// which the hub doesn't read.
const noImage = () => undefined;
const relative = (ref: string) => !/^[a-z][a-z0-9+.-]*:/i.test(ref);

const actions: Record<TaskDetail["events"][number]["action"], string> = {
  sent: "Handed out",
  started: "Started",
  completed: "Completed",
  failed: "Failed",
  limited: "Stopped by a usage limit",
  reviewed: "Reviewed",
  deleted: "Deleted",
};

// How long an accepted card stays open, in seconds.
const CLOSE_AFTER = 10;

// Closing counts down to closing the card. It lies over the card: what is
// pressed there as it goes must not move. A screen reader hears it once.
function Closing({onClose, onKeepOpen}: {onClose: () => void; onKeepOpen: () => void}) {
  const [left, setLeft] = useState(CLOSE_AFTER);
  useEffect(() => {
    const timer = setInterval(() => setLeft((seconds) => seconds - 1), 1000);
    return () => clearInterval(timer);
  }, []);
  const close = useStableCallback(onClose);
  useEffect(() => {
    if (left <= 0) close();
  }, [left, close]);
  return (
    <div className="absolute inset-x-4 bottom-[max(1rem,env(safe-area-inset-bottom))] flex items-center gap-2 rounded-xl border bg-popover py-1.5 pr-1.5 pl-4 text-sm text-popover-foreground shadow-lg" data-task-closing>
      <p className="min-w-0 flex-1 text-muted-foreground tabular-nums">
        <span aria-hidden="true">Accepted · closes in {Math.max(left, 0)} s</span>
        <span role="status" className="sr-only">
          Accepted. The task closes in {CLOSE_AFTER} seconds.
        </span>
      </p>
      <Button variant="ghost" size="sm" onClick={onKeepOpen}>
        Keep open
      </Button>
    </div>
  );
}

// TaskPanel is a card whole: what was asked, the reply, where it ran, the
// review with a note, and what happened to it. detail is undefined until it
// is read; summary, the list's, shows meanwhile.
export function TaskPanel({
  root,
  summary,
  detail,
  error,
  busy,
  onReview,
  redo,
  waits,
  closing = false,
  onKeepOpen,
  onRound,
  onShow,
  onDelete,
  onClose,
}: {
  root: string;
  summary: TaskSummary;
  detail: TaskDetail | undefined;
  error?: string;
  busy: boolean;
  onReview: (verdict: TaskVerdict | "", note?: string) => void;
  // redo is the form that asks what to redo, while it does.
  redo?: React.ReactNode;
  // waits: its agent asks the user something.
  waits?: boolean;
  // closing: it closes by itself soon, unless the user does something in it
  // (onKeepOpen).
  closing?: boolean;
  onKeepOpen: () => void;
  // onRound opens another round of it.
  onRound: (id: string) => void;
  // onShow opens the task in its agent's conversation; undefined when the
  // hub no longer has the agent.
  onShow?: () => void;
  onDelete: () => void;
  onClose: () => void;
}) {
  const task = detail ?? summary;
  const [confirming, setConfirming] = useState(false);
  const [note, setNote] = useState<string>();
  const now = useHubTime((at) => Math.floor(at / 60_000) * 60_000);
  const seconds = taskSeconds(task);
  const cost = task.cost;
  const tokens = cost && cost.tokens.input + cost.tokens.cache_read + cost.tokens.cache_write + cost.tokens.output;
  const facts: [string, React.ReactNode][] = [
    ["Agent", [task.instance_name || task.instance, task.agent && (knownAgentName(task.agent) ?? task.agent)].filter(Boolean).join(" · ")],
    ["Machine", task.machine],
    ["Directory", task.directory && <span className="font-mono text-xs break-all">{task.directory}</span>],
    ["Session", task.session_name || (task.session_id && <span className="font-mono text-xs break-all">{task.session_id}</span>)],
    ["Took", seconds === undefined ? undefined : formatDuration(seconds)],
    ["Cost", cost && `${formatUSD(cost.usd)} · ${formatTokens(tokens ?? 0)} tokens`],
  ];
  const queued = task.status === "queued";
  const round = roundOf(task);
  // The issue it was handed out with, or the first its prompt links to.
  const issue = issueIn(task.prompt);
  const keepOpen = closing ? onKeepOpen : undefined;
  const savedNote = task.review?.note ?? "";
  return (
    <div className="relative flex h-full flex-col" data-task-panel onPointerDownCapture={keepOpen} onKeyDownCapture={keepOpen} onWheelCapture={keepOpen}>
      <header className="flex items-center gap-2 border-b px-5 pt-[max(0.75rem,env(safe-area-inset-top))] pb-3">
        <TaskGlyph task={task} />
        <p className="min-w-0 flex-1 truncate text-sm font-medium">{waits ? "Waits for your answer" : taskLabel(task) || "Deleted"}</p>
        {onShow && (
          <Button variant="outline" size="sm" className="rounded-full" onClick={onShow}>
            <MessageSquare /> Show in chat
          </Button>
        )}
        <Button variant="ghost" size="icon" className="size-9 rounded-full" onClick={onClose} aria-label="Close the task">
          <X className="size-4" />
        </Button>
      </header>
      <div className="min-h-0 flex-1 space-y-6 overflow-y-auto px-5 py-5 pb-[max(1.25rem,env(safe-area-inset-bottom))]">
        <section aria-label="What was asked">
          <h3 className={sectionClass}>Asked</h3>
          <p className="mt-1.5 text-[15px] break-words whitespace-pre-wrap">{task.prompt || "(no text)"}</p>
        </section>
        {queued && (
          <p className="text-sm text-muted-foreground">
            {task.gone
              ? "Its agent has it neither in its queue nor started: it was taken out or changed there, or the agent stopped. Send it again, or withdraw it."
              : "It waits in its agent's queue."}
          </p>
        )}
        {round && (
          <section aria-label="Rounds">
            <h3 className={sectionClass}>Rounds{round.usd > 0 && <span className="tracking-normal normal-case"> · {formatUSD(round.usd)} in all</span>}</h3>
            <ol className="mt-1.5 space-y-1">
              {task.rounds!.map((one, i) => (
                <li key={one.id}>
                  <button
                    type="button"
                    aria-current={one.id === task.id || undefined}
                    disabled={one.id === task.id}
                    onClick={() => onRound(one.id)}
                    className="flex w-full items-start gap-2.5 rounded-lg border px-3 py-2 text-left text-sm outline-none enabled:hover:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/40 aria-[current]:border-foreground/30 aria-[current]:bg-muted/50"
                  >
                    <TaskGlyph task={one} />
                    <span className="min-w-0 flex-1">
                      <span className="line-clamp-2 break-words">
                        {i + 1}. {one.prompt || "(no text)"}
                      </span>
                      <span className="text-xs text-muted-foreground">
                        {[taskLabel(one), one.review && verdictLabel(one.review.verdict), one.usd && formatUSD(one.usd)].filter(Boolean).join(" · ")}
                      </span>
                    </span>
                  </button>
                </li>
              ))}
            </ol>
          </section>
        )}
        {error && (
          <p role="alert" className="text-sm text-state-fault">
            Couldn&apos;t read the task: {error}
          </p>
        )}
        {(task.errors ?? []).length > 0 && (
          <section aria-label="Errors">
            <h3 className={sectionClass}>Errors</h3>
            <ul className="mt-1.5 space-y-1 text-sm break-words text-state-fault">
              {task.errors!.map((text, i) => (
                <li key={i}>{text}</li>
              ))}
            </ul>
          </section>
        )}
        {(detail?.reply || (!detail && summary.excerpt)) && (
          <section aria-label="The reply">
            <h3 className={sectionClass}>Reply</h3>
            <div className="mt-1.5">
              {detail ? <MarkdownDocument content={detail.reply ?? ""} imageURL={noImage} openLink={relative} /> : <p className="text-sm text-muted-foreground">{summary.excerpt}</p>}
            </div>
            {detail?.reply_cut && <p className="mt-2 text-xs text-muted-foreground">The reply was longer: the card keeps its first 64 KiB.</p>}
          </section>
        )}
        {!queued && <section aria-label="Your review">
          <h3 className={sectionClass}>Review</h3>
          <div className="mt-2 flex flex-wrap gap-2">
            {verdicts.map(({key, action, label}) => {
              const on = task.review?.verdict === key;
              return <VerdictButton key={key} verdict={key} label={on ? label : action} on={on} busy={busy || !detail} onReview={(verdict) => {
                if (!verdict) setNote(undefined);
                onReview(verdict, note);
              }} />;
            })}
          </div>
          {redo && <div className="mt-3">{redo}</div>}
          {task.review && (
            <form
              className="mt-2.5 flex gap-2"
              onSubmit={(event) => {
                event.preventDefault();
                if (task.review && note !== undefined) onReview(task.review.verdict, note);
              }}
            >
              <input
                value={note ?? savedNote}
                onChange={(event) => setNote(event.target.value)}
                maxLength={2000}
                placeholder="A note, for later"
                aria-label="A note on the review"
                className="h-9 min-w-0 flex-1 rounded-lg border bg-background px-3 text-sm outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/40"
              />
              {note !== undefined && note !== savedNote && (
                <Button type="submit" size="sm" className="h-9" disabled={busy}>
                  Save
                </Button>
              )}
            </form>
          )}
        </section>}
        {issue && detail && !queued && <TaskComment root={root} issue={issue} reply={detail.reply ?? ""} />}
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1.5 text-sm">
          {facts.map(([name, value]) =>
            value ? (
              <div key={name} className="contents">
                <dt className="text-muted-foreground">{name}</dt>
                <dd className="min-w-0 break-words">{value}</dd>
              </div>
            ) : null,
          )}
        </dl>
        {detail && (
          <section aria-label="What happened">
            <h3 className={sectionClass}>What happened</h3>
            <ol className="mt-1.5 space-y-1 text-sm">
              {detail.events.map((event, i) => (
                <li key={i} className="flex justify-between gap-4">
                  <span>{actions[event.action] ?? event.action}</span>
                  <time dateTime={event.at} className="shrink-0 text-muted-foreground tabular-nums">
                    {formatTimeAndDay(event.at, now)}
                  </time>
                </li>
              ))}
            </ol>
          </section>
        )}
        <div className={cn("flex flex-wrap items-center gap-2 border-t pt-4", !confirming && "justify-end")}>
          {confirming ? (
            <>
              <p className="min-w-0 flex-1 basis-56 text-sm">
                {queued ? "Withdraw the task? It leaves its agent's queue, and this card goes." : "Delete what this card says? Only when it was deleted stays. Backups keep it for about a month."}
              </p>
              <Button variant="ghost" size="sm" onClick={() => setConfirming(false)}>
                Cancel
              </Button>
              <Button variant="destructive" size="sm" disabled={busy} onClick={onDelete}>
                {queued ? "Withdraw" : "Delete"}
              </Button>
            </>
          ) : (
            <Button variant="ghost" size="sm" className="text-muted-foreground" onClick={() => setConfirming(true)}>
              <Trash2 /> {queued ? "Withdraw…" : "Delete…"}
            </Button>
          )}
        </div>
      </div>
      {closing && <Closing onClose={onClose} onKeepOpen={onKeepOpen} />}
    </div>
  );
}
