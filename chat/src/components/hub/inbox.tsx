"use client";

import {createContext, useContext, useCallback, useEffect, useRef, useState, type ReactNode} from "react";
import {ArrowRight, Check, Eye, Gauge, KeyRound, LoaderCircle, PowerOff, RotateCcw} from "lucide-react";
import {toast} from "sonner";
import {RequestForm} from "@/components/request-form";
import {Button} from "@/components/ui/button";
import {createChatAPI} from "@/lib/chat-api";
import {getErrorMessage} from "@/lib/error-utils";
import {formatDuration} from "@/lib/clock";
import {formatAge, formatUSD} from "@/lib/format";
import {displayName, instanceState, type HubInstance} from "@/lib/hub";
import {activity} from "@/lib/hub-format";
import {cardOf, inboxOf} from "@/lib/hub-inbox";
import {noteToastError} from "@/lib/hub-insights";
import {fetchTasks, handOut, noteOf, reviewTask, taskSeconds, type TaskSummary, type TaskVerdict} from "@/lib/hub-tasks";
import {proxiedURL} from "@/lib/hub-updatable";
import {errorCode, statusOf, track} from "@/lib/insights";
import {pendingRequests, type NativeRequest, type RequestResponse} from "@/lib/native-requests";
import {cn} from "@/lib/utils";
import {WorkspaceReview} from "./workspace-review";
import {AgentMeta} from "./agent-meta";
import {useHubTime} from "./clock";
import {useLiveRefresh} from "./live";
import {cardGrid} from "./page-frame";
import {RedoForm} from "./redo-form";
import {Creature} from "./creature";
import {TaskGlyph} from "./tasks/task-row";

// The finished tasks shown before Show more.
const FINISHED = 6;
const Compact = createContext(false);
export interface InboxProps {
  compact?: boolean;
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
export function Inbox({root, compact = false, instances, hubVersion, tasks, onOpen}: InboxProps) {
  const list = Array.from(instances);
  const {waiting, finished} = inboxOf(list);
  const working = compact ? list.filter((item) => instanceState(item) === "working") : [];
  const [all, setAll] = useState(false);
  const shown = all ? finished : finished.slice(0, FINISHED);
  return (
    <Compact value={compact}>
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
            <Button variant="outline" size="sm" className="col-span-full justify-self-start" onClick={() => setAll(true)}>
              Show {finished.length - shown.length} more
            </Button>
          )}
        </InboxSection>
      )}
      {working.length > 0 && (
        <InboxSection title="Running" count={working.length}>
          {working.map((item) => <button key={item.id} className="w-full text-left" onClick={() => onOpen(item.id)}><Summary instance={item} /></button>)}
        </InboxSection>
      )}
    </Compact>
  );
}

function Summary({instance}: {instance: HubInstance}) {
  const info = activity(instance);
  const age = useHubTime((now) => formatAge(info.since, now));
  return (
    <span className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 px-3 py-2 text-sm hover:bg-muted @2xl:grid-cols-[minmax(0,1fr)_7rem_minmax(0,2fr)_6rem_4rem]">
      <span className="truncate font-medium">{displayName(instance)}</span>
      <span className={cn("truncate text-xs", info.tone === "needs" && "text-amber-700 dark:text-amber-400", info.tone === "fault" && "text-state-fault")}>{info.label || instanceState(instance)}</span>
      <span className="truncate text-muted-foreground">{instance.summary?.attention ? info.text : instance.summary?.task?.prompt || info.text}</span>
      <code className="hidden truncate text-xs @2xl:block">{instance.hostname}</code>
      <span className="text-right text-xs text-muted-foreground tabular-nums">{age}</span>
    </span>
  );
}

function Row({instance, children}: {instance: HubInstance; children: ReactNode}) {
  if (!useContext(Compact)) return <>{children}</>;
  return (
    <details className="min-w-0 open:bg-muted/20 [&_article]:rounded-none [&_article]:border-0 [&_article]:shadow-none">
      <summary className="cursor-pointer list-none focus-visible:ring-2 focus-visible:ring-ring"><Summary instance={instance} /></summary>
      {children}
    </details>
  );
}

