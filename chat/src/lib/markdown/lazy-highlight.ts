// Syntax highlighting of Markdown code blocks, loaded when it is first
// needed: a block renders plain, and once a block with a language is on
// screen, or the browser is idle, the highlighter loads
// (code-block-highlight.ts) and every block repaints in color. Only the
// colors change: the highlighted text is the same characters in spans, in
// the same element, which keeps its source mark (data-md) for copying the
// Markdown. Blocks rendered after it loaded are highlighted at once.

import {useEffect, useMemo, useSyncExternalStore, type ReactNode, type RefObject} from "react";
import {loadPart} from "../load-part";

type Highlighter = typeof import("./code-block-highlight");

let highlighter: Highlighter | null = null;
let loading: Promise<Highlighter> | null = null;
const listeners = new Set<() => void>();

// loadCodeHighlighter loads the highlighter once; a failed load (a
// dropped connection) is tried again by the next block that asks.
export function loadCodeHighlighter(): Promise<Highlighter> {
  loading ??= loadPart(() => import("./code-block-highlight")).then(
    (module) => {
      highlighter = module;
      listeners.forEach((listener) => listener());
      return module;
    },
    (error: unknown) => {
      loading = null;
      throw error;
    },
  );
  return loading;
}

// resetCodeHighlighter forgets the loaded highlighter, for tests of the
// load: the test files share their modules.
export function resetCodeHighlighter() {
  highlighter = null;
  loading = null;
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

const current = () => highlighter;
const none = () => null;

// codeLanguage is the language a code block's class names (language-go or
// lang-go), false for no-highlight, undefined for none: as
// rehype-highlight reads it, without detecting a language for a block
// that names none.
export function codeLanguage(className: string | undefined): string | false | undefined {
  let name: string | undefined;
  for (const value of (className ?? "").split(/\s+/)) {
    if (value === "no-highlight" || value === "nohighlight") return false;
    if (!name && value.startsWith("lang-")) name = value.slice(5);
    if (!name && value.startsWith("language-")) name = value.slice(9);
  }
  return name || undefined;
}

// How long an idle browser may wait before it loads the highlighter
// anyway, for blocks off screen.
const IDLE_TIMEOUT_MS = 2000;

function whenIdle(run: () => void): () => void {
  if (typeof window.requestIdleCallback === "function") {
    const id = window.requestIdleCallback(run, {timeout: IDLE_TIMEOUT_MS});
    return () => window.cancelIdleCallback(id);
  }
  const id = window.setTimeout(run, 200);
  return () => window.clearTimeout(id);
}

// useCodeHighlight returns text highlighted as language, or null while
// the highlighter loads (or for no language, or one it doesn't know).
// ref is the block, which starts the load when it comes near the screen.
export function useCodeHighlight(ref: RefObject<Element | null>, language: string | false | undefined, text: string): ReactNode[] | null {
  const loaded = useSyncExternalStore(subscribe, current, none);
  const wanted = typeof language === "string";
  useEffect(() => {
    if (!wanted || loaded) return;
    const load = () => void loadCodeHighlighter().catch(() => {});
    const element = ref.current;
    let observer: IntersectionObserver | undefined;
    if (element && typeof IntersectionObserver === "function") {
      observer = new IntersectionObserver(
        (entries) => {
          if (entries.some((entry) => entry.isIntersecting)) load();
        },
        {rootMargin: "200px"},
      );
      observer.observe(element);
    }
    const cancelIdle = whenIdle(load);
    return () => {
      observer?.disconnect();
      cancelIdle();
    };
  }, [wanted, loaded, ref]);
  // Again only when the text changes (a streaming message's last block).
  return useMemo(() => (wanted && loaded ? loaded.highlightBlock(language, text) : null), [wanted, loaded, language, text]);
}
