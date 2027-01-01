"use client";

import {useCallback, useRef, useState} from "react";
import {getErrorMessage} from "@/lib/error-utils";
import {fetchTasks, type TaskDetail, type TaskQuery, type TaskSummary} from "@/lib/hub-tasks";
import {useLiveRefresh} from "../live";

// useTasks reads the first count cards of query, again as they change. An
// answer that comes after a later question's is dropped.
export function useTasks(root: string, query: TaskQuery, count: number) {
  const [state, setState] = useState<{tasks?: TaskSummary[]; more: boolean; error?: string; query?: TaskQuery}>({more: false});
  const asked = useRef(0);
  const load = useCallback(() => {
    const ask = ++asked.current;
    fetchTasks(root, query, count)
      .then((answer) => ask === asked.current && setState({...answer, query}))
      .catch((error: unknown) => ask === asked.current && setState((last) => ({...last, error: getErrorMessage(error)})));
  }, [root, query, count]);
  useLiveRefresh("tasks", load);
  // put shows a card as the hub answered a change of it.
  const put = useCallback((task: TaskDetail) => {
    setState((last) => ({...last, tasks: last.tasks?.map((old) => (old.id === task.id ? {...task, excerpt: old.excerpt, earlier: old.earlier} : old))}));
  }, []);
  return {...state, load, put};
}
