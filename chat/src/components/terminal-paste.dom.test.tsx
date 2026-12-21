import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import type {Terminal} from "@xterm/xterm";
import {withDOM} from "@/test/dom";
import {button, click, mount, renderHook, settle} from "@/test/render";
import {TerminalKeyBar} from "./terminal-chrome";
import {PasteForm, usePaste} from "./terminal-paste";
import {Dialog} from "./ui/dialog";
import {recordInsights} from "@/test/insights";

withDOM();

let unmount: (() => Promise<void>) | undefined;
afterEach(async () => {
  await unmount?.();
  unmount = undefined;
  Reflect.deleteProperty(navigator, "clipboard");
});

// The page's clipboard: readText, or none (plain http).
function setClipboard(readText?: () => Promise<string>) {
  Object.defineProperty(navigator, "clipboard", {value: readText ? {readText} : undefined, configurable: true});
}

// A terminal that records what is pasted into it and whether it got the
// focus; keys are what the key bar sent past it (Enter).
async function keyBar({touch = false, keyboardOpen = false} = {}) {
  const log = {pasted: [] as string[], keys: [] as string[], focused: 0, modifiers: [] as (string | null)[]};
  const term = {
    paste: (text: string) => void log.pasted.push(text),
    focus: () => void log.focused++,
    blur: () => {},
    textarea: undefined,
  } as unknown as Terminal;
  const view = await mount(
    <TerminalKeyBar
      termRef={{current: term}}
      touch={touch}
      keyboardOpen={keyboardOpen}
      modifier="ctrl"
      onModifier={(held) => void log.modifiers.push(held)}
      onKeys={(data) => void log.keys.push(data)}
    />,
  );
  unmount = view.unmount;
  return {container: view.container, log};
}

// The dialog's frame is Radix's, which these tests don't draw (see
// @/test/dom): the hook says when it asks, and its body is checked inside
// its root.
async function paste({touch = false, keyboardOpen = false} = {}) {
  const log = {pasted: [] as string[], keys: [] as string[], focused: 0};
  const term = {paste: (text: string) => void log.pasted.push(text), focus: () => void log.focused++, textarea: undefined} as unknown as Terminal;
  const hook = await renderHook(usePaste, {termRef: {current: term}, touch, keyboardOpen, onKeys: (data: string) => void log.keys.push(data), onModifier: () => {}});
  unmount = hook.unmount;
  return {hook: hook.result, log};
}

async function form() {
  const sent: [string, boolean][] = [];
  let cancelled = 0;
  const view = await mount(
    <Dialog open>
      <PasteForm onSend={(text, enter) => void sent.push([text, enter])} onCancel={() => cancelled++} />
    </Dialog>,
  );
  unmount = view.unmount;
  return {container: view.container, sent, cancelled: () => cancelled};
}

// type sets the field as a paste into it does.
async function type(container: HTMLElement, text: string) {
  const area = container.querySelector("textarea");
  if (!area) throw new Error("no field");
  await act(async () => {
    const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    set.call(area, text);
    area.dispatchEvent(new Event("input", {bubbles: true}));
  });
}

const stats = (container: HTMLElement) => container.querySelector("[data-paste-stats]")?.textContent;

describe("the key bar's Paste", () => {
  test("pastes the clipboard through the terminal's paste, the held Ctrl let go", async () => {
    setClipboard(async () => "echo pasted-ok");
    const {container, log} = await keyBar();
    await click(button(container, "Paste"));
    await settle();
    expect(log.pasted).toEqual(["echo pasted-ok"]);
    expect(log.keys).toEqual([]);
    expect(log.modifiers).toEqual([null]);
    expect(log.focused).toBe(1);
  });

  test("on a touch screen, leaves a closed keyboard closed", async () => {
    setClipboard(async () => "ls");
    const {container, log} = await keyBar({touch: true});
    await click(button(container, "Paste"));
    await settle();
    expect(log.pasted).toEqual(["ls"]);
    expect(log.focused).toBe(0);
  });
});

