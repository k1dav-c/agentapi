import {describe, expect, test} from "bun:test";
import {
  activateTab,
  activeTab,
  capTabs,
  closeAllTabs,
  closeOtherTabs,
  closeTab,
  closeTabsToTheRight,
  emptyTabs,
  keepTab,
  openTab,
  parseStoredTabs,
  pinTab,
  resolveTab,
  serializeTabs,
  setTabView,
  tabLabels,
  tabsStorageKey,
  togglePin,
  unpinTab,
  type FileTabs,
} from "./file-tabs";

// Opens each path as a tab that stays.
const kept = (...paths: string[]) => paths.reduce<FileTabs>((state, path) => openTab(state, {path, preview: false}), emptyTabs);
const paths = (state: FileTabs) => state.tabs.map((tab) => tab.path);
const id = (state: FileTabs, path: string) => state.tabs.find((tab) => tab.path === path)!.id;
const shown = (state: FileTabs) => activeTab(state)?.path;

describe("openTab", () => {
  test("a preview open takes the preview tab's place", () => {
    let state = openTab(emptyTabs, {path: "a.go"});
    expect(state.tabs[0].preview).toBe(true);
    state = openTab(state, {path: "b.go"});
    expect(paths(state)).toEqual(["b.go"]);
    expect(shown(state)).toBe("b.go");
  });

  test("a tab that stays isn't replaced; the new one goes after the tab shown", () => {
    let state = kept("a.go", "b.go");
    state = activateTab(state, id(state, "a.go"));
    state = openTab(state, {path: "c.go"});
    expect(paths(state)).toEqual(["a.go", "c.go", "b.go"]);
    state = openTab(state, {path: "d.go"});
    // d.go replaces the preview tab c.go in its place.
    expect(paths(state)).toEqual(["a.go", "d.go", "b.go"]);
  });

  test("a file with a tab activates it with the new line, change and view, and reads it again", () => {
    let state = kept("a.go", "b.go");
    const before = state.tabs[0];
    state = openTab(state, {path: "a.go", line: 12, change: "diff", view: "file"});
    expect(paths(state)).toEqual(["a.go", "b.go"]);
    expect(shown(state)).toBe("a.go");
    expect(state.tabs[0]).toMatchObject({line: 12, change: "diff", view: "file", revision: before.revision + 1});
    // Without a line it keeps the one it had.
    state = openTab(state, {path: "a.go"});
    expect(state.tabs[0].line).toBe(12);
  });

  test("opening the preview tab's file to keep makes it stay", () => {
    let state = openTab(emptyTabs, {path: "a.go"});
    state = openTab(state, {path: "a.go", preview: false});
    expect(state.tabs[0].preview).toBe(false);
  });

  test("finds a tab by the path the server named its file by", () => {
    let state = kept("/home/me/app/a.go");
    state = resolveTab(state, state.tabs[0].id, "a.go");
    state = openTab(state, {path: "a.go", line: 3});
    expect(paths(state)).toEqual(["/home/me/app/a.go"]);
    expect(state.tabs[0].line).toBe(3);
  });

  test("replaces puts the file found in the place of the tab it was looked for in", () => {
    let state = kept("x.go", "docs/a.md");
    state = pinTab(state, id(state, "docs/a.md"));
    state = openTab(state, {path: "app/docs/a.md", requestedPath: "docs/a.md", replaces: "docs/a.md"});
    expect(paths(state)).toEqual(["app/docs/a.md", "x.go"]);
    expect(state.tabs[0]).toMatchObject({pinned: true, requestedPath: "docs/a.md"});
    expect(shown(state)).toBe("app/docs/a.md");
  });

  test("new tabs go after the pinned ones", () => {
    let state = kept("a.go");
    state = pinTab(state, id(state, "a.go"));
    state = openTab(state, {path: "b.go", preview: false});
    state = activateTab(state, id(state, "a.go"));
    state = openTab(state, {path: "c.go", preview: false});
    expect(paths(state)).toEqual(["a.go", "c.go", "b.go"]);
  });
});

describe("capTabs", () => {
  test("closes the tabs shown longest ago past the limit, never a pinned one or the one shown", () => {
    let state = kept("a", "b", "c");
    state = pinTab(state, id(state, "a"));
    state = activateTab(state, id(state, "b"));
    state = openTab(state, {path: "d", preview: false}, 2);
    // c was shown longest ago of the unpinned tabs.
    expect(paths(state)).toEqual(["a", "b", "d"]);
    state = activateTab(state, id(state, "b"));
    state = capTabs(state, 1);
    expect(paths(state)).toEqual(["a", "b"]);
  });
});

describe("pins", () => {
  test("pinning moves a tab to the end of the pinned ones and keeps it", () => {
    let state = kept("a", "b", "c");
    state = openTab(state, {path: "d"});
    state = pinTab(state, id(state, "c"));
    state = pinTab(state, id(state, "d"));
    expect(paths(state)).toEqual(["c", "d", "a", "b"]);
    expect(state.tabs[1]).toMatchObject({pinned: true, preview: false});
  });

  test("unpinning moves it to the start of those that aren't pinned", () => {
    let state = kept("a", "b", "c");
    state = pinTab(state, id(state, "b"));
    state = pinTab(state, id(state, "c"));
    state = unpinTab(state, id(state, "b"));
    expect(paths(state)).toEqual(["c", "b", "a"]);
    state = togglePin(state, id(state, "a"));
    expect(paths(state)).toEqual(["c", "a", "b"]);
    state = togglePin(state, id(state, "a"));
    expect(paths(state)).toEqual(["c", "a", "b"]);
    expect(state.tabs[1].pinned).toBe(false);
  });
});

