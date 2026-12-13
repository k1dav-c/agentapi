// The syntax highlighting of a Markdown code block. Loaded on demand
// (lazy-highlight.ts): highlight.js and its grammars are a large part of
// the chat's code, and a page shows its code blocks plain until they come.

import {createElement, type ReactNode} from "react";
import {lowlight} from "../highlight-langs";

interface HastNode {
  type: string;
  value?: string;
  tagName?: string;
  properties?: {className?: unknown};
  children?: HastNode[];
}

// lowlight's tree holds only text and spans with classes.
function toReact(nodes: HastNode[]): ReactNode[] {
  return nodes.map((node, index) => {
    if (node.type === "text") return node.value ?? "";
    if (node.type !== "element") return null;
    const className = Array.isArray(node.properties?.className) ? node.properties.className.join(" ") : undefined;
    return createElement(node.tagName ?? "span", {key: index, className}, ...toReact(node.children ?? []));
  });
}

// highlightBlock returns text highlighted as language, or null for a
// language lowlight doesn't know (the block stays plain, as
// rehype-highlight left it).
export function highlightBlock(language: string, text: string): ReactNode[] | null {
  if (!lowlight.registered(language)) return null;
  try {
    const tree = lowlight.highlight(language, text);
    return tree.children.length > 0 ? toReact(tree.children as HastNode[]) : null;
  } catch {
    return null;
  }
}
