import {afterEach, expect, test} from "bun:test";
import {withDOM} from "@/test/dom";
import {click, mount, type Mounted} from "@/test/render";
import type {FileContent} from "@/lib/chat-api";
import {CopyFile} from "./file-viewer-dialog";

withDOM();

let view: Mounted | undefined;
afterEach(async () => {
  await view?.unmount();
  view = undefined;
});

test("Copy copies the file's whole text and says so", async () => {
  const copied: string[] = [];
  Object.defineProperty(navigator, "clipboard", {configurable: true, value: {writeText: async (text: string) => void copied.push(text)}});
  const content = "# Title\n\n\ttabs and a last line\n";
  view = await mount(<CopyFile file={{relative: "docs/a.md", content, size: content.length, binary: false, truncated: false} as FileContent} />);
  const button = document.querySelector("button")!;
  expect(button.getAttribute("aria-label")).toBe("Copy the file's text");
  await click(button);
  expect(copied).toEqual([content]);
  expect(button.getAttribute("aria-label")).toBe("Copied the file's text");
});
