"use client";

import React, {useCallback, useEffect, useLayoutEffect, useMemo, useState} from "react";
import {LoaderCircle, Search} from "lucide-react";
import {createPortal} from "react-dom";
import {Button} from "./ui/button";
import {formatDateLabel} from "@/lib/format-time";
import {costDetails, taskCosts, taskSpan, type TaskSpan} from "@/lib/cost";
import {formatUSD} from "@/lib/format";
import {filterTasks} from "@/lib/task-filter";
import {taskStatusDetail} from "@/lib/server-tasks";
import {HEADER_ACTIONS_ID} from "@/app/header";
import {useChatActions, useChatSelector} from "./chat-provider";
import {TaskGroup} from "./message-list/task-group";
import {EmptyState, StartupScreen} from "./message-list/empty-state";
import {JumpButtons} from "./message-list/jump-buttons";
import {TaskSearchBar} from "./message-list/task-search-bar";
import {useProgressiveTasks} from "./message-list/use-progressive-tasks";
import {useKeepPosition} from "./message-list/use-keep-position";
import {useShowTask} from "./message-list/use-show-task";
import {useTaskSearch} from "./message-list/use-task-search";
import {useTranscriptScroll} from "./message-list/use-transcript-scroll";

// How many recent tasks to show before collapsing older ones behind a
// "Show N older tasks" button. Keeps the initial render lightweight for
// long sessions. Full virtualization (e.g. react-virtuoso) would be the
// proper fix for very long conversations.
const VISIBLE_TASKS_DEFAULT = 5;
// Scrolling this close to the top, with every task the chat holds shown,
// reads the page of tasks before them from the server (lib/history.ts).
const LOAD_EARLIER_PX = 400;

interface MessageListProps {
  onRetryMessage: (clientId: string) => Promise<boolean>;
  onEditMessage: (clientId: string, content: string) => void;
  onDismissMessage: (clientId: string) => void;
  // Stops the running task; unset when it can't be stopped.
  onStopTask?: () => void;
  headerAction?: React.ReactNode;
}

