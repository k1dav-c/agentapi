import {afterEach, describe, expect, test} from "bun:test";
import {withDOM} from "@/test/dom";
import {mount} from "@/test/render";
import {MarkdownDocument, ProcessedMessage} from "@/components/processed-message";
import {copyMarkdown, markdownForSelection} from "./source-copy";
import {loadCodeHighlighter} from "./lazy-highlight";
import {settle} from "@/test/render";

withDOM();

let view: Awaited<ReturnType<typeof mount>> | undefined;
afterEach(async () => {
  await view?.unmount();
  view = undefined;
});

async function message(content: string) {
  view = await mount(<ProcessedMessage messageContent={content} isUser={false} renderMode="markdown" />);
  return view.container.firstElementChild as HTMLElement;
}

async function document_(content: string) {
  view = await mount(<MarkdownDocument content={content} imageURL={() => undefined} openLink={() => false} />);
  return view.container.firstElementChild as HTMLElement;
}

// The text node holding text, and where text starts in it.
function find(root: Element, text: string): {node: Text; offset: number} {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const offset = (node as Text).data.indexOf(text);
    if (offset !== -1) return {node: node as Text, offset};
  }
  throw new Error(`no text ${JSON.stringify(text)}`);
}

// select selects from the start of from to the end of to.
function select(root: Element, from: string, to: string): Range {
  const a = find(root, from);
  const b = find(root, to);
  const range = document.createRange();
  range.setStart(a.node, a.offset);
  range.setEnd(b.node, b.offset + to.length);
  return range;
}

function selectAll(root: Element): Range {
  const range = document.createRange();
  range.selectNodeContents(root);
  return range;
}

const nested = ["Steps:", "", "- First", "  - Nested one", "  - Nested **two**", "- Second", "", "Done."].join("\n");