describe("Paste without the clipboard", () => {
  test("without the Clipboard API (plain http), asks for the text from the tap", async () => {
    setClipboard();
    const {hook, log} = await paste();
    await act(async () => hook.current.press());
    expect(hook.current.asking).toBe(true);
    expect(log.pasted).toEqual([]);
  });

  test("when reading is refused or the clipboard is empty, asks for the text", async () => {
    for (const readText of [() => Promise.reject(new DOMException("denied", "NotAllowedError")), async () => ""]) {
      setClipboard(readText);
      const {hook, log} = await paste();
      await act(async () => hook.current.press());
      await settle();
      expect(hook.current.asking).toBe(true);
      expect(log.pasted).toEqual([]);
      await unmount?.();
      unmount = undefined;
    }
  });

  test("sending pastes, adds Enter if asked, closes and goes back to the terminal", async () => {
    setClipboard();
    const {hook, log} = await paste();
    await act(async () => hook.current.press());
    await act(async () => hook.current.send("echo one\n", false));
    expect(hook.current.asking).toBe(false);
    expect(log.pasted).toEqual(["echo one\n"]);
    expect(log.keys).toEqual([]);
    expect(log.focused).toBe(1);
    await act(async () => hook.current.press());
    await act(async () => hook.current.send("echo two\n", true));
    expect(log.pasted).toEqual(["echo one\n", "echo two"]);
    expect(log.keys).toEqual(["\r"]);
  });

  test("on a touch screen the keyboard comes back only if it was up", async () => {
    setClipboard();
    const closed = await paste({touch: true});
    await act(async () => closed.hook.current.press());
    await act(async () => closed.hook.current.send("ls", true));
    expect(closed.log.focused).toBe(0);
    await unmount?.();
    unmount = undefined;
    const open = await paste({touch: true, keyboardOpen: true});
    await act(async () => open.hook.current.press());
    await act(async () => open.hook.current.send("ls", true));
    expect(open.log.focused).toBe(1);
  });
});

describe("Paste's insights", () => {
  test("a paste from the clipboard is the key's", async () => {
    const insights = recordInsights();
    setClipboard(async () => "ls");
    const {container} = await keyBar();
    await click(button(container, "Paste"));
    await settle();
    expect(await insights.events()).toEqual([{name: "terminal.paste", variant: "key"}]);
    insights.stop();
  });

  test("the dialog's funnel: done when it pastes, cancel when closed without", async () => {
    const insights = recordInsights();
    setClipboard();
    const {hook} = await paste();
    await act(async () => hook.current.press());
    await act(async () => hook.current.send("ls", false));
    await act(async () => hook.current.press());
    await act(async () => hook.current.setAsking(false));
    expect(await insights.events()).toEqual([
      {name: "dialog.open", variant: "terminal_paste"},
      {name: "terminal.paste", variant: "dialog"},
      {name: "dialog.end", variant: "terminal_paste", result: "done"},
      {name: "dialog.open", variant: "terminal_paste"},
      {name: "dialog.end", variant: "terminal_paste", result: "cancel"},
    ]);
    insights.stop();
  });
});

describe("the paste dialog's form", () => {
  test("a field to paste into, Send only once it has text", async () => {
    const {container, sent} = await form();
    expect(container.querySelector("textarea")?.getAttribute("placeholder")).toBe("Paste here");
    expect(button(container, "Send")?.disabled).toBe(true);
    expect(button(container, "Send and press Enter")?.disabled).toBe(true);
    await type(container, "echo one\n");
    expect(stats(container)).toBe("1 line · 9 characters");
    await click(button(container, "Send"));
    expect(sent).toEqual([["echo one\n", false]]);
  });

  test("Send and press Enter, and Cancel", async () => {
    const {container, sent, cancelled} = await form();
    await type(container, "echo two");
    await click(button(container, "Send and press Enter"));
    await click(button(container, "Cancel"));
    expect(sent).toEqual([["echo two", true]]);
    expect(cancelled()).toBe(1);
  });

  test("several lines say each may run", async () => {
    const {container} = await form();
    await type(container, "cd /tmp\nls\n");
    expect(stats(container)).toContain("2 lines · 11 characters");
    expect(stats(container)).toContain("Each line may run as a command.");
  });
});
