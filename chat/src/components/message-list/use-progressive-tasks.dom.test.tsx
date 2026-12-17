import {afterEach, describe, expect, test} from "bun:test";
import {act, useLayoutEffect} from "react";
import {withDOM} from "@/test/dom";
import {mount, type Mounted} from "@/test/render";
import {useProgressiveTasks} from "./use-progressive-tasks";

withDOM();

// What MessageList passes: the keys of the tasks shown, the last the latest.
interface Shown {
  keys: string[];
  paused?: boolean;
}

// Records the rendered keys of every render React commits (not those it
// throws away), as the transcript draws them: a task outside the set is
// folded to its prompt.
function setup() {
  const commits: string[][] = [];
  function Probe({keys, paused = false}: Shown) {
    const rendered = useProgressiveTasks(keys.slice(0, -1), keys.at(-1), paused);
    useLayoutEffect(() => {
      commits.push(keys.filter((key) => rendered.has(key)));
    });
    return null;
  }
  return {commits, Probe};
}

let mounted: Mounted | undefined;
afterEach(async () => {
  await mounted?.unmount();
  mounted = undefined;
});

// Lets requestIdleCallback (or the timeout standing in for it) run.
const idle = () => act(() => new Promise((resolve) => setTimeout(resolve, 120)));

describe("useProgressiveTasks", () => {
  test("a reload renders the latest task at once, the older ones as the browser is idle, newest first", async () => {
    const {commits, Probe} = setup();
    mounted = await mount(<Probe keys={["a", "b", "c"]} />);
    expect(commits[0]).toEqual(["c"]);
    await idle();
    await idle();
    expect(commits.at(-1)).toEqual(["a", "b", "c"]);
    // b filled in before a.
    expect(commits.some((keys) => keys.join() === "b,c")).toBe(true);
  });

  test("the latest task stays rendered when a newer one comes, in every render committed", async () => {
    const {commits, Probe} = setup();
    mounted = await mount(<Probe keys={["a", "b"]} />);
    await idle();
    expect(commits.at(-1)).toEqual(["a", "b"]);
    commits.length = 0;

    // A task sent elsewhere (the API, another tab) arrives: b, shown in
    // full until now, must not fold to its prompt even for one frame. That
    // frame's shorter transcript scrolled a reader at the bottom up, which
    // unpinned them from the end ("N new updates").
    await mounted.rerender(<Probe keys={["a", "b", "c"]} />);
    expect(commits.length).toBeGreaterThan(0);
    for (const keys of commits) expect(keys).toEqual(["a", "b", "c"]);
  });

  test("the window moving on (the oldest task hidden) keeps the tasks rendered", async () => {
    const {commits, Probe} = setup();
    mounted = await mount(<Probe keys={["a", "b", "c"]} />);
    await idle();
    await idle();
    commits.length = 0;
    await mounted.rerender(<Probe keys={["b", "c", "d"]} />);
    for (const keys of commits) expect(keys).toEqual(["b", "c", "d"]);
  });
});
