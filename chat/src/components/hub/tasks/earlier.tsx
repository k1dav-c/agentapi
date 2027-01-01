"use client";

import {useId, useMemo, useState} from "react";
import {ChevronDown} from "lucide-react";
import {earlierText, type TaskQuery, type TaskSummary} from "@/lib/hub-tasks";
import {cn} from "@/lib/utils";
import {ReadError} from "../read-error";
import {EarlierRow} from "./task-row";
import {useTasks} from "./use-tasks";

// The earlier tasks read at once.
const PAGE = 10;

// Earlier is the cards under an agent's newest, as the edge of a stack that
// says how many they are and what of them wants a look; pressed, it opens
// into a list of them.
export function Earlier({
  root,
  instance,
  name,
  earlier,
  above,
  openID,
  onOpen,
}: {
  root: string;
  instance: string;
  name: string;
  earlier: NonNullable<TaskSummary["earlier"]>;
  // above is the agent's cards over them, which the list leaves out.
  above: readonly TaskSummary[];
  openID: string | undefined;
  onOpen: (task: TaskSummary) => void;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const says = earlierText(earlier);
  return (
    <div className="relative mx-3 -mt-3.5 rounded-b-2xl border bg-card/70" data-earlier={instance}>
      {!open && earlier.count > 1 && <div aria-hidden="true" className="absolute inset-x-3 top-full h-1.5 rounded-b-xl border border-t-0 bg-card/50" />}
      <button
        type="button"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        aria-label={`${Object.values(says).join(", ")} of ${name}`}
        onClick={() => setOpen(!open)}
        className="flex min-h-9 w-full items-center gap-1.5 rounded-b-2xl px-3.5 pt-2.5 pb-1.5 text-left text-xs text-muted-foreground outline-none transition-colors hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 pointer-coarse:min-h-11"
      >
        <ChevronDown className={cn("size-3.5 shrink-0 transition-transform motion-reduce:transition-none", !open && "-rotate-90")} aria-hidden="true" />
        <span className="font-medium tabular-nums">{says.count}</span>
        {says.review && <span className="text-state-needs tabular-nums">· {says.review}</span>}
        {says.failed && <span className="text-state-fault tabular-nums">· {says.failed}</span>}
      </button>
      {open && <EarlierList id={id} root={root} instance={instance} total={earlier.count} above={above} openID={openID} onOpen={onOpen} />}
    </div>
  );
}

function EarlierList({
  id,
  root,
  instance,
  total,
  above,
  openID,
  onOpen,
}: {
  id: string;
  root: string;
  instance: string;
  total: number;
  above: readonly TaskSummary[];
  openID: string | undefined;
  onOpen: (task: TaskSummary) => void;
}) {
  const [count, setCount] = useState(PAGE);
  const query = useMemo<TaskQuery>(() => ({q: "", status: "", instance}), [instance]);
  // Those above come first in the agent's cards.
  const {tasks, error, load} = useTasks(root, query, count + above.length);
  const over = new Set(above.map((task) => task.id));
  const rows = tasks?.filter((task) => !over.has(task.id)).slice(0, count);
  return (
    <div id={id} className="px-1.5 pb-2">
      {error && <ReadError what="Couldn't read the earlier tasks" error={error} onRetry={load} className="m-1.5" />}
      {!rows && !error && <p className="px-2 py-1.5 text-xs text-muted-foreground">Reading…</p>}
      <ul aria-label="Earlier tasks">
        {rows?.map((task) => (
          <li key={task.id}>
            <EarlierRow task={task} selected={task.id === openID} onOpen={onOpen} />
          </li>
        ))}
      </ul>
      {rows && rows.length < total && rows.length >= count && (
        <button
          type="button"
          onClick={() => setCount((n) => n + PAGE)}
          className="mt-1 h-8 rounded-lg px-2 text-xs font-medium text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          Show {Math.min(PAGE, total - rows.length)} more
        </button>
      )}
    </div>
  );
}
