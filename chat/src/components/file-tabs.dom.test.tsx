import {afterEach, describe, expect, test} from "bun:test";
import {act, useMemo, useState} from "react";
import {withDOM} from "@/test/dom";
import {click, key, mount, type Mounted} from "@/test/render";
import {
  activateTab,
  closeAllTabs,
  closeOtherTabs,
  closeTab,
  closeTabsToTheRight,
  emptyTabs,
  keepTab,
  openTab,
  resolveTab,
  setTabView,
  togglePin,
  type FileTabs,
} from "@/lib/file-tabs";
import type {FileTabActions} from "./file-viewer";
import {FileTabStrip, tabShortcut} from "./file-tabs";
import {openedAs} from "./file-viewer";
import {recordInsights} from "@/test/insights";

withDOM();

let view: Mounted | undefined;
afterEach(async () => {
  await view?.unmount();
  view = undefined;
});

let latest: FileTabs = emptyTabs;

// The strip on tabs the reducers change, as the provider has it.
function Harness({initial}: {initial: FileTabs}) {
  const [tabs, setTabs] = useState(initial);
  latest = tabs;
  const actions = useMemo<FileTabActions>(
    () => ({
      activate: (id) => setTabs((current) => activateTab(current, id)),
      keep: (id) => setTabs((current) => keepTab(current, id)),
      togglePin: (id) => setTabs((current) => togglePin(current, id)),
      close: (id) => setTabs((current) => closeTab(current, id)),
      closeOthers: (id) => setTabs((current) => closeOtherTabs(current, id)),
      closeToTheRight: (id) => setTabs((current) => closeTabsToTheRight(current, id)),
      closeAll: () => setTabs((current) => closeAllTabs(current)),
      setView: (id, next) => setTabs((current) => setTabView(current, id, next)),
      resolve: (id, relative) => setTabs((current) => resolveTab(current, id, relative)),
    }),
    [],
  );
  return <FileTabStrip tabs={tabs} actions={actions} panelID="panel" />;
}

const open = (...paths: string[]) => paths.reduce<FileTabs>((state, path) => openTab(state, {path, preview: false}), emptyTabs);
const tabs = () => [...document.querySelectorAll<HTMLElement>("[role=tab]")];
const names = () => tabs().map((tab) => tab.querySelector("span")!.textContent);
const selected = () => document.querySelector<HTMLElement>("[role=tab][aria-selected=true]");
const tab = (name: string) => tabs().find((each) => each.querySelector("span")!.textContent === name)!;
const button = (label: string) => document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!;
const mouse = (element: Element, type: string, init: MouseEventInit = {}) =>
  act(async () => {
    element.dispatchEvent(new MouseEvent(type, {bubbles: true, cancelable: true, ...init}));
  });

