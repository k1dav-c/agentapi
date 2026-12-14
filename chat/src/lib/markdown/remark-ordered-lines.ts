// Numbered lines inside a paragraph start a list, in the chat's messages.
//
// CommonMark lets only a list that begins at 1 interrupt a paragraph, so
//
//   Still to check:
//   3. The smoke test
//   4. A real LINE account
//
// is one paragraph that reads "Still to check: 3. The smoke test 4. ...".
// Agents write lists like that, carrying on the numbers of an earlier one,
// and meant a list. remarkOrderedLines, a transform of the mdast tree
// remark parsed, splits such a paragraph: the lines before the first
// numbered one stay a paragraph, and the numbered lines become a tight
// ordered list that begins at the first one's number, each item holding
// the lines up to the next. Documents (MarkdownDocument) keep CommonMark.

type Point = {line: number; column: number; offset?: number};
type Position = {start: Point; end: Point};

// The part of an mdast node the plugin reads and writes.
export type OrderedLinesNode = {
  type: string;
  value?: string;
  children?: OrderedLinesNode[];
  position?: Position;
  ordered?: boolean;
  start?: number | null;
  spread?: boolean;
  checked?: boolean | null;
};

// A list item's marker at the start of a line: up to 9 digits, "." or ")",
// then a space. The item's text follows, in this text or the next node
// ("3. **Smoke test**").
const MARKER = /^[ \t]{0,3}(\d{1,9})[.)][ \t]+/;

// Nodes whose content isn't Markdown text.
const OPAQUE = new Set(["code", "inlineCode", "html", "math", "inlineMath"]);

// A line of a paragraph: its inline nodes, where it starts in the source
// (when known), and the hard break before it (nothing for a plain line
// break).
type Line = {nodes: OrderedLinesNode[]; start?: number; hardBreak?: OrderedLinesNode};

export function remarkOrderedLines() {
  return (tree: OrderedLinesNode, file?: {value?: unknown}) => {
    const source = typeof file?.value === "string" ? file.value : "";
    const at = pointsOf(source);
    const visit = (node: OrderedLinesNode) => {
      if (!node.children || OPAQUE.has(node.type) || node.type === "paragraph") return;
      node.children = node.children.flatMap((child) => {
        if (child.type === "paragraph") return split(child, source, at);
        visit(child);
        return [child];
      });
    };
    visit(tree);
  };
}

// split returns paragraph as it is, or as the paragraph before its first
// numbered line and the list of those lines.
function split(paragraph: OrderedLinesNode, source: string, at: (offset: number) => Point): OrderedLinesNode[] {
  const lines = linesOf(paragraph, source);
  const items: {index: number; number: number; marker: number}[] = [];
  lines.forEach((line, index) => {
    const first = line.nodes[0];
    if (index === 0 || first?.type !== "text") return;
    const value = first.value ?? "";
    const match = MARKER.exec(value);
    if (match && (value.length > match[0].length || line.nodes.length > 1)) items.push({index, number: Number(match[1]), marker: match[0].length});
  });
  if (items.length === 0) return [paragraph];

  const end = paragraph.position?.end.offset;
  const position = (start?: number, stop?: number): Position | undefined =>
    start !== undefined && stop !== undefined ? {start: at(start), end: at(stop)} : undefined;
  // Where the line before line ends: before the line break.
  const endBefore = (index: number) => {
    const start = lines[index].start;
    return start === undefined ? undefined : start - 1;
  };

  const head: OrderedLinesNode = {
    type: "paragraph",
    children: join(lines.slice(0, items[0].index)),
    position: position(paragraph.position?.start.offset, endBefore(items[0].index)),
  };
  const listItems = items.map((item, n) => {
    const next = items[n + 1];
    const itemLines = lines.slice(item.index, next ? next.index : lines.length);
    const [first, ...rest] = itemLines[0].nodes;
    const text = (first.value ?? "").slice(item.marker);
    const lineStart = itemLines[0].start;
    const contentStart = lineStart === undefined ? undefined : lineStart + item.marker;
    const stop = next ? endBefore(next.index) : end;
    const firstNodes = text
      ? [{...first, value: text, position: position(contentStart, first.position?.end.offset)}, ...rest]
      : rest;
    const content: OrderedLinesNode = {
      type: "paragraph",
      children: join([{...itemLines[0], nodes: firstNodes}, ...itemLines.slice(1)]),
      position: position(contentStart, stop),
    };
    return {type: "listItem", spread: false, checked: null, children: [content], position: position(lineStart, stop)};
  });
  const list: OrderedLinesNode = {
    type: "list",
    ordered: true,
    start: items[0].number,
    spread: false,
    children: listItems,
    position: position(lines[items[0].index].start, end),
  };
  return [head, list];
}

// linesOf splits paragraph's inline nodes at its line breaks: the "\n" in
// its text and its hard breaks. A line break inside emphasis or a link
// stays in its line, as a marker can't follow it.
function linesOf(paragraph: OrderedLinesNode, source: string): Line[] {
  const lines: Line[] = [{nodes: [], start: paragraph.position?.start.offset}];
  const current = () => lines[lines.length - 1];
  for (const node of paragraph.children ?? []) {
    if (node.type === "break") {
      lines.push({nodes: [], start: node.position?.end.offset, hardBreak: node});
      continue;
    }
    if (node.type !== "text" || !node.value?.includes("\n")) {
      current().nodes.push(node);
      continue;
    }
    // The text's line breaks in the source, to place each line: escapes
    // and entities change the text's length, never its line breaks.
    const breaks = sourceBreaks(node, source);
    node.value.split("\n").forEach((piece, index) => {
      if (index > 0) {
        const at = breaks[index - 1];
        lines.push({nodes: [], start: at === undefined ? undefined : at + 1});
      }
      if (piece) current().nodes.push({type: "text", value: piece});
    });
  }
  return lines;
}

// sourceBreaks returns the offsets of the line breaks in node's source.
function sourceBreaks(node: OrderedLinesNode, source: string): number[] {
  const start = node.position?.start.offset;
  const end = node.position?.end.offset;
  if (start === undefined || end === undefined || !source) return [];
  const breaks: number[] = [];
  for (let i = source.indexOf("\n", start); i !== -1 && i < end; i = source.indexOf("\n", i + 1)) breaks.push(i);
  return breaks;
}

// join puts lines back into inline nodes, with their line breaks.
function join(lines: Line[]): OrderedLinesNode[] {
  return lines.flatMap((line, index) => {
    if (index === 0) return line.nodes;
    return [line.hardBreak ?? {type: "text", value: "\n"}, ...line.nodes];
  });
}

// pointsOf returns a function that gives an offset in source its line and
// column, as unist points have them.
function pointsOf(source: string): (offset: number) => Point {
  const starts = [0];
  for (let i = source.indexOf("\n"); i !== -1; i = source.indexOf("\n", i + 1)) starts.push(i + 1);
  return (offset) => {
    let low = 0;
    let high = starts.length - 1;
    while (low < high) {
      const middle = (low + high + 1) >> 1;
      if (starts[middle] <= offset) low = middle;
      else high = middle - 1;
    }
    return {line: low + 1, column: offset - starts[low] + 1, offset};
  };
}
