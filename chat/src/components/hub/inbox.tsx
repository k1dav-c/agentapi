"use client";

import {useCallback, useEffect, useRef, useState, type FormEvent, type ReactNode} from "react";
import {ArrowRight, Check, CircleCheck, Eye, Gauge, KeyRound, LoaderCircle, PowerOff, RotateCcw} from "lucide-react";
import TextareaAutosize from "react-textarea-autosize";
import {toast} from "sonner";
import {RequestForm} from "@/components/request-form";
import {Button} from "@/components/ui/button";
import {createChatAPI} from "@/lib/chat-api";
import {getErrorMessage} from "@/lib/error-utils";
import {formatAge, formatUSD} from "@/lib/format";
import {displayName, type HubInstance} from "@/lib/hub";
import {activity} from "@/lib/hub-format";
import {cardOf, inboxOf} from "@/lib/hub-inbox";
import {noteToastError} from "@/lib/hub-insights";
import {fetchTasks, reviewTask, type TaskSummary, type TaskVerdict} from "@/lib/hub-tasks";
import {proxiedURL} from "@/lib/hub-updatable";
import {errorCode, statusOf, track} from "@/lib/insights";
import {isImeComposing} from "@/lib/keys";
import {pendingRequests, type NativeRequest, type RequestResponse} from "@/lib/native-requests";
import {cn} from "@/lib/utils";
import {AgentMeta} from "./agent-meta";
import {useHubTime} from "./clock";
import {useLiveRefresh} from "./live";
import {TaskGlyph} from "./tasks/task-row";

// The finished tasks shown before Show more.
const FINISHED = 6;
const REFRESH_MS = 60_000;

export interface InboxProps {
  root: string;
  instances: Iterable<HubInstance>;
  hubVersion: string;
  // tasks is whether the hub keeps task cards, which a finished task's reply
  // and review come from.
  tasks?: boolean;
  onOpen: (id: string) => void;
}

// Inbox is what waits for you on every agent, settled in place: approvals,
// questions and plans are answered here, and the tasks that finished unseen
// are reviewed or sent back. Nothing while nothing waits.
export function Inbox({root, instances, hubVersion, tasks, onOpen}: InboxProps) {
  const {waiting, finished} = inboxOf(instances);
  const [all, setAll] = useState(false);
  const shown = all ? finished : finished.slice(0, FINISHED);
  return (
    <>
      {waiting.length > 0 && (
        <InboxSection title="Needs you" count={waiting.length}>
          {waiting.map((instance) => (
            <WaitingItem key={instance.id} root={root} instance={instance} hubVersion={hubVersion} onOpen={onOpen} />
          ))}
        </InboxSection>
      )}
      {finished.length > 0 && (
        <InboxSection title="Finished since you looked" count={finished.length}>
          <FinishedItems root={root} instances={shown} hubVersion={hubVersion} tasks={tasks} onOpen={onOpen} />
          {finished.length > shown.length && (
            <Button variant="outline" size="sm" className="justify-self-start" onClick={() => setAll(true)}>
              Show {finished.length - shown.length} more
            </Button>
          )}
        </InboxSection>
      )}
    </>
  );
}

function InboxSection({title, count, children}: {title: string; count: number; children: ReactNode}) {
  return (
    <section className="mt-8" aria-label={title}>
      <h3 className="flex items-center gap-2 text-[11px] font-semibold tracking-[0.08em] text-muted-foreground uppercase">
        {title}
        <span className="text-muted-foreground/60 tabular-nums">{count}</span>
      </h3>
      <div className="mt-3 grid items-start gap-3 xl:grid-cols-2">{children}</div>
    </section>
  );
}

