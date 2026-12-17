import {afterEach, beforeEach, describe, expect, test} from "bun:test";
import {act} from "react";
import type {SendResult} from "@/lib/chat-api";
import {notesStorageKey} from "@/lib/review-notes";
import {withDOM} from "@/test/dom";
import {mount, settle} from "@/test/render";
import {DiffView} from "./diff-view";
import {ReviewNotesDock, ReviewNotesHolder} from "./review-notes";

withDOM();

let view: Awaited<ReturnType<typeof mount>> | undefined;
let sent: string[] = [];
beforeEach(() => {
  sent = [];
  localStorage.clear();
});
afterEach(async () => {
  await view?.unmount();
  view = undefined;
});

const diff = "--- a/lib/foo.go\n+++ b/lib/foo.go\n@@ -10,3 +10,4 @@\n func foo() {\n-\treturn 1\n+\tlog.Print(1)\n+\treturn 2\n }";
const sendMessage = async (message: string): Promise<SendResult> => {
  sent.push(message);
  return {ok: true, queued: false};
};

const tree = (epoch: string) => (
  <ReviewNotesHolder scope="http://agent.test" epoch={epoch} sendMessage={sendMessage}>
    <DiffView diff={diff} label="Uncommitted changes" notesPath="lib/foo.go" />
    <ReviewNotesDock />
  </ReviewNotesHolder>
);

const button = (name: string) => {
  const found = [...document.querySelectorAll("button")].find((each) => (each.getAttribute("aria-label") ?? each.textContent) === name);
  if (!found) throw new Error(`no button ${name}`);
  return found;
};
const click = (element: HTMLElement, init: MouseEventInit = {}) =>
  act(async () => {
    element.dispatchEvent(new MouseEvent("click", {bubbles: true, detail: 1, ...init}));
  });
// Types into a React-controlled textarea.
const type = (text: string) =>
  act(async () => {
    const area = document.querySelector<HTMLTextAreaElement>("[data-note-editor] textarea")!;
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(area, text);
    area.dispatchEvent(new Event("input", {bubbles: true}));
  });

describe("notes on a diff", () => {
  test("numbers the lines of the file as it is now", async () => {
    view = await mount(tree("e1"));
    const numbers = [...document.querySelectorAll("[data-note-line]")].map((each) => each.textContent);
    // The removed line has no number on the new side.
    expect(numbers).toEqual(["10", "11", "12", "13"]);
  });

  test("a range is written, kept, sent as one message and cleared", async () => {
    view = await mount(tree("e1"));
    await click(button("Line 11: write a note"));
    await click(button("Line 12: write a note"), {shiftKey: true});
    expect(document.querySelector("[data-note-editor]")?.textContent).toContain("Note on lines 11-12 of lib/foo.go");
    await type("use the logger");
    await click(button("Save note"));
    expect(document.querySelector("[data-review-note]")?.textContent).toContain("Lines 11-12");
    expect(document.querySelector("[data-review-notes]")?.textContent).toContain("1 note on the changes");
    expect(JSON.parse(localStorage.getItem(notesStorageKey("http://agent.test"))!).epoch).toBe("e1");

    await click(button("Send notes"));
    await settle();
    expect(sent).toEqual(["Notes on the changes:\n\nFile: lib/foo.go\nLines: 11-12\nExcerpt: log.Print(1)\nNote: use the logger"]);
    expect(document.querySelector("[data-review-notes]")).toBeNull();
    expect(localStorage.getItem(notesStorageKey("http://agent.test"))).toBeNull();
  });

  test("a note is edited and deleted before it is sent", async () => {
    view = await mount(tree("e1"));
    await click(button("Line 13: write a note"));
    await type("first");
    await click(button("Save note"));
    await click(button("Edit the note on line 13"));
    await type("second");
    await click(button("Save note"));
    expect(document.querySelector("[data-review-note]")?.textContent).toContain("second");
    await click(button("Delete the note on line 13"));
    expect(document.querySelector("[data-review-note]")).toBeNull();
  });

  test("a reload keeps the notes; another conversation drops them", async () => {
    view = await mount(tree("e1"));
    await click(button("Line 10: write a note"));
    await type("keep me");
    await click(button("Save note"));
    await view.unmount();

    // Before the chat knows the epoch, the notes stay.
    view = await mount(tree(""));
    expect(document.querySelector("[data-review-notes]")?.textContent).toContain("1 note");
    await view.rerender(tree("e1"));
    expect(document.querySelector("[data-review-notes]")?.textContent).toContain("1 note");
    // The conversation was cleared.
    await view.rerender(tree("e2"));
    expect(document.querySelector("[data-review-notes]")).toBeNull();
    expect(localStorage.getItem(notesStorageKey("http://agent.test"))).toBeNull();
  });
});