function InboxSection({title, count, children}: {title: string; count: number; children: ReactNode}) {
  return (
    <section className="mt-8" aria-label={title}>
      <h3 className="flex items-center gap-2 text-[11px] font-semibold tracking-[0.08em] text-muted-foreground uppercase">
        {title}
        <span className="text-muted-foreground/60 tabular-nums">{count}</span>
      </h3>
      <div className={cn("mt-3", useContext(Compact) ? "grid grid-cols-1 divide-y overflow-hidden rounded-lg border bg-card" : cardGrid)}>{children}</div>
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
    <Row instance={instance}>
    <article className="group/row min-w-0 rounded-2xl border bg-card p-3.5 shadow-xs" aria-label={displayName(instance)} data-inbox-item={instance.id}>
      <ItemHead instance={instance} hubVersion={hubVersion} since={waits.since} onOpen={onOpen} />
      <div className="mt-3">{asks ? <WaitingRequest root={root} instance={instance} /> : <WaitingNotice instance={instance} />}</div>
    </article>
    </Row>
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
  useLiveRefresh("tasks", load);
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
  const [busy, setBusy] = useState(false);
  const api = createChatAPI(proxiedURL(root, instance.id, ""));

  const [retry, setRetry] = useState<{label: string; work: () => Promise<void>}>();
  // settle keeps the verdict, then marks the task seen.
  const settle = async (verdict?: TaskVerdict, note = ""): Promise<void> => {
    if (verdict && card) {
      try {
        await reviewTask(root, card.id, verdict, note);
        track("hub.task_review", {variant: verdict, result: "done"});
      } catch (error) {
        track("hub.task_review", {variant: verdict, result: "error", error: errorCode(statusOf(error))});
        setRetry({label: "Retry saving review", work: () => settle(verdict, note)});
        failed("Couldn't keep the review", error);
        return;
      }
    }
    try {
      await api.markSeen();
      setRetry(undefined);
    } catch (error) {
      setRetry({label: "Retry marking seen", work: () => settle()});
      failed(`Couldn't mark ${name} as seen`, error);
    }
  };
  const run = async (work: () => Promise<void>) => {
    if (busy) return;
    setBusy(true);
    try {
      await work();
    } finally {
      setBusy(false);
    }
  };
  const sendBack = (change: string) => {
    void run(async () => {
      try {
        await handOut(root, instance.id, change, card?.id);
      } catch (error) {
        failed(`Couldn't send it to ${name}`, error);
        return;
      }
      setRedo(false);
      toast.success(`Sent to ${name}`);
      await settle("redo", noteOf(change));
    });
  };

  const seconds = card && taskSeconds(card);
  const failure = task?.status === "failed" ? task.errors?.[0] : undefined;
  const reply = failure || card?.excerpt;
  return (
    <Row instance={instance}>
    <article className="group/row min-w-0 rounded-2xl border bg-card p-3.5 shadow-xs" aria-label={name} data-inbox-item={instance.id}>
      <ItemHead
        instance={instance}
        hubVersion={hubVersion}
        since={done.since}
        icon={task ? <TaskGlyph task={{status: task.status}} /> : <Creature mood="proud" className="-my-1 size-7" />}
        onOpen={onOpen}
      />
      <p className="mt-2.5 line-clamp-2 text-sm font-medium [overflow-wrap:anywhere]">{task?.prompt || done.text}</p>
      {reply && <p className={cn("mt-1 line-clamp-3 text-[13px] [overflow-wrap:anywhere] text-muted-foreground", failure && "text-state-fault")}>{reply}</p>}
      {seconds !== undefined && <p className="mt-2 text-xs text-muted-foreground">Duration · {formatDuration(seconds)}</p>}
      <WorkspaceReview url={proxiedURL(root, instance.id, "")} />
      {retry ? (
        <Button className="mt-3" disabled={busy} onClick={() => void run(retry.work)}>{retry.label}</Button>
      ) : redo ? (
        <RedoForm name={name} busy={busy} onSend={sendBack} onCancel={() => setRedo(false)} className="mt-3" />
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
    </Row>
  );
}
