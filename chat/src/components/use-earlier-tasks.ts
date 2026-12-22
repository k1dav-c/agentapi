"use client";

import {useState, useRef, type Dispatch} from "react";
import {toast} from "sonner";
import type {ChatAPI} from "@/lib/chat-api";
import type {ConversationAction} from "@/lib/conversation-state";
import {getErrorMessage} from "@/lib/error-utils";
import {errorCode, statusOf, trackError} from "@/lib/insights";
import {earlierTasks, HISTORY_PAGE_TASKS} from "@/lib/history";
import type {ServerTask} from "@/lib/server-tasks";
import {useLatest} from "@/lib/use-stable-callback";

// useEarlierTasks reads the earlier tasks: a page at a time, the one before
// the earliest the chat holds; with all, until there are none. One read at
// a time: a call while one runs does nothing. A page that doesn't end where
// the chat's tasks start (a full replay replaced them meanwhile) is dropped
// (prependPage).
export function useEarlierTasks({
  api,
  serverTasks,
  dispatch,
}: {
  api: Pick<ChatAPI, "getHistoryPage">;
  serverTasks: ServerTask[];
  dispatch: Dispatch<ConversationAction>;
}) {
  const earlier = earlierTasks(serverTasks);
  const [loadingEarlier, setLoadingEarlier] = useState(false);
  const loadingEarlierRef = useRef(false);
  const serverTasksRef = useLatest(serverTasks);
  const loadEarlier = async (all = false) => {
    if (loadingEarlierRef.current) return;
    let before = serverTasksRef.current[0]?.id;
    if (before === undefined || earlierTasks(serverTasksRef.current) === 0) return;
    loadingEarlierRef.current = true;
    setLoadingEarlier(true);
    try {
      for (;;) {
        const page = await api.getHistoryPage(before, HISTORY_PAGE_TASKS);
        dispatch({type: "earlierLoaded", page});
        const first = page.tasks[0]?.id;
        if (!all || !page.hasMore || first === undefined) break;
        before = first;
      }
    } catch (error) {
      trackError(errorCode(statusOf(error)));
      toast.error("Failed to load earlier tasks", {description: getErrorMessage(error)});
    } finally {
      loadingEarlierRef.current = false;
      setLoadingEarlier(false);
    }
  };
  return {earlier, loadingEarlier, loadEarlier};
}
