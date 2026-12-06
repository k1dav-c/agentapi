// Pasting into the shell terminal from its key bar. A phone's long-press
// Paste rarely reaches xterm's hidden input, so the Paste key reads the
// clipboard itself. The Clipboard API only exists on secure pages (https,
// localhost) and needs clipboard-read in a frame, and the browser may refuse
// it: then the terminal asks for the text in a field the system's Paste
// works in.

// What readText needs of navigator.clipboard.
export interface ClipboardReader {
  readText?: () => Promise<string>;
}

// canReadClipboard is whether the page has the Clipboard API's readText:
// not over plain http.
export function canReadClipboard(clipboard: ClipboardReader | undefined): clipboard is Required<ClipboardReader> {
  return typeof clipboard?.readText === "function";
}

// readClipboardText is the clipboard's text, or null when it can't be read
// (no Clipboard API, refused) or holds nothing to paste: the cue to ask for
// it instead. Call it from the tap, which the browser's permission needs.
export async function readClipboardText(clipboard: ClipboardReader | undefined): Promise<string | null> {
  if (!canReadClipboard(clipboard)) return null;
  try {
    const text = await clipboard.readText();
    return pasteable(text) ? text : null;
  } catch {
    return null;
  }
}

// pasteable is whether text is worth pasting: not empty or only spaces.
export function pasteable(text: string | null | undefined): text is string {
  return typeof text === "string" && text.trim() !== "";
}

// pasteStats counts the lines and characters of text, a line break at the
// end not starting another line.
export function pasteStats(text: string): {lines: number; chars: number} {
  const chars = [...text].length;
  if (!text) return {lines: 0, chars};
  return {lines: withoutFinalBreak(text).split(LINE_BREAK).length, chars};
}

const LINE_BREAK = /\r\n|\r|\n/;

function withoutFinalBreak(text: string): string {
  return text.replace(/(\r\n|\r|\n)$/, "");
}

// pasteInput is what sending text sends: the text, for the terminal's
// paste (bracketed when the program asks), then Enter if enter. With
// Enter, a line break the text ends with is dropped, or a shell taking the
// paste as typed would run it and then get an empty line.
export function pasteInput(text: string, enter: boolean): {text: string; enter: string} {
  if (!enter) return {text, enter: ""};
  return {text: withoutFinalBreak(text), enter: "\r"};
}
