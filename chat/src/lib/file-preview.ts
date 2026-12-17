import {fileURLRef} from "./file-refs";

// What the file viewer can preview: an HTML page (rendered in a sandboxed
// iframe), a Markdown document, a Mermaid diagram, an image, or a PDF
// (its pages, drawn with pdf.js).
export type PreviewKind = "html" | "markdown" | "mermaid" | "image" | "pdf";

const previewKinds: Record<string, PreviewKind> = {
  html: "html",
  htm: "html",
  md: "markdown",
  markdown: "markdown",
  mdown: "markdown",
  mkd: "markdown",
  mkdn: "markdown",
  mmd: "mermaid",
  mermaid: "mermaid",
  png: "image",
  jpg: "image",
  jpeg: "image",
  gif: "image",
  webp: "image",
  bmp: "image",
  ico: "image",
  svg: "image",
  pdf: "pdf",
};

// The preview the file at path has, by its extension.
export function previewKind(path: string): PreviewKind | undefined {
  const extension = path.toLowerCase().match(/\.([a-z0-9]+)$/)?.[1];
  return extension ? previewKinds[extension] : undefined;
}

// Whether ref is a path to a file, rather than a URL with a scheme
// (https:, mailto:, data:, ...), a protocol-relative URL or a fragment.
export function isRelativeRef(ref: string): boolean {
  return ref !== "" && !ref.startsWith("#") && !ref.startsWith("//") && !/^[a-z][a-z0-9+.-]*:/i.test(ref);
}

// Where a relative link or image in a document points: the file's path
// relative to the agent's working directory, and the line of a GitHub-style
// #L12 fragment. fromPath is the document's own path, relative to the same
// directory; a ref starting with "/" is from that directory, and a file:
// URL names its file by absolute path. Undefined when ref isn't a relative
// path or a file: URL, or leads out of the working directory.
export function resolveRelativeRef(fromPath: string, ref: string): {path: string; line?: number} | undefined {
  // A file: URL on this machine names its file by absolute path.
  if (/^file:/i.test(ref.trim())) return fileURLRef(ref) ?? undefined;
  if (!isRelativeRef(ref.trim())) return undefined;
  const [withoutFragment, fragment = ""] = ref.trim().split("#", 2);
  const target = withoutFragment.split("?", 1)[0];
  if (!target) return undefined;
  const segments = target.startsWith("/") ? [] : fromPath.split("/").slice(0, -1);
  for (const raw of target.split("/")) {
    let segment = raw;
    try {
      segment = decodeURIComponent(raw);
    } catch {
      // Not percent-encoded after all.
    }
    if (segment === "" || segment === ".") continue;
    if (segment === "..") {
      if (segments.length === 0) return undefined;
      segments.pop();
      continue;
    }
    segments.push(segment);
  }
  if (segments.length === 0) return undefined;
  const line = fragment.match(/^L(\d+)/)?.[1];
  return line ? {path: segments.join("/"), line: Number(line)} : {path: segments.join("/")};
}

// The policy an HTML preview runs under: its scripts, styles and assets
// load and run as the page has them, but it can't fetch, connect (XHR,
// WebSocket, EventSource, beacons) or submit a form. It can still load an
// image, a stylesheet or a script from any host, which carries a URL out:
// a page that uses a library from a CDN keeps working. The server sends
// the preview's frame (public/preview-frame.html) with the same policy, as
// a header; this one, in the page, holds under the development server too.
export const PREVIEW_CSP = "default-src * data: blob: 'unsafe-inline' 'unsafe-eval'; connect-src 'none'; form-action 'none'; base-uri 'none'";

// previewFrameURL is the page an HTML preview runs in, below the chat's
// base path.
export function previewFrameURL(basePath: string = process.env.NEXT_PUBLIC_BASE_PATH ?? ""): string {
  return `${basePath}/preview-frame.html`;
}

// previewMessage is the message that hands the preview's frame its page.
export function previewMessage(html: string): {source: "agentapi.preview"; html: string} {
  return {source: "agentapi.preview", html: withPreviewCSP(html)};
}

// withPreviewCSP puts PREVIEW_CSP first in html, before anything the page
// runs: after its doctype, so the page keeps its mode. The parser opens the
// head for it; the page's own <html> and <head> tags join those.
export function withPreviewCSP(html: string): string {
  const meta = `<meta http-equiv="Content-Security-Policy" content="${PREVIEW_CSP}">`;
  const doctype = html.match(/^\uFEFF?\s*<!doctype[^>]*>/i)?.[0] ?? "";
  return doctype + meta + html.slice(doctype.length);
}
