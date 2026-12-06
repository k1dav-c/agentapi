import {describe, expect, test} from "bun:test";
import {canReadClipboard, pasteable, pasteInput, pasteStats, readClipboardText} from "./terminal-paste";

describe("readClipboardText", () => {
  test("the clipboard's text where the page can read it", async () => {
    expect(await readClipboardText({readText: async () => "echo hi"})).toBe("echo hi");
  });

  test("null, to ask for the text, without the Clipboard API (plain http)", async () => {
    expect(canReadClipboard(undefined)).toBe(false);
    expect(canReadClipboard({})).toBe(false);
    expect(await readClipboardText(undefined)).toBeNull();
    expect(await readClipboardText({})).toBeNull();
  });

  test("null when the browser refuses (denied, a frame without clipboard-read)", async () => {
    expect(await readClipboardText({readText: () => Promise.reject(new DOMException("denied", "NotAllowedError"))})).toBeNull();
    expect(
      await readClipboardText({
        readText: () => {
          throw new Error("sync throw");
        },
      }),
    ).toBeNull();
  });

  test("null when it holds nothing to paste", async () => {
    expect(await readClipboardText({readText: async () => ""})).toBeNull();
    expect(await readClipboardText({readText: async () => " \n\t"})).toBeNull();
    expect(pasteable(" x ")).toBe(true);
    expect(pasteable(undefined)).toBe(false);
  });
});

describe("pasteStats", () => {
  test("counts lines, a final line break not starting another", () => {
    expect(pasteStats("")).toEqual({lines: 0, chars: 0});
    expect(pasteStats("ls")).toEqual({lines: 1, chars: 2});
    expect(pasteStats("ls\n")).toEqual({lines: 1, chars: 3});
    expect(pasteStats("a\nb\r\nc")).toEqual({lines: 3, chars: 6});
    expect(pasteStats("a\n\nb\n")).toEqual({lines: 3, chars: 5});
  });

  test("counts characters, not UTF-16 units", () => {
    expect(pasteStats("échø 🚀")).toEqual({lines: 1, chars: 6});
  });
});

describe("pasteInput", () => {
  test("Send pastes the text as it is", () => {
    expect(pasteInput("echo hi\n", false)).toEqual({text: "echo hi\n", enter: ""});
    expect(pasteInput("a\nb", false)).toEqual({text: "a\nb", enter: ""});
  });

  test("Send and press Enter adds Enter, without a final line break first", () => {
    expect(pasteInput("echo hi", true)).toEqual({text: "echo hi", enter: "\r"});
    expect(pasteInput("echo hi\n", true)).toEqual({text: "echo hi", enter: "\r"});
    expect(pasteInput("echo hi\r\n", true)).toEqual({text: "echo hi", enter: "\r"});
    expect(pasteInput("a\nb\n\n", true)).toEqual({text: "a\nb\n", enter: "\r"});
  });
});