describe("the tab strip", () => {
  test("a tablist with a tab per file, the one shown selected and focusable", async () => {
    view = await mount(<Harness initial={open("lib/a.go", "src/b.go")} />);
    expect(document.querySelector("[role=tablist]")?.getAttribute("aria-label")).toBe("Open files");
    expect(names()).toEqual(["a.go", "b.go"]);
    expect(selected()?.textContent).toContain("b.go");
    expect(selected()?.getAttribute("aria-controls")).toBe("panel");
    expect(tabs().map((each) => each.tabIndex)).toEqual([-1, 0]);
    expect(tab("a.go").title).toBe("lib/a.go");
  });

  test("tabs that share a name show their directory", async () => {
    view = await mount(<Harness initial={open("lib/a.go", "cmd/a.go", "b.go")} />);
    expect(tabs().map((each) => each.textContent)).toEqual(["a.golib", "a.gocmd", "b.go"]);
  });

  test("a click shows a tab; the preview tab's name is in italics until double-clicked", async () => {
    view = await mount(<Harness initial={openTab(open("a.go"), {path: "b.go"})} />);
    expect(tab("b.go").dataset.preview).toBe("true");
    expect(tab("b.go").querySelector("span")!.className).toContain("italic");
    await click(tab("a.go"));
    expect(selected()?.textContent).toContain("a.go");
    await mouse(tab("b.go"), "dblclick");
    expect(tab("b.go").dataset.preview).toBeUndefined();
    expect(latest.tabs[1].preview).toBe(false);
  });

  test("× and a middle-click close a tab", async () => {
    view = await mount(<Harness initial={open("a.go", "b.go", "c.go")} />);
    await click(button("Close c.go"));
    expect(names()).toEqual(["a.go", "b.go"]);
    await mouse(tab("a.go"), "auxclick", {button: 1});
    expect(names()).toEqual(["b.go"]);
    // A right-click's auxclick doesn't close.
    await mouse(tab("b.go"), "auxclick", {button: 2});
    expect(names()).toEqual(["b.go"]);
  });

  test("the pin button pins a tab, which moves left and shows a pin in place of ×", async () => {
    view = await mount(<Harness initial={open("a.go", "b.go")} />);
    await click(button("Pin b.go"));
    expect(names()).toEqual(["b.go", "a.go"]);
    expect(tab("b.go").dataset.pinned).toBe("true");
    expect(button("Close b.go")).toBeNull();
    await click(button("Unpin b.go"));
    expect(tab("b.go").dataset.pinned).toBeUndefined();
    expect(button("Close b.go")).not.toBeNull();
  });

  test("the arrow keys, Home and End move between the tabs and show them; Delete closes", async () => {
    view = await mount(<Harness initial={open("a.go", "b.go", "c.go")} />);
    selected()!.focus();
    await key("ArrowRight");
    // Past the last it wraps to the first.
    expect(selected()?.textContent).toContain("a.go");
    expect(document.activeElement).toBe(selected());
    await key("End");
    expect(selected()?.textContent).toContain("c.go");
    await key("ArrowLeft");
    expect(selected()?.textContent).toContain("b.go");
    await key("Home");
    expect(selected()?.textContent).toContain("a.go");
    await key("Delete");
    expect(names()).toEqual(["b.go", "c.go"]);
    expect(document.activeElement).toBe(selected());
  });
});

describe("the tab strip's insights", () => {
  test("a pin and each close are counted; an unpin isn't", async () => {
    const insights = recordInsights();
    view = await mount(<Harness initial={open("a.go", "b.go", "c.go")} />);
    await click(button("Pin b.go"));
    await click(button("Unpin b.go"));
    await click(button("Close c.go"));
    await mouse(tab("a.go"), "auxclick", {button: 1});
    expect(await insights.events()).toEqual([{name: "file.tab_pin"}, {name: "file.tab_close"}, {name: "file.tab_close"}]);
    insights.stop();
  });

  test("a file opened counts by how it shows", () => {
    expect(openedAs("main.go", false)).toBe("text");
    expect(openedAs("README.md", false)).toBe("markdown");
    expect(openedAs("shot.png", false)).toBe("image");
    expect(openedAs("doc.pdf", false)).toBe("pdf");
    expect(openedAs("index.html", false)).toBe("html");
    expect(openedAs("flow.mmd", false)).toBe("other");
    expect(openedAs("README.md", true)).toBe("diff");
  });
});

describe("tabShortcut", () => {
  const press = (code: string, fields: Partial<KeyboardEvent> = {}, target: EventTarget | null = document.body) =>
    tabShortcut({altKey: true, shiftKey: true, ctrlKey: false, metaKey: false, code, target, ...fields});

  test("Alt+Shift+P pins and Alt+Shift+W closes, by the key's code", () => {
    expect(press("KeyP")).toBe("pin");
    expect(press("KeyW")).toBe("close");
    expect(press("KeyQ")).toBeUndefined();
    expect(press("KeyP", {ctrlKey: true})).toBeUndefined();
    expect(press("KeyP", {shiftKey: false})).toBeUndefined();
  });

  test("not in a text field", () => {
    expect(press("KeyP", {}, document.createElement("textarea"))).toBeUndefined();
  });
});
