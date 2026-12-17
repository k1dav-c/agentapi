"use client";

import {useEffect, useState} from "react";

// useProgressiveTasks returns the keys of the tasks rendered in full so
// far. A reload lands at the latest task, so only that one renders right
// away; older tasks show their prompt and fill in one at a time while the
// browser is idle, newest first: rendering every step of several long tasks
// at once froze slower devices for seconds. Nothing fills in while paused
// (search and filters render everything).
//
// The latest task (latestKey) counts as rendered, and stays so once a newer
// task comes: it is on screen in full already. Deferring it then would fold
// it to its prompt until the browser is idle, and that frame's shorter
// transcript scrolled a reader at the bottom up, which unpinned them from
// the end.
export function useProgressiveTasks(olderTaskKeys: readonly string[], latestKey: string | undefined, paused: boolean): ReadonlySet<string> {
  const [rendered, setRendered] = useState<ReadonlySet<string>>(() => new Set(latestKey ? [latestKey] : []));
  // In the same render, before React commits: the task is never deferred.
  if (latestKey && !rendered.has(latestKey)) setRendered(new Set(rendered).add(latestKey));
  const keys = olderTaskKeys.join("\n");
  useEffect(() => {
    if (paused || keys === "") return;
    const next = keys.split("\n").reverse().find((key) => !rendered.has(key));
    if (next === undefined) return;
    const render = () => setRendered((previous) => new Set(previous).add(next));
    if (typeof window.requestIdleCallback === "function") {
      const handle = window.requestIdleCallback(render, {timeout: 500});
      return () => window.cancelIdleCallback(handle);
    }
    const handle = window.setTimeout(render, 50);
    return () => window.clearTimeout(handle);
  }, [paused, keys, rendered]);
  return rendered;
}
