"use client";

import {useEffect, useMemo, useRef, useState} from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import {Search, Settings, X} from "lucide-react";
import {toast} from "sonner";
import {Button} from "@/components/ui/button";
import {getErrorMessage} from "@/lib/error-utils";
import {formatDateLabel} from "@/lib/format-time";
import type {HubInstance} from "@/lib/hub";
import {insightsAgent, noteToastError} from "@/lib/hub-insights";
import {deleteTask, fetchTask, handOut, noteOf, reviewTask, stacksOf, taskStatuses, waitsForYou, whyNotSent, withdraw, type TaskDetail, type TaskFilter, type TaskQuery, type TaskStack, type TaskSummary, type TaskVerdict} from "@/lib/hub-tasks";
import {errorCode, statusOf, track} from "@/lib/insights";
import {useMediaQuery} from "@/lib/use-media-query";
import {useStableCallback} from "@/lib/use-stable-callback";
import {Creature} from "../creature";
import {cn} from "@/lib/utils";
import {cardGrid, PageFrame} from "../page-frame";
import {ReadError} from "../read-error";
import {RedoForm} from "../redo-form";
import {Earlier} from "./earlier";
import {TasksOverviewCard} from "./overview";
import {TaskPanel} from "./task-panel";
import {TaskRow} from "./task-row";
import {useTasks} from "./use-tasks";

const PAGE = 50;
const SEARCH_DELAY_MS = 250;