export default function MessageList({
  onRetryMessage,
  onEditMessage,
  onDismissMessage,
  onStopTask,
  headerAction,
}: MessageListProps) {
  const [scrollArea, setScrollArea] = useState<HTMLDivElement | null>(null);
  const [showAllTasks, setShowAllTasks] = useState(false);
  const search = useTaskSearch();
  const {taskQuery, taskFilter, filtersActive, currentSearchResult, setCurrentSearchResult, searchOpen} = search;
  const messages = useChatSelector((chat) => chat.messages);
  // Built as messages stream (useTranscript): unchanged tasks keep their
  // objects, so their memoized components don't render again.
  const timeline = useChatSelector((chat) => chat.timeline);
  const serverStatus = useChatSelector((chat) => chat.serverStatus);
  const agentType = useChatSelector((chat) => chat.agentType);
  const waitingFor = useChatSelector((chat) => chat.waitingFor);
  const sessionCost = useChatSelector((chat) => chat.sessionCost);
  // The server's tasks, for each task's status (none from servers that
  // don't derive them).
  const taskByMessage = useChatSelector((chat) => chat.taskByMessage);
  // The server's tasks before those the chat holds, which it reads a page
  // at a time; the numbers of the tasks shown count them.
  const earlierTasks = useChatSelector((chat) => chat.earlierTasks);
  const loadingEarlier = useChatSelector((chat) => chat.loadingEarlier);
  // A full replay is still arriving: tasks may show their prompt before
  // their reply (TaskGroup's "Loading the reply…").
  const replaying = useChatSelector((chat) => chat.replaying);
  const {loadEarlier} = useChatActions();
  // The page's actions render into the header's slot (one top bar); the
  // embed page has no header, so they get their own row there.
  const [headerSlot, setHeaderSlot] = useState<HTMLElement | null>(null);
  useEffect(() => setHeaderSlot(document.getElementById(HEADER_ACTIONS_ID)), []);
  // What each task spent, as text, so a task whose cost didn't change
  // doesn't render again. A task not sent yet has none, nor one steered
  // into another task. Worked out again when the cost or the tasks' spans
  // change (taskSpan, as JSON), not as their replies stream: it goes
  // through every model call.
  const spans = JSON.stringify(
    timeline.tasks.map((task) => taskSpan(task.prompt, task.prompt.id === undefined ? undefined : taskByMessage.get(task.prompt.id))),
  );
  const costs = useMemo(() => {
    if (!sessionCost) return [];
    return taskCosts(JSON.parse(spans) as TaskSpan[], sessionCost.calls).map((cost) =>
      cost && {label: formatUSD(cost.usd), details: costDetails(cost, cost.unpriced)},
    );
  }, [sessionCost, spans]);
  const filteredTasks = useMemo(
    () => filterTasks(timeline.tasks, serverStatus, taskFilter, taskQuery, taskByMessage),
    [serverStatus, taskByMessage, taskFilter, taskQuery, timeline.tasks],
  );
  const totalMatchCount = filteredTasks.reduce((total, task) => total + task.matchCount, 0);
  const hiddenTaskCount =
    !filtersActive && !showAllTasks && filteredTasks.length > VISIBLE_TASKS_DEFAULT
      ? filteredTasks.length - VISIBLE_TASKS_DEFAULT
      : 0;
  const visibleTasks = hiddenTaskCount > 0 ? filteredTasks.slice(hiddenTaskCount) : filteredTasks;
  const renderedTaskKeys = useProgressiveTasks(
    visibleTasks.slice(0, -1).map(({task}) => task.key),
    visibleTasks.at(-1)?.task.key,
    filtersActive,
  );
  const isEmpty = timeline.tasks.length === 0;
  const layout = `${isEmpty}:${searchOpen}:${filtersActive}`;
  const firstShown = visibleTasks[0]?.task.key ?? "";
  const scroll = useTranscriptScroll(scrollArea, {
    messages,
    content: timeline,
    serverStatus,
    layout,
    start: firstShown,
  });
  // Tasks put above the reader (shown, or read from the server) keep what
  // they see in place.
  const {hold, restore} = useKeepPosition(scrollArea, layout);
  useLayoutEffect(() => restore(), [firstShown, restore]);
  const showEarlier = useCallback(() => {
    hold();
    if (hiddenTaskCount > 0) setShowAllTasks(true);
    else void loadEarlier();
  }, [hiddenTaskCount, hold, loadEarlier]);
  // Scrolling to the top reads the page before.
  const canLoadEarlier = hiddenTaskCount === 0 && earlierTasks > 0 && !filtersActive;
  useEffect(() => {
    if (!scrollArea || !canLoadEarlier) return;
    const onScroll = () => {
      if (scrollArea.scrollTop < LOAD_EARLIER_PX && scrollArea.scrollHeight > scrollArea.clientHeight) {
        hold();
        void loadEarlier();
      }
    };
    scrollArea.addEventListener("scroll", onScroll, {passive: true});
    return () => scrollArea.removeEventListener("scroll", onScroll);
  }, [canLoadEarlier, hold, loadEarlier, scrollArea]);

  // The task the hub asks to show, from its card: every task is drawn, with
  // no filter, and the list goes to it.
  const {close: closeSearch} = search;
  const reveal = useCallback(() => {
    closeSearch();
    setShowAllTasks(true);
  }, [closeSearch]);
  useShowTask({tasks: timeline.tasks, earlierTasks, loadingEarlier, replaying, loadEarlier, reveal, scrollArea});

  const navigateSearchResults = useCallback(
    (direction: -1 | 1) => {
      if (!scrollArea || filteredTasks.length === 0) return;
      const next = (currentSearchResult + direction + filteredTasks.length) % filteredTasks.length;
      setCurrentSearchResult(next);
      scrollArea
        .querySelector<HTMLElement>(`[data-search-result="${next}"]`)
        ?.scrollIntoView({behavior: "smooth", block: "center"});
    },
    [currentSearchResult, filteredTasks.length, scrollArea, setCurrentSearchResult],
  );

  const actions = (
    <>
      <Button
        type="button"
        size="icon"
        variant="ghost"
        className="size-8 rounded-full text-muted-foreground"
        title="Search tasks (⌘F)"
        aria-label="Search tasks"
        aria-expanded={searchOpen}
        onClick={() => search.setSearchOpen((open) => !open)}
      >
        <Search className="size-4" />
      </Button>
      {headerAction}
    </>
  );

  return (
    // Clipped, so the floating buttons can't spill over the header.
    <div className="relative min-h-0 flex-1 overflow-hidden">
      {headerSlot ? (
        createPortal(actions, headerSlot)
      ) : (
        <div className="flex items-center justify-end gap-0.5 border-b px-2 py-1">{actions}</div>
      )}
      <div
        className="h-full overflow-y-auto overscroll-contain"
        ref={setScrollArea}
      >
        {(searchOpen || filtersActive) && (
          <TaskSearchBar
            search={search}
            shown={filteredTasks.length}
            total={timeline.tasks.length}
            matches={totalMatchCount}
            onNavigate={navigateSearchResults}
            earlier={earlierTasks}
            loadingEarlier={loadingEarlier}
            onLoadEarlier={() => void loadEarlier(true)}
          />
        )}
        {timeline.tasks.length === 0 ? (
          <EmptyState
            serverStatus={serverStatus}
            agentType={agentType}
            startup={timeline.prelude}
          />
        ) : (
          // A log: screen readers read what it adds, not each change of a
          // streaming message.
          <div role="log" aria-label="Conversation" aria-relevant="additions" className="mx-auto w-full max-w-[49rem] px-4 pb-10 pt-3 sm:px-6">
            {/* One reading column, centered: 46rem of text inside the padding.
                The time rail and thinking notes sit in the margins beside it. */}
            {timeline.prelude.length > 0 && <StartupScreen messages={timeline.prelude} />}
            {replaying && (
              <p role="status" className="flex items-center gap-1.5 pt-4 text-xs text-muted-foreground" data-replaying>
                <LoaderCircle className="size-3.5 motion-safe:animate-spin" />
                Loading the conversation…
              </p>
            )}
            {(hiddenTaskCount > 0 || canLoadEarlier) && (
              <div className="py-4">
                <Button type="button" variant="outline" size="sm" onClick={showEarlier} disabled={hiddenTaskCount === 0 && loadingEarlier} className="h-8 rounded-full text-xs">
                  {hiddenTaskCount > 0
                    ? `Show ${hiddenTaskCount} older ${hiddenTaskCount === 1 ? "task" : "tasks"}`
                    : loadingEarlier
                      ? "Loading earlier tasks…"
                      : `Show earlier tasks (${earlierTasks} more)`}
                </Button>
              </div>
            )}
            {visibleTasks.length === 0 && filtersActive && (
              <p className="py-10 text-center text-sm text-muted-foreground">
                No tasks match the current search and filter.
              </p>
            )}
            {visibleTasks.map(({task, index, status, serverTask}, visibleIndex) => {
              const searchResultIndex = filteredTasks.findIndex(
                (entry) => entry.task.key === task.key,
              );
              const prevDate = visibleIndex > 0
                ? visibleTasks[visibleIndex - 1].task.prompt.time
                : undefined;
              const currentDate = task.prompt.time;
              const showDateSep = currentDate && (
                !prevDate ||
                new Date(currentDate).toDateString() !== new Date(prevDate).toDateString()
              );
              const isLatest = index === timeline.tasks.length - 1;
              return (
              <React.Fragment key={task.key}>
              {showDateSep && (
                <div className="date-label pt-5 font-mono text-[11px] uppercase tracking-[0.08em] text-muted-foreground">
                  {formatDateLabel(currentDate)}
                </div>
              )}
              <div className="task-view">
              <TaskGroup
                task={task}
                agentType={agentType}
                number={earlierTasks + index + 1}
                cost={costs[index]?.label}
                costDetails={costs[index]?.details}
                status={status}
                statusDetail={taskStatusDetail(serverTask)}
                onRetryMessage={onRetryMessage}
                onEditMessage={onEditMessage}
                onDismissMessage={onDismissMessage}
                onStopTask={onStopTask}
                searchQuery={taskQuery}
                searchResultIndex={searchResultIndex}
                isCurrentSearchResult={
                  Boolean(taskQuery) &&
                  searchResultIndex === currentSearchResult
                }
                deferred={
                  !filtersActive &&
                  visibleIndex < visibleTasks.length - 1 &&
                  !renderedTaskKeys.has(task.key)
                }
                replaying={replaying}
                waitingForUser={isLatest && waitingFor === "answer"}
              />
              </div>
              </React.Fragment>
              );
            })}
          </div>
        )}
      </div>

      <JumpButtons scroll={scroll} />
    </div>
  );
}
