// Mermaid diagrams in the chat: fenced ```mermaid blocks and .mmd files.

// Zoom of the diagram preview, as a factor.
export const ZOOM_STEP = 0.25;
const MIN_ZOOM = 0.25;
const MAX_ZOOM = 4;

export function clampZoom(zoom: number): number {
  return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, zoom));
}

// isMermaidLanguage reports whether a fenced block's class names Mermaid
// ("language-mermaid", which stays beside "hljs" once the block is
// highlighted).
export function isMermaidLanguage(className: string | undefined): boolean {
  return /(?:^|\s)language-(?:mermaid|mmd)(?:\s|$)/.test(className ?? "");
}

// diagramTitle names a diagram for its preview: the title its front
// matter or a title line gives, else the kind of diagram its first line
// declares.
export function diagramTitle(source: string): string {
  const title = source.match(/^\s*title:?\s+(.+?)\s*$/m)?.[1];
  if (title) return title.replace(/^["']|["']$/g, "");
  const kind = source
    .split("\n")
    .map((line) => line.trim())
    .find((line) => line && line !== "---" && !line.startsWith("%%") && !/^[a-zA-Z]+:/.test(line))
    ?.split(/\s/)[0];
  return kind ? `Mermaid ${kind}` : "Mermaid diagram";
}