// TasksView is the hub's Tasks page: each agent's newest task, the
// latest first, over its earlier ones, and what the agents did this week;
// a search or a filter finds every task, a card each. One opened
// shows whole beside the list, over it on a narrow screen. enabled is
// whether the hub keeps new ones; onOpenTask shows a task in its agent's
// conversation.
export function TasksView({
  root,
  instances,
  enabled,
  hidden = false,
  onClose,
  onOpenTask,
  onSettings,
}: {
  root: string;
  instances: ReadonlyMap<string, HubInstance>;
  enabled: boolean | undefined;
  // An agent opened over the page: the card's sheet goes, and is back with
  // the page.
  hidden?: boolean;
  onClose: () => void;
  onOpenTask: (instance: string, messageID: number, startedAt: string) => void;
  onSettings: () => void;
}) {
  const wide = useMediaQuery("(min-width: 1280px)");
  const [text, setText] = useState("");
  const [query, setQuery] = useState<Pick<TaskQuery, "q" | "status">>({q: "", status: ""});
  const asked = useMemo<TaskQuery>(() => ({...query, stacked: !query.q && !query.status}), [query]);
  const [count, setCount] = useState(PAGE);
  const {tasks, more, error, load, put, query: shown} = useTasks(root, asked, count);
  const [open, setOpen] = useState<TaskSummary>();
  const [detail, setDetail] = useState<{task?: TaskDetail; error?: string}>({});
  const [busy, setBusy] = useState<string>();
  // The open card that closes by itself: the one just accepted.
  const [closing, setClosing] = useState<string>();
  const list = useRef<HTMLDivElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus({preventScroll: true}), []);

  useEffect(() => {
    const q = text.trim();
    if (q === query.q) return;
    const timer = setTimeout(() => {
      if (q) track("hub.tasks_search", {variant: "text"});
      setCount(PAGE);
      setQuery((last) => ({...last, q}));
    }, SEARCH_DELAY_MS);
    return () => clearTimeout(timer);
  }, [text, query.q]);
  const pickStatus = (status: TaskFilter) => {
    if (status) track("hub.tasks_search", {variant: status === "open" ? "handed" : "status"});
    setCount(PAGE);
    setQuery((last) => ({...last, status}));
  };

  // The open card is read whole, and again when the list has another of it.
  const openID = open?.id;
  const listed = tasks?.find((task) => task.id === openID);
  const version = JSON.stringify(listed && {...listed, excerpt: undefined});
  useEffect(() => {
    if (!openID) return;
    let live = true;
    fetchTask(root, openID)
      .then((task) => {
        if (!live) return;
        // A queued one started: it is the card of its agent's task now.
        if (task.id !== openID) setOpen(task);
        setDetail({task});
      })
      .catch((failure: unknown) => live && setDetail((last) => ({...last, error: getErrorMessage(failure)})));
    return () => {
      live = false;
    };
  }, [root, openID, version]);
  const openCard = useStableCallback((task: TaskSummary) => {
    if (task.id === openID) return close();
    track("hub.task_open", {agent: insightsAgent(task.agent)});
    setDetail({});
    setClosing(undefined);
    setOpen(task);
  });
  // openRound goes to another round of the open card.
  const openRound = (id: string) => {
    fetchTask(root, id)
      .then((task) => {
        setDetail({task});
        setOpen(task);
      })
      .catch((failure: unknown) => noteToastError(toast.error("Couldn't open the round", {description: getErrorMessage(failure)}), failure));
  };
  const close = () => {
    const id = openID;
    // One that closes by itself leaves the focus where the user took it.
    const focused = document.activeElement;
    const back = !closing || !focused || focused === document.body || !!focused.closest("[data-task-panel], [role=dialog]");
    setClosing(undefined);
    setOpen(undefined);
    // Back to the card it opened from.
    if (id && back) requestAnimationFrame(() => document.querySelector<HTMLElement>(`[data-task-open="${CSS.escape(id)}"]`)?.focus());
  };

  // change does one thing to a card and shows what the hub answered.
  const change = async (id: string, what: string, call: Promise<TaskDetail | undefined>) => {
    setBusy(id);
    try {
      const task = await call;
      if (task) put(task);
      if (task) setDetail((last) => (last.task?.id === id ? {task} : last));
      return true;
    } catch (failure) {
      noteToastError(toast.error(what, {description: getErrorMessage(failure)}), failure);
      return errorCode(statusOf(failure));
    } finally {
      setBusy(undefined);
    }
  };
  const keep = async (task: TaskSummary, verdict: TaskVerdict | "", note?: string) => {
    const result = await change(task.id, "Couldn't keep the review", reviewTask(root, task.id, verdict, verdict && (note ?? task.review?.note)));
    track("hub.task_review", {variant: verdict || "clear", ...(result === true ? {result: "done"} : {result: "error", error: result})});
    return result === true;
  };
  // review keeps a verdict. Needs redo asks first what to change, on the
  // card or in the panel it was pressed in, for the agent to do it; when
  // the agent can't be told, only the verdict is kept, and the page says so.
  const [redoing, setRedoing] = useState<{id: string; panel: boolean}>();
  const review = async (task: TaskSummary, verdict: TaskVerdict | "", panel: boolean, note?: string) => {
    setRedoing(undefined);
    if (verdict !== "redo" || task.review?.verdict === "redo") {
      const accepts = panel && verdict === "accepted" && task.review?.verdict !== "accepted";
      if ((await keep(task, verdict, note)) && accepts) setClosing(task.id);
      return;
    }
    setBusy(task.id);
    const why = await whyNotSent(root, task, task.instance ? instances.get(task.instance) : undefined);
    setBusy(undefined);
    if (!why) return setRedoing({id: task.id, panel});
    if (await keep(task, verdict, note)) toast.info("Kept as Needs redo, not sent", {description: `Nothing went out: ${why}.`});
  };
  const reviewRow = useStableCallback((task: TaskSummary, verdict: TaskVerdict | "") => void review(task, verdict, false));
  const sendBack = async (task: TaskSummary, change: string) => {
    const name = task.instance_name || task.instance!;
    setBusy(task.id);
    try {
      const {queued} = await handOut(root, task.instance!, change, task.id);
      toast.success(queued ? `Queued for ${name}` : `Sent to ${name}`);
    } catch (failure) {
      setBusy(undefined);
      noteToastError(toast.error(`Couldn't send it to ${name}`, {description: getErrorMessage(failure)}), failure);
      return;
    }
    setRedoing(undefined);
    await keep(task, "redo", noteOf(change));
  };
  const redoForm = (task: TaskSummary, panel: boolean) =>
    redoing?.id === task.id && redoing.panel === panel ? (
      <RedoForm name={task.instance_name || task.instance!} busy={busy === task.id} onSend={(change) => void sendBack(task, change)} onCancel={() => setRedoing(undefined)} />
    ) : undefined;
  const remove = async (task: TaskSummary) => {
    if (task.status === "queued") {
      setBusy(task.id);
      try {
        await withdraw(root, task);
        close();
        load();
      } catch (failure) {
        noteToastError(toast.error("Couldn't withdraw the task", {description: getErrorMessage(failure)}), failure);
      } finally {
        setBusy(undefined);
      }
      return;
    }
    const result = await change(task.id, "Couldn't delete the task", deleteTask(root, task.id));
    track("hub.task_delete", result === true ? {result: "done"} : {result: "error", error: result});
    if (result === true) close();
  };

  const onKeyDown = (event: React.KeyboardEvent) => {
    const target = event.target as HTMLElement;
    if (event.key === "Escape") {
      event.stopPropagation();
      if (target.matches("input[type=search]") && text) setText("");
      else if (openID) close();
      else onClose();
      return;
    }
    if (event.metaKey || event.ctrlKey || event.altKey || target.closest("input, textarea")) return;
    const step = event.key === "j" || event.key === "ArrowDown" ? 1 : event.key === "k" || event.key === "ArrowUp" ? -1 : 0;
    // The arrows scroll the open card.
    if (!step || target.closest("[data-task-panel]")) return;
    const cards = [...(list.current?.querySelectorAll<HTMLElement>("[data-task-open]") ?? [])];
    if (cards.length === 0) return;
    event.preventDefault();
    const at = cards.indexOf(target);
    const next = cards[at === -1 ? (step > 0 ? 0 : cards.length - 1) : Math.min(cards.length - 1, Math.max(0, at + step))];
    next.focus();
    next.scrollIntoView({block: "nearest"});
  };

  const searching = !!(shown?.q || shown?.status);
  // A search's cards stand each on its own.
  const stacks: TaskStack[] = (shown?.stacked ? stacksOf(tasks ?? []) : tasks?.map((task) => ({key: task.id, tasks: [task]}))) ?? [];
  // One under its agent's newest is in no list here: what was read of it.
  const summary = open && (listed ?? (detail.task?.id === open.id ? detail.task : open));
  const panel = summary && (
    <TaskPanel
      key={summary.id}
      root={root}
      summary={summary}
      detail={detail.task?.id === summary.id ? detail.task : undefined}
      error={detail.error}
      busy={busy === summary.id}
      onReview={(verdict, note) => void review(summary, verdict, true, note)}
      redo={redoForm(summary, true)}
      waits={waitsForYou(summary, summary.instance ? instances.get(summary.instance) : undefined)}
      closing={closing === summary.id && !hidden}
      onKeepOpen={() => setClosing(undefined)}
      onRound={openRound}
      onShow={
        summary.status !== "queued" && summary.instance && instances.has(summary.instance)
          ? () => {
              track("hub.task_show", {agent: insightsAgent(summary.agent)});
              onOpenTask(summary.instance!, summary.message_id, summary.started_at);
            }
          : undefined
      }
      onDelete={() => void remove(summary)}
      onClose={close}
    />
  );

  return (
    <div className="flex h-full min-h-0" onKeyDown={onKeyDown} data-tasks-view>
      <PageFrame
        scroller={list}
        heading={heading}
        title="Tasks"
        note="What your agents worked on, kept here after they are gone."
        actions={
          <Button variant="ghost" size="icon" className="size-9 shrink-0 rounded-full text-muted-foreground" onClick={onSettings} aria-label="Task settings" title="Task settings">
            <Settings className="size-4" />
          </Button>
        }
        bar={
          <div className="grid gap-2.5">
            <div className="relative min-w-0">
              <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
              <input
                type="search"
                value={text}
                maxLength={200}
                onChange={(event) => setText(event.target.value)}
                placeholder="Search what was asked and answered"
                aria-label="Search the tasks"
                className="h-10 w-full rounded-xl border bg-card pr-10 pl-9 text-sm outline-none placeholder:text-muted-foreground/80 focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/40 [&::-webkit-search-cancel-button]:hidden"
              />
              {text && (
                <button
                  type="button"
                  onClick={() => setText("")}
                  aria-label="Clear the search"
                  className="absolute top-1/2 right-1 flex size-8 -translate-y-1/2 items-center justify-center rounded-lg text-muted-foreground hover:text-foreground"
                >
                  <X className="size-4" />
                </button>
              )}
            </div>
          <div role="group" aria-label="Which tasks" className="flex gap-1.5 overflow-x-auto pt-px pb-1">
            {taskStatuses.map(({key, label}) => (
              <button
                key={key}
                type="button"
                aria-pressed={query.status === key}
                onClick={() => pickStatus(key)}
                className={cn(
                  "h-8 shrink-0 rounded-full border px-3 text-xs font-medium outline-none transition-colors focus-visible:ring-[3px] focus-visible:ring-ring/40",
                  query.status === key ? "border-primary bg-primary text-primary-foreground" : "bg-background text-muted-foreground hover:text-foreground",
                )}
              >
                {label}
              </button>
            ))}
          </div>
          </div>
        }
      >
          {enabled === false && (
            <p role="status" className="mb-4 rounded-xl border bg-card px-3.5 py-3 text-sm">
              The hub keeps no new tasks.{" "}
              <button type="button" onClick={onSettings} className="font-medium underline underline-offset-4">
                Turn them on
              </button>
            </p>
          )}
          {error && <ReadError what="Couldn't read the tasks" error={error} onRetry={load} className="mb-4" />}
          <p className="sr-only" aria-live="polite">
            {tasks && searching ? `${tasks.length}${more ? " or more" : ""} ${tasks.length === 1 ? "task" : "tasks"} found` : ""}
          </p>
          {tasks?.length === 0 && (
            <div className="mt-16 flex flex-col items-center text-center">
              <Creature mood={shown?.status === "open" && !shown.q ? "happy" : searching ? "puzzled" : "asleep"} className="size-16" />
              <p className="mt-4 text-base font-medium">{shown?.status === "open" && !shown.q ? "Nothing handed out waits" : searching ? "No task matches" : "No tasks yet"}</p>
              <p className="mt-1 max-w-sm text-sm text-muted-foreground">
                {shown?.status === "open" && !shown.q
                  ? "A task you send from the Inbox's box, or send back with Needs redo, stays here until you accept or abandon it."
                  : searching
                  ? "Every word must be in what was asked, the reply, the agent, its directory or machine, or your note."
                  : "The next task an agent works on shows up here. Agents on Tendyard 6.5 or older need an update first."}
              </p>
            </div>
          )}
          {asked.stacked && <TasksOverviewCard root={root} onFilter={pickStatus} />}
          <ul className={cardGrid} aria-label="Tasks">
            {stacks.map(({key, tasks: cards, earlier}, i) => {
              const day = formatDateLabel(cards[0].started_at);
              return [
                (i === 0 || day !== formatDateLabel(stacks[i - 1].tasks[0].started_at)) && (
                  <li key={`day ${day}`} className="col-span-full pt-3 font-mono text-[11px] tracking-[0.08em] text-muted-foreground uppercase first:pt-0">
                    {day}
                  </li>
                ),
                <li key={key} className="min-w-0 space-y-2.5">
                  {cards.map((task) => (
                    <TaskRow key={task.id} task={task} selected={task.id === openID} busy={busy === task.id} waits={waitsForYou(task, task.instance ? instances.get(task.instance) : undefined)} onOpen={openCard} onReview={reviewRow}>
                      {redoForm(task, false)}
                    </TaskRow>
                  ))}
                  {earlier && (
                    <Earlier root={root} instance={key} name={cards[0].instance_name || key} earlier={earlier} above={cards} openID={openID} onOpen={openCard} />
                  )}
                </li>,
              ];
            })}
          </ul>
          {more && (
            <Button variant="outline" size="sm" className="mt-4 rounded-full" onClick={() => setCount((n) => n + PAGE)}>
              Show more
            </Button>
          )}
      </PageFrame>
      {wide ? (
        panel && (
          <aside aria-label="The task" className="w-[460px] shrink-0 border-l bg-background 2xl:w-[540px]">
            {panel}
          </aside>
        )
      ) : (
        <DialogPrimitive.Root open={!!summary && !hidden} onOpenChange={(next) => !next && close()}>
          <DialogPrimitive.Portal>
            <DialogPrimitive.Overlay className="fixed inset-0 z-40 hidden bg-black/30 md:block" />
            <DialogPrimitive.Content aria-describedby={undefined} className="app-frame z-50 bg-background shadow-2xl outline-none md:left-auto md:w-[480px] md:border-l">
              <DialogPrimitive.Title className="sr-only">The task</DialogPrimitive.Title>
              {panel}
            </DialogPrimitive.Content>
          </DialogPrimitive.Portal>
        </DialogPrimitive.Root>
      )}
    </div>
  );
}
