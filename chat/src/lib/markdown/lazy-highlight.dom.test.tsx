import {afterEach, beforeEach, describe, expect, test} from "bun:test";
import {withDOM} from "@/test/dom";
import {act} from "react";
import {mount} from "@/test/render";
import {ProcessedMessage} from "@/components/processed-message";
import {codeLanguage, loadCodeHighlighter, resetCodeHighlighter} from "./lazy-highlight";

withDOM();

describe("codeLanguage", () => {
  test.each<[string | undefined, string | false | undefined]>([
    ["language-go", "go"],
    ["lang-python", "python"],
    ["hljs language-ts", "ts"],
    ["language-", undefined],
    ["", undefined],
    [undefined, undefined],
    ["language-go nohighlight", false],
    ["no-highlight", false],
  ])("%p", (className, language) => {
    expect(codeLanguage(className)).toBe(language);
  });
});

// The browser's triggers, held: the block's observer and the idle
// callback run when a test says.
let observed: Element[] = [];
let intersect: (() => void) | undefined;
let idle: (() => void) | undefined;
const saved = {observer: globalThis.IntersectionObserver, idle: globalThis.requestIdleCallback, cancelIdle: globalThis.cancelIdleCallback};

let view: Awaited<ReturnType<typeof mount>> | undefined;

beforeEach(() => {
  resetCodeHighlighter();
  observed = [];
  intersect = undefined;
  idle = undefined;
  globalThis.IntersectionObserver = class {
    constructor(private callback: IntersectionObserverCallback) {}
    observe(element: Element) {
      observed.push(element);
      intersect = () => this.callback([{isIntersecting: true, target: element} as IntersectionObserverEntry], this as unknown as IntersectionObserver);
    }
    disconnect() {}
  } as unknown as typeof IntersectionObserver;
  globalThis.requestIdleCallback = ((run: () => void) => {
    idle = run;
    return 1;
  }) as typeof requestIdleCallback;
  globalThis.cancelIdleCallback = () => {};
});

afterEach(async () => {
  await view?.unmount();
  view = undefined;
  globalThis.IntersectionObserver = saved.observer;
  globalThis.requestIdleCallback = saved.idle;
  globalThis.cancelIdleCallback = saved.cancelIdle;
});

async function render(content: string) {
  view = await mount(<ProcessedMessage messageContent={content} isUser={false} renderMode="markdown" />);
  return view.container;
}

const GO = "```go\nfunc main() {}\n```";

// loaded waits for the highlighter, and the blocks' repaint.
const loaded = () => act(async () => {
  await loadCodeHighlighter();
});

describe("lazy code highlighting", () => {
  test("a block renders plain, and in color once the highlighter loads", async () => {
    const root = await render(GO);
    const code = root.querySelector("pre code")!;
    // Plain, but already with the classes it keeps.
    expect(code.className).toContain("hljs language-go");
    expect(code.querySelector("span")).toBeNull();
    expect(code.textContent).toBe("func main() {}\n");
    expect(code.getAttribute("data-md")).toMatch(/^\d+:\d+$/);
    expect(observed).toEqual([root.querySelector("pre")!]);

    await act(async () => intersect!());
    await loaded();
    const after = root.querySelector("pre code")!;
    expect(after.querySelector(".hljs-keyword")?.textContent).toBe("func");
    expect(after.textContent).toBe("func main() {}\n");
    expect(after.className).toContain("hljs language-go");
    expect(after.getAttribute("data-md")).toBe(code.getAttribute("data-md"));
  });

  test("an idle browser loads it for blocks off screen", async () => {
    const root = await render(GO);
    expect(root.querySelector("pre code span")).toBeNull();
    await act(async () => idle!());
    await loaded();
    expect(root.querySelector("pre code .hljs-keyword")).not.toBeNull();
  });

  test("once loaded, a new block is highlighted as it first renders", async () => {
    await loadCodeHighlighter();
    const root = await render(GO);
    expect(root.querySelector("pre code .hljs-keyword")).not.toBeNull();
    expect(observed).toEqual([]);
  });

  test("a block without a language stays plain and loads nothing", async () => {
    const root = await render("```\nfunc main() {}\n```");
    const code = root.querySelector("pre code")!;
    expect(code.getAttribute("class") ?? "").not.toContain("hljs");
    expect(observed).toEqual([]);
    expect(idle).toBeUndefined();
  });

  test("a language it doesn't know stays plain", async () => {
    const root = await render("```nosuchlang\nfunc main() {}\n```");
    await loaded();
    const code = root.querySelector("pre code")!;
    expect(code.className).toContain("hljs language-nosuchlang");
    expect(code.querySelector("span")).toBeNull();
  });

  test("a Mermaid block keeps its preview button", async () => {
    const root = await render("```mermaid\ngraph TD; A-->B\n```");
    await loaded();
    // The diagram's button beside the copy button.
    expect(root.querySelectorAll("pre ~ div button").length).toBe(2);
  });
});
