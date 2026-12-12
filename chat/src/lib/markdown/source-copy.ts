// Copying from rendered Markdown copies the Markdown. A rehype plugin
// (rehypeSourceRanges) marks each element with where it came from in the
// source (data-md="start:end"); on copy, markdownForSelection maps the
// selection's ends back through those marks and returns that slice of the
// source, so lists keep their markers and indentation, code its fences and
// text its emphasis and links.

// The part of a hast node the plugin reads and writes.
type HastNode = {
  type: string;
  tagName?: string;
  properties?: Record<string, unknown>;
  position?: {start: {offset?: number}; end: {offset?: number}};
  children?: HastNode[];
};

export const SOURCE_ATTRIBUTE = "data-md";

// rehypeSourceRanges is a rehype plugin that sets data-md="start:end" on
// every element whose source offsets are known.
export function rehypeSourceRanges() {
  return (tree: HastNode) => {
    const visit = (node: HastNode) => {
      if (node.type === "element") {
        const start = node.position?.start.offset;
        const end = node.position?.end.offset;
        if (start !== undefined && end !== undefined) {
          node.properties = {...node.properties, dataMd: `${start}:${end}`};
        }
      }
      node.children?.forEach(visit);
    };
    visit(tree);
  };
}

// sourceProps picks the source mark out of a component's props, for a
// component that renders its element itself.
export function sourceProps(props: object): {[SOURCE_ATTRIBUTE]?: string} {
  const value = (props as Record<string, unknown>)[SOURCE_ATTRIBUTE];
  return typeof value === "string" ? {[SOURCE_ATTRIBUTE]: value} : {};
}

type Span = {start: number; end: number};

function spanOf(el: Element): Span | null {
  const match = /^(\d+):(\d+)$/.exec(el.getAttribute(SOURCE_ATTRIBUTE) ?? "");
  return match ? {start: Number(match[1]), end: Number(match[2])} : null;
}

// Controls inside the rendered Markdown (a code block's copy button, a
// table's open button) aren't part of the text, unless they carry a mark
// (a link to a file renders as a button).
function skipped(node: Node): boolean {
  if (node.nodeType !== 1) return false;
  const el = node as Element;
  if (el.hasAttribute(SOURCE_ATTRIBUTE)) return false;
  return el.tagName === "BUTTON" || el.tagName.toLowerCase() === "svg" || el.getAttribute("aria-hidden") === "true";
}

// Inline markup a selection end can't cut into without breaking it, and
// blocks it can't start or end inside without losing their fences.
const WHOLE = new Set(["A", "BUTTON", "STRONG", "EM", "DEL", "CODE", "PRE", "TABLE", "IMG"]);

// A point in the rendered text: a text node and an offset into it.
type Point = {node: Text; offset: number};

function textNodes(root: Node): Text[] {
  const out: Text[] = [];
  const walk = (node: Node) => {
    if (skipped(node)) return;
    if (node.nodeType === 3) out.push(node as Text);
    node.childNodes.forEach(walk);
  };
  walk(root);
  return out;
}