describe("closing", () => {
  test("closing the tab shown shows the one shown before it", () => {
    let state = kept("a", "b", "c");
    state = activateTab(state, id(state, "a"));
    state = activateTab(state, id(state, "c"));
    state = closeTab(state, id(state, "c"));
    expect(shown(state)).toBe("a");
    state = closeTab(state, id(state, "b"));
    expect(shown(state)).toBe("a");
    state = closeTab(state, id(state, "a"));
    expect(state).toMatchObject({tabs: [], active: null});
  });

  test("close others, to the right and all keep the pinned tabs", () => {
    let state = kept("a", "b", "c", "d");
    state = pinTab(state, id(state, "d"));
    expect(paths(state)).toEqual(["d", "a", "b", "c"]);

    const others = closeOtherTabs(state, id(state, "b"));
    expect(paths(others)).toEqual(["d", "b"]);
    expect(shown(others)).toBe("b");

    const right = closeTabsToTheRight(activateTab(state, id(state, "c")), id(state, "a"));
    expect(paths(right)).toEqual(["d", "a"]);
    expect(shown(right)).toBe("a");

    const all = closeAllTabs(state);
    expect(paths(all)).toEqual(["d"]);
    expect(shown(all)).toBe("d");
    expect(closeAllTabs(kept("a"))).toMatchObject({tabs: [], active: null});
  });
});

test("keepTab and setTabView", () => {
  let state = openTab(emptyTabs, {path: "a"});
  state = keepTab(state, state.tabs[0].id);
  expect(state.tabs[0].preview).toBe(false);
  state = setTabView(state, state.tabs[0].id, "diff");
  expect(state.tabs[0].view).toBe("diff");
  expect(setTabView(state, state.tabs[0].id, "diff")).toBe(state);
});

describe("resolveTab", () => {
  test("notes the path the server named", () => {
    let state = kept("/w/a.go");
    state = resolveTab(state, state.tabs[0].id, "a.go");
    expect(state.tabs[0].relative).toBe("a.go");
  });

  test("a tab for a file another tab has makes way for it", () => {
    let state = kept("a.go", "x.go");
    state = pinTab(state, id(state, "a.go"));
    state = openTab(state, {path: "/w/a.go", line: 9});
    const other = id(state, "/w/a.go");
    state = resolveTab(state, other, "a.go");
    expect(paths(state)).toEqual(["a.go", "x.go"]);
    expect(shown(state)).toBe("a.go");
    expect(state.tabs[0]).toMatchObject({line: 9, relative: "a.go", pinned: true});
  });
});

describe("tabLabels", () => {
  test("names tabs by their file, and twins by as much directory as tells them apart", () => {
    expect(tabLabels(["lib/a.go", "src/lib/b.go", "src/x/b.go", "app/src/lib/b.go", "README.md", "/README.md"])).toEqual([
      {name: "a.go"},
      {name: "b.go", directory: "src/lib"},
      {name: "b.go", directory: "…/x"},
      {name: "b.go", directory: "app/src/lib"},
      {name: "README.md", directory: "."},
      {name: "README.md", directory: "/"},
    ]);
  });
});

describe("storage", () => {
  test("keeps the tabs without what is only in memory", () => {
    let state = kept("a.go", "b.go");
    state = openTab(state, {path: "c.go", change: "diff", line: 4, view: "diff"});
    state = pinTab(state, id(state, "b.go"));
    const restored = parseStoredTabs(serializeTabs(state)!);
    expect(paths(restored)).toEqual(["b.go", "a.go", "c.go"]);
    expect(restored.active).toBe(state.active);
    expect(restored.clock).toBe(state.clock);
    expect(restored.tabs[2]).toMatchObject({preview: true, line: 4, view: "diff", revision: 0});
    expect(restored.tabs[2].change).toBeUndefined();
    expect(restored.tabs[0].pinned).toBe(true);
  });

  test("nothing without tabs", () => {
    expect(serializeTabs(emptyTabs)).toBeNull();
    expect(tabsStorageKey("http://a")).toBe("agentapi.chat.file-tabs:http://a");
  });

  test("leaves out what it doesn't understand, and throws on what isn't tabs", () => {
    const stored = JSON.stringify({
      active: "gone",
      clock: 1,
      tabs: [
        null,
        {id: "t1", path: ""},
        {id: "t2", path: "a", preview: true, view: "bogus", line: 0, used: 2},
        {id: "t2", path: "dup"},
        {id: "t3", path: "b", preview: true, pinned: false},
        {id: "t9", path: "c", pinned: true, preview: true},
      ],
    });
    const state = parseStoredTabs(stored);
    expect(paths(state)).toEqual(["c", "a", "b"]);
    expect(state.tabs.map((tab) => tab.preview)).toEqual([false, true, false]);
    expect(state.tabs[1]).toMatchObject({view: undefined, line: undefined});
    expect(state.active).toBe("t9");
    // New ids don't take a stored one.
    expect(state.clock).toBe(9);
    expect(() => parseStoredTabs("[]")).toThrow();
    expect(() => parseStoredTabs("null")).toThrow();
  });
});