describe("markdownForSelection", () => {
  test("a whole message is its source", async () => {
    const root = await message(nested);
    expect(markdownForSelection(root, selectAll(root), nested)).toBe(nested);
  });

  test("list items keep their markers and indentation", async () => {
    const root = await message(nested);
    expect(markdownForSelection(root, select(root, "First", "Second"), nested)).toBe(
      ["- First", "  - Nested one", "  - Nested **two**", "- Second"].join("\n"),
    );
  });

  test("items from a nested list start at the margin", async () => {
    const root = await message(nested);
    expect(markdownForSelection(root, select(root, "Nested one", "two"), nested)).toBe(
      ["- Nested one", "- Nested **two**"].join("\n"),
    );
  });

  test("deep nesting keeps each level, and items without their parents move out", async () => {
    const source = ["- L1", "  - L2", "    - L3", "      - L4 **deep**", "    - L3b", "- L1b"].join("\n");
    const root = await message(source);
    expect(markdownForSelection(root, select(root, "L2", "L3b"), source)).toBe(["- L2", "  - L3", "    - L4 **deep**", "  - L3b"].join("\n"));
    // From deep to shallow: six spaces at the margin would be code.
    expect(markdownForSelection(root, select(root, "L4", "L1b"), source)).toBe(["- L4 **deep**", "- L3b", "- L1b"].join("\n"));
    // A first line from its middle moves the lines under it as its item.
    expect(markdownForSelection(root, select(root, "eep", "L1b"), source)).toBe(["**deep**", "- L3b", "- L1b"].join("\n"));
  });

  test("ordered lists, paragraphs and code inside nested items", async () => {
    const source = ["1. One", "   - a", "", "     Para", "", "     ```text", "     hello", "     ```", "", "     1. a.i", "   - b", "2. Two"].join("\n");
    const root = await document_(source);
    expect(markdownForSelection(root, select(root, "a", "b"), source)).toBe(
      ["- a", "", "  Para", "", "  ```text", "  hello", "  ```", "", "  1. a.i", "- b"].join("\n"),
    );
    expect(markdownForSelection(root, select(root, "a.i", "Two"), source)).toBe(["1. a.i", "- b", "2. Two"].join("\n"));
  });

  test("a nested list in a quote keeps its markers", async () => {
    const source = ["> - q1", ">   - q2", ">     - q3", "> - q4"].join("\n");
    const root = await message(source);
    expect(markdownForSelection(root, select(root, "q2", "q3"), source)).toBe("> - q2\n>   - q3");
    expect(markdownForSelection(root, select(root, "q3", "q4"), source)).toBe("> - q3\n> - q4");
  });

  test("an end inside emphasis or a link takes all of it", async () => {
    const source = "Read **the guide** at [the docs](https://example.com/docs) today.";
    const root = await message(source);
    expect(markdownForSelection(root, select(root, "Read", "gui"), source)).toBe("Read **the guide**");
    expect(markdownForSelection(root, select(root, "uide", "the do"), source)).toBe("**the guide** at [the docs](https://example.com/docs)");
  });

  test("text inside one paragraph stays as it is", async () => {
    const source = "Plain words here, and `code` too.";
    const root = await message(source);
    expect(markdownForSelection(root, select(root, "words", "here"), source)).toBe("words here");
    expect(markdownForSelection(root, select(root, "and", "too."), source)).toBe("and `code` too.");
  });

  test("a code block keeps its fences, and inside it is the code", async () => {
    const source = ["Run:", "", "```bash", "make build", "  ./out/agentapi", "```", "", "Then stop."].join("\n");
    const root = await message(source);
    expect(markdownForSelection(root, select(root, "Run:", "Then"), source)).toBe(
      ["Run:", "", "```bash", "make build", "  ./out/agentapi", "```", "", "Then"].join("\n"),
    );
    expect(markdownForSelection(root, select(root, "build", "./out"), source)).toBe("build\n  ./out");
    // Leaving the block from inside it takes the whole block.
    expect(markdownForSelection(root, select(root, "./out", "stop."), source)).toBe(
      ["```bash", "make build", "  ./out/agentapi", "```", "", "Then stop."].join("\n"),
    );
  });

  test("a highlighted code block copies as it did plain", async () => {
    await loadCodeHighlighter();
    const source = ["Go:", "", "```go", "func main() {", '  fmt.Println("hi")', "}", "```", "", "Done."].join("\n");
    const root = await message(source);
    await settle();
    const code = root.querySelector("pre code")!;
    // The spans carry no mark; the code element keeps its own.
    expect(code.querySelector(".hljs-string")).not.toBeNull();
    expect(code.getAttribute("data-md")).toMatch(/^\d+:\d+$/);
    expect(markdownForSelection(root, select(root, "main", "hi"), source)).toBe('main() {\n  fmt.Println("hi');
    expect(markdownForSelection(root, select(root, "Go:", "Done."), source)).toBe(source);
    expect(markdownForSelection(root, select(root, "Println", "Done."), source)).toBe(source.slice(source.indexOf("```go")));
  });

  test("headings, quotes, tables and task lists in a document", async () => {
    const source = [
      "# Title",
      "",
      "> Quoted *line*",
      "",
      "| Name | Status |",
      "| --- | --- |",
      "| Build | Passed |",
      "",
      "- [x] Done",
      "- [ ] Todo",
    ].join("\n");
    const root = await document_(source);
    expect(markdownForSelection(root, selectAll(root), source)).toBe(source);
    expect(markdownForSelection(root, select(root, "Title", "Quoted"), source)).toBe("# Title\n\n> Quoted");
    expect(markdownForSelection(root, select(root, "Passed", "Done"), source)).toBe(
      ["| Name | Status |", "| --- | --- |", "| Build | Passed |", "", "- [x] Done"].join("\n"),
    );
    expect(markdownForSelection(root, select(root, "Done", "Todo"), source)).toBe("- [x] Done\n- [ ] Todo");
  });

  test("escapes lose their backslashes, except in code", async () => {
    const source = ["Use 1\\. not \\*this\\* in `a\\_b` and file\\_name.", "", "```", "x = \\*y", "```", "", "Next \\#1."].join("\n");
    const root = await message(source);
    expect(markdownForSelection(root, select(root, "Use", "Next"), source)).toBe(
      ["Use 1. not *this* in `a\\_b` and file_name.", "", "```", "x = \\*y", "```", "", "Next"].join("\n"),
    );
    // Inside the code block the selection is the code.
    expect(markdownForSelection(root, select(root, "x = ", "y"), source)).toBe("x = \\*y");
    expect(markdownForSelection(root, select(root, "Next", "#1."), source)).toBe("Next #1.");
  });

  test("a selection reaching outside the Markdown is left to the browser", async () => {
    const root = await message("Some text.");
    const outside = document.createElement("p");
    outside.textContent = "Elsewhere";
    document.body.append(outside);
    const range = document.createRange();
    range.setStart(find(root, "Some").node, 0);
    range.setEnd(outside.firstChild!, 4);
    expect(markdownForSelection(root, range, "Some text.")).toBeNull();
    outside.remove();
  });
});

describe("copyMarkdown", () => {
  test("puts the source as text and the selection as HTML", async () => {
    const root = await message(nested);
    const selection = window.getSelection()!;
    selection.removeAllRanges();
    selection.addRange(select(root, "First", "Second"));
    const data = new Map<string, string>();
    let prevented = false;
    const handled = copyMarkdown(
      {
        currentTarget: root,
        clipboardData: {setData: (type: string, value: string) => void data.set(type, value)} as DataTransfer,
        preventDefault: () => {
          prevented = true;
        },
      },
      nested,
    );
    expect(handled).toBe(true);
    expect(prevented).toBe(true);
    expect(data.get("text/plain")).toStartWith("- First\n  - Nested one");
    expect(data.get("text/html")).toContain("<li");
    selection.removeAllRanges();
  });
});