// normalize turns a range end into a point in a text node: forward for a
// start (the first text at or after it), backward for an end (the last
// text before it).
function normalize(root: Element, container: Node, offset: number, forward: boolean, texts: Text[]): Point | null {
  if (container.nodeType === 3 && texts.includes(container as Text)) {
    return {node: container as Text, offset};
  }
  // Where the point sits in document order: before the child at offset, or
  // at the end of the container.
  const marker = container.nodeType === 3 ? container : container.childNodes[offset] ?? null;
  const after = (text: Text) => {
    if (marker === null) return container.contains(text) ? false : (container.compareDocumentPosition(text) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;
    if (marker === text || marker.contains(text)) return true;
    return (marker.compareDocumentPosition(text) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;
  };
  if (forward) {
    const text = texts.find(after);
    return text && root.contains(text) ? {node: text, offset: 0} : null;
  }
  const text = [...texts].reverse().find((t) => !after(t));
  return text ? {node: text, offset: text.data.length} : null;
}

// locate maps a point in the rendered text to an offset in the source.
// Inside the nearest marked element, the text between marked children is
// found in the source between their spans: verbatim if it is there,
// character by character otherwise (escapes and indentation are in the
// source but not in the text).
function locate(point: Point, source: string, root: Element): number | null {
  let el: Element | null = point.node.parentElement;
  while (el && el !== root && !spanOf(el)) el = el.parentElement;
  if (!el) return null;
  const span = spanOf(el) ?? {start: 0, end: source.length};

  // The element's content as runs of text between marked children.
  let cursor = span.start;
  let run = "";
  let runAt = -1; // where the point is in run, once it is
  const runs: {text: string; from: number; to: number; at: number}[] = [];
  let found: number | null = null;
  const flush = (to: number) => {
    if (run) runs.push({text: run, from: cursor, to, at: runAt});
    run = "";
    runAt = -1;
  };
  const walk = (node: Node): boolean => {
    if (skipped(node)) return false;
    if (node.nodeType === 3) {
      if (node === point.node) runAt = run.length + point.offset;
      run += (node as Text).data;
      return false;
    }
    if (node.nodeType !== 1) return false;
    const child = node as Element;
    const childSpan = spanOf(child);
    if (childSpan) {
      if (child.contains(point.node)) {
        flush(childSpan.start);
        found = -1;
        return true;
      }
      flush(childSpan.start);
      cursor = childSpan.end;
      return false;
    }
    for (const n of child.childNodes) if (walk(n)) return true;
    return false;
  };
  for (const n of el.childNodes) if (walk(n)) break;
  if (found === null) flush(span.end);

  const hit = runs.find((r) => r.at >= 0);
  if (!hit) return null;
  return offsetIn(source, hit.from, hit.to, hit.text, hit.at);
}

// offsetIn finds where text[at] is in source[from, to).
function offsetIn(source: string, from: number, to: number, text: string, at: number): number {
  const exact = source.indexOf(text, from);
  if (exact !== -1 && exact + text.length <= to) return exact + at;
  // Match the text in order, skipping what the source has more of.
  let s = from;
  for (let i = 0; i < at && s < to; i++) {
    while (s < to && source[s] !== text[i]) s++;
    if (s < to) s++;
  }
  // The next character of the text, past markup in between.
  if (at < text.length) {
    let t = s;
    while (t < to && source[t] !== text[at]) t++;
    if (t < to) s = t;
  }
  return Math.min(s, to);
}

// The marked elements around a point, innermost first, inside root.
function marked(node: Node, root: Element): {el: Element; span: Span}[] {
  const out: {el: Element; span: Span}[] = [];
  for (let el = node.parentElement; el && el !== root; el = el.parentElement) {
    const span = spanOf(el);
    if (span) out.push({el, span});
  }
  return out;
}

// What a line starts with before its text: indentation, quote markers, a
// list marker, a task box, a heading's hashes, a table's pipe.
const LINE_PREFIX = /^[ \t>]*(?:(?:[-*+]|\d{1,9}[.)])[ \t]+)?(?:\[[ xX]\][ \t]+)?(?:#{1,6}[ \t]+|\|[ \t]*)?$/;

// markdownForSelection returns the Markdown source behind a selection
// inside root, the element the Markdown rendered into, or null when the
// selection reaches outside it or can't be mapped (the browser's own copy
// is used then).
export function markdownForSelection(root: Element, range: Range, source: string): string | null {
  if (range.collapsed || !root.contains(range.commonAncestorContainer)) return null;
  const texts = textNodes(root);
  const startPoint = normalize(root, range.startContainer, range.startOffset, true, texts);
  const endPoint = normalize(root, range.endContainer, range.endOffset, false, texts);
  if (!startPoint || !endPoint) return null;
  let start = locate(startPoint, source, root);
  let end = locate(endPoint, source, root);
  if (start === null || end === null || end <= start) return null;

  // An end inside a link, emphasis, code or a table that the selection
  // leaves takes all of it.
  for (const {el, span} of marked(startPoint.node, root)) {
    if (el.contains(endPoint.node)) break;
    if (WHOLE.has(el.tagName)) start = Math.min(start, span.start);
  }
  for (const {el, span} of marked(endPoint.node, root)) {
    if (el.contains(startPoint.node)) break;
    if (WHOLE.has(el.tagName)) end = Math.max(end, span.end);
  }

  // From the start of its line when only markers come before it.
  const lineStart = source.lastIndexOf("\n", start - 1) + 1;
  const fromLineStart = LINE_PREFIX.test(source.slice(lineStart, start));
  if (fromLineStart) start = lineStart;

  const text = source.slice(start, end).replace(/\s+$/, "");
  if (!text) return null;
  // Inside one piece of code the text is the code, backslashes and all.
  const inCode = marked(startPoint.node, root).some(({el}) => el.tagName === "CODE" && el.contains(endPoint.node));
  if (inCode) return text;
  // A first line taken from its middle is measured as its whole line is.
  const firstLine = fromLineStart ? null : expandTabs(source.slice(lineStart, source.indexOf("\n", lineStart) + 1 || source.length).replace(/\n$/, ""));
  return unescape(reindent(text.split("\n"), firstLine)).join("\n");
}

// The punctuation a backslash escapes in Markdown (CommonMark: any ASCII
// punctuation).
const ESCAPE = /\\([!-/:-@[-`{-~])/g;

// unescape takes the backslashes off escaped punctuation (\* \_ \. \#),
// which read as noise once copied, outside code: fenced blocks and code
// spans keep theirs.
function unescape(lines: string[]): string[] {
  let fence: string | null = null;
  return lines.map((line) => {
    const mark = FENCE.exec(line);
    if (fence !== null) {
      if (mark && mark[1][0] === fence[0] && mark[1].length >= fence.length && !line.trim().slice(mark[1].length).trim()) fence = null;
      return line;
    }
    if (mark) {
      fence = mark[1];
      return line;
    }
    // Between code spans (runs of backticks, closed by a run as long).
    let out = "";
    let i = 0;
    const span = /(`+)[\s\S]*?[^`]\1(?!`)|(`+)\2(?!`)/g;
    for (let m = span.exec(line); m; m = span.exec(line)) {
      out += line.slice(i, m.index).replace(ESCAPE, "$1") + m[0];
      i = m.index + m[0].length;
    }
    return out + line.slice(i).replace(ESCAPE, "$1");
  });
}

const QUOTE = /^ {0,3}> ?/;
const ITEM = /^( *)(?:[-*+]|\d{1,9}[.)])(?: |$)/;
const FENCE = /^ *(`{3,}|~{3,})/;

function expandTabs(line: string): string {
  const lead = /^[ \t]*/.exec(line)![0];
  return lead.includes("\t") ? lead.replace(/\t/g, "    ") + line.slice(lead.length) : line;
}

function leading(line: string): number {
  return /^ */.exec(line)![0].length;
}

// reindent fixes the indentation of copied lines so they parse as the same
// structure: an item whose parents weren't copied moves out to the margin,
// with what is under it (its children, paragraphs and code) moving with
// it. firstLine is the whole source line when the copy starts in its
// middle: it is measured, not changed. A quote's markers are taken off,
// the lines inside reindented, and put back.
function reindent(lines: string[], firstLine: string | null): string[] {
  const measured = (i: number, line: string) => (i === 0 && firstLine !== null ? firstLine : line);
  const quoted = lines.every((line, i) => !line.trim() || QUOTE.test(measured(i, line)));
  if (quoted && lines.some((line) => line.trim())) {
    const inner = reindent(
      lines.map((line, i) => (i === 0 && firstLine !== null ? line : line.replace(QUOTE, ""))),
      firstLine === null ? null : firstLine.replace(QUOTE, ""),
    );
    return inner.map((line, i) => (i === 0 && firstLine !== null ? line : line ? `> ${line}` : ">"));
  }

  const stack: {from: number; to: number}[] = [];
  let base: number | null = null;
  let delta = 0;
  let fence: string | null = null;
  return lines.map((raw, i) => {
    const line = expandTabs(raw);
    const whole = measured(i, line);
    const partial = i === 0 && firstLine !== null;
    const shift = (by: number) => (partial ? raw : line.slice(Math.min(by, leading(line))));
    if (fence !== null) {
      const close = FENCE.exec(line);
      if (close && close[1][0] === fence[0] && close[1].length >= fence.length && !line.trim().slice(close[1].length).trim()) fence = null;
      return shift(delta);
    }
    if (!line.trim()) return "";
    const indent = leading(whole);
    if (ITEM.test(whole)) {
      while (stack.length && stack[stack.length - 1].from > indent) stack.pop();
      const top = stack[stack.length - 1];
      let to = 0;
      if (top?.from === indent) {
        to = top.to;
        stack.pop();
      } else if (top) {
        to = top.to + (indent - top.from);
      }
      stack.push({from: indent, to});
      delta = indent - to;
      return partial ? raw : " ".repeat(to) + line.slice(indent);
    }
    base ??= indent;
    while (stack.length && indent <= stack[stack.length - 1].from) stack.pop();
    const top = stack[stack.length - 1];
    delta = top ? top.from - top.to : base;
    const open = FENCE.exec(line);
    if (open) fence = open[1];
    return shift(delta);
  });
}

// copyMarkdown handles a copy event on rendered Markdown: the clipboard
// gets the source as plain text and the selection's HTML as it would have,
// so a rich editor still pastes it formatted.
export function copyMarkdown(event: ClipboardEvent | {currentTarget: EventTarget | null; clipboardData: DataTransfer | null; preventDefault(): void}, source: string): boolean {
  const root = event.currentTarget as Element | null;
  const selection = typeof window === "undefined" ? null : window.getSelection();
  if (!root || !event.clipboardData || !selection || selection.rangeCount !== 1) return false;
  const range = selection.getRangeAt(0);
  const markdown = markdownForSelection(root, range, source);
  if (markdown === null) return false;
  const holder = document.createElement("div");
  holder.appendChild(range.cloneContents());
  event.clipboardData.setData("text/plain", markdown);
  event.clipboardData.setData("text/html", holder.innerHTML);
  event.preventDefault();
  return true;
}