// ItemHead says whose item it is, since when, and opens its chat.
function ItemHead({instance, hubVersion, since, icon, onOpen}: {instance: HubInstance; hubVersion: string; since?: string; icon?: ReactNode; onOpen: (id: string) => void}) {
  const ago = useHubTime((now) => formatAge(since, now));
  return (
    <div className="flex min-w-0 items-center gap-3">
      {icon}
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-baseline gap-2">
          <span className="truncate text-sm font-medium">{displayName(instance)}</span>
          {since && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">{ago === "now" ? "just now" : ago}</span>}
        </span>
        <AgentMeta instance={instance} hubVersion={hubVersion} />
      </span>
      <Button variant="ghost" size="sm" className="shrink-0 text-muted-foreground" onClick={() => onOpen(instance.id)} aria-label={`Open ${displayName(instance)}`}>
        Open <ArrowRight className="size-3.5" aria-hidden="true" />
      </Button>
    </div>
  );
}

type ItemProps = {root: string; instance: HubInstance; hubVersion: string; onOpen: (id: string) => void};

function WaitingItem({root, instance, hubVersion, onOpen}: ItemProps) {
  const waits = activity(instance);
  const asks = instance.summary?.attention === "request";
  return (
    <article className="min-w-0 rounded-2xl border bg-card p-3.5 shadow-xs" aria-label={displayName(instance)} data-inbox-item={instance.id}>
      <ItemHead instance={instance} hubVersion={hubVersion} since={waits.since} onOpen={onOpen} />
      <div className="mt-3">{asks ? <WaitingRequest root={root} instance={instance} /> : <WaitingNotice instance={instance} />}</div>
    </article>
  );
}

// WaitingNotice is what only the agent's chat can settle: a login, a usage
// limit, an agent that exited.
function WaitingNotice({instance}: {instance: HubInstance}) {
  const waits = activity(instance);
  const attention = instance.summary?.attention;
  const Icon = attention === "limit" ? Gauge : attention === "exited" ? PowerOff : KeyRound;
  return (
    <p className="flex items-start gap-2 text-sm">
      <Icon className="mt-0.5 size-4 shrink-0 text-state-needs" aria-hidden="true" />
      <span className="min-w-0 [overflow-wrap:anywhere]">
        <span className="font-medium text-state-needs">{waits.label}</span> {waits.text}
      </span>
    </p>
  );
}

// WaitingRequest reads the request the agent waits on whole, as the summary
// has only its title, and answers it. The next one comes with the summary
// that says it waits.
function WaitingRequest({root, instance}: {root: string; instance: HubInstance}) {
  const {id, summary} = instance;
  const oldest = summary?.request?.id;
  const [read, setRead] = useState<{request?: NativeRequest; total: number; error?: string}>();
  // The one answered: gone from here before the instance's summary says so.
  const [answered, setAnswered] = useState<string>();
  const [attempt, setAttempt] = useState(0);
  const pending = summary?.pending_requests;
  useEffect(() => {
    let live = true;
    createChatAPI(proxiedURL(root, id, ""))
      .getRequests()
      .then((requests) => {
        const waiting = pendingRequests(requests);
        if (live) setRead({request: waiting[0], total: waiting.length});
      })
      .catch((error: unknown) => live && setRead({total: 0, error: getErrorMessage(error)}));
    return () => {
      live = false;
    };
  }, [root, id, oldest, pending, attempt]);

  const respond = async (request: NativeRequest, response: RequestResponse) => {
    const variant = request.kind;
    try {
      await createChatAPI(proxiedURL(root, id, "")).respondRequest(request.id, response);
    } catch (error) {
      track("hub.inbox_answer", {variant, result: "error", error: errorCode(statusOf(error))});
      // Answered elsewhere, or withdrawn: what waits now.
      if (statusOf(error) === 409 || statusOf(error) === 404) setAttempt((n) => n + 1);
      throw error;
    }
    track("hub.inbox_answer", {variant, result: "done"});
    setAnswered(request.id);
  };

  const request = read?.request;
  if (request && request.id !== answered) return <RequestForm key={request.id} request={request} total={read.total} onRespond={(response) => respond(request, response)} keyboard={false} />;
  if (request) {
    return (
      <p role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
        <Check className="size-4 text-state-ready" aria-hidden="true" /> Answered
      </p>
    );
  }
  return (
    <div className="text-sm">
      <p className="line-clamp-3 font-medium [overflow-wrap:anywhere]">{activity(instance).text}</p>
      {read?.error ? (
        <p role="alert" className="mt-2 flex flex-wrap items-center gap-2 text-xs text-destructive">
          {read.error}
          <Button variant="outline" size="sm" onClick={() => setAttempt((n) => n + 1)}>
            Try again
          </Button>
        </p>
      ) : (
        <p className="mt-2 flex items-center gap-1.5 text-xs text-muted-foreground">
          <LoaderCircle className="size-3.5 motion-safe:animate-spin" aria-hidden="true" /> Reading it…
        </p>
      )}
    </div>
  );
}

function FinishedItems({root, instances, hubVersion, tasks, onOpen}: Omit<InboxProps, "instances"> & {instances: HubInstance[]}) {
  const [cards, setCards] = useState<TaskSummary[]>([]);
  const asked = useRef(0);
  const load = useCallback(() => {
    if (tasks === undefined) return;
    const ask = ++asked.current;
    fetchTasks(root, {q: "", status: ""}, 100)
      .then((answer) => ask === asked.current && setCards(answer.tasks))
      // Without the cards, the items still say what finished.
      .catch(() => undefined);
  }, [root, tasks]);
  useLiveRefresh("tasks", load, REFRESH_MS);
  return instances.map((instance) => <FinishedItem key={`${instance.id} ${instance.summary?.task?.id}`} root={root} instance={instance} hubVersion={hubVersion} card={cardOf(instance, cards)} onOpen={onOpen} />);
}

const failed = (what: string, error: unknown) => noteToastError(toast.error(what, {description: getErrorMessage(error)}), error);

// FinishedItem is a task that finished unseen: what was asked and answered.
// Accept and Needs redo review its card, and Needs redo has the agent told
// what to change; each marks it seen, which takes it out of the inbox.
function FinishedItem({root, instance, hubVersion, card, onOpen}: ItemProps & {card?: TaskSummary}) {
  const task = instance.summary?.task;
  const done = activity(instance);
  const name = displayName(instance);
  const [redo, setRedo] = useState(false);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const api = createChatAPI(proxiedURL(root, instance.id, ""));

  // settle keeps the verdict, then marks the task seen.
  const settle = async (verdict?: TaskVerdict, note = "") => {
    if (verdict && card) {
      try {
        await reviewTask(root, card.id, verdict, note);
        track("hub.task_review", {variant: verdict, result: "done"});
      } catch (error) {
        track("hub.task_review", {variant: verdict, result: "error", error: errorCode(statusOf(error))});
        failed("Couldn't keep the review", error);
        return;
      }
    }
    await api.markSeen().catch((error: unknown) => failed(`Couldn't mark ${name} as seen`, error));
  };
  const run = async (work: () => Promise<void>) => {
    if (busy) return;
    setBusy(true);
    await work();
    setBusy(false);
  };
  const sendBack = (event?: FormEvent) => {
    event?.preventDefault();
    const change = text.trim();
    if (!change) return;
    void run(async () => {
      try {
        await api.sendMessage(change);
      } catch (error) {
        failed(`Couldn't send it to ${name}`, error);
        return;
      }
      setRedo(false);
      setText("");
      toast.success(`Sent to ${name}`);
      // A note is at most 2000 characters; the message has it all.
      await settle("redo", [...change].slice(0, 2000).join(""));
    });
  };

  const failure = task?.status === "failed" ? task.errors?.[0] : undefined;
  const reply = failure || card?.excerpt;
  return (
    <article className="min-w-0 rounded-2xl border bg-card p-3.5 shadow-xs" aria-label={name} data-inbox-item={instance.id}>
      <ItemHead
        instance={instance}
        hubVersion={hubVersion}
        since={done.since}
        icon={task ? <TaskGlyph task={{status: task.status}} /> : <CircleCheck className="size-4 shrink-0 text-state-ready" aria-hidden="true" />}
        onOpen={onOpen}
      />
      <p className="mt-2.5 line-clamp-2 text-sm font-medium [overflow-wrap:anywhere]">{task?.prompt || done.text}</p>
      {reply && <p className={cn("mt-1 line-clamp-3 text-[13px] [overflow-wrap:anywhere] text-muted-foreground", failure && "text-state-fault")}>{reply}</p>}
      {redo ? (
        <form onSubmit={sendBack} className="mt-3 grid gap-2">
          <TextareaAutosize
            autoFocus
            minRows={2}
            maxRows={8}
            value={text}
            disabled={busy}
            onChange={(event) => setText(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter" && (event.metaKey || event.ctrlKey) && !isImeComposing(event)) sendBack(event);
              if (event.key === "Escape") {
                event.stopPropagation();
                setRedo(false);
              }
            }}
            aria-label={`What ${name} should change`}
            placeholder="What should change? It goes to the agent."
            className="w-full resize-none rounded-lg border bg-background px-2.5 py-2 text-base leading-6 outline-none focus:border-ring focus:ring-2 focus:ring-ring/20 sm:text-sm sm:leading-5"
          />
          <div className="flex justify-end gap-2">
            <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => setRedo(false)}>
              Cancel
            </Button>
            <Button type="submit" size="sm" disabled={busy || !text.trim()}>
              Send back
            </Button>
          </div>
        </form>
      ) : (
        <div className="mt-3 flex flex-wrap items-center gap-2">
          {card && (
            <Button variant="outline" size="sm" disabled={busy} onClick={() => void run(() => settle("accepted"))}>
              <Check className="size-3.5" aria-hidden="true" /> Accept
            </Button>
          )}
          <Button variant="outline" size="sm" disabled={busy} onClick={() => setRedo(true)}>
            <RotateCcw className="size-3.5" aria-hidden="true" /> Needs redo
          </Button>
          <Button variant="ghost" size="sm" className="text-muted-foreground" disabled={busy} onClick={() => void run(() => settle())}>
            <Eye className="size-3.5" aria-hidden="true" /> Mark seen
          </Button>
          {card?.cost && <span className="ml-auto text-xs text-muted-foreground tabular-nums">{formatUSD(card.cost.usd)}</span>}
        </div>
      )}
    </article>
  );
}
