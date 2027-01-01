// The file viewer's PDF preview: pdf.js, loaded only when a PDF opens, and
// the zoom and canvas sizes of its pages.

import type * as PDFJS from "pdfjs-dist";
import {loadPart} from "./load-part";

export type PDFJSModule = typeof PDFJS;

let loading: Promise<PDFJSModule> | null = null;

// loadPDFJS imports pdf.js once, with its worker. The bundler emits the
// worker as an asset of its own under the chat's base path (the server
// fills in the base path in every file), so it loads from the chat's
// origin, as the chat's Content-Security-Policy (worker-src 'self')
// allows.
export function loadPDFJS(): Promise<PDFJSModule> {
  loading ??= loadPart(() => import("pdfjs-dist")).then(
    (pdfjs) => {
      if (!pdfjs.GlobalWorkerOptions.workerPort) {
        pdfjs.GlobalWorkerOptions.workerPort = new Worker(new URL("pdfjs-dist/build/pdf.worker.min.mjs", import.meta.url), {type: "module"});
      }
      return pdfjs;
    },
    (error: unknown) => {
      // A failed chunk load (a dropped connection) can be tried again.
      loading = null;
      throw error;
    },
  );
  return loading;
}

// What getDocument is given besides the file's bytes: no WebAssembly (the
// chat's policy has no 'wasm-unsafe-eval'; pdf.js decodes in JavaScript
// then) and no rendering in a worker of its own.
export const PDF_DOCUMENT_OPTIONS = {useWasm: false, disableWorkerRendering: true} as const;

// Zoom is a factor of the page's size in CSS pixels (72 per inch at 1), or
// fit: as wide as the panel.
export type PDFZoom = number | "fit";

export const MIN_PDF_SCALE = 0.25;
export const MAX_PDF_SCALE = 5;
const ZOOM_FACTOR = 1.25;

export function clampScale(scale: number): number {
  return Math.min(MAX_PDF_SCALE, Math.max(MIN_PDF_SCALE, scale));
}

// fitWidthScale is the scale at which a page pageWidth wide (at scale 1)
// fills width, less the padding around the pages.
export function fitWidthScale(width: number, pageWidth: number, padding = 32): number {
  if (!(width > 0) || !(pageWidth > 0)) return 1;
  return clampScale((width - padding) / pageWidth);
}

// zoomedScale is the scale one step in from scale (in: true) or out.
export function zoomedScale(scale: number, zoomIn: boolean): number {
  return clampScale(zoomIn ? scale * ZOOM_FACTOR : scale / ZOOM_FACTOR);
}

// The most pixels a page's canvas has: past that, phones fail to allocate
// it (iOS's limit is 16.7 million).
export const MAX_CANVAS_PIXELS = 16_000_000;

// canvasRatio is how many device pixels a page's canvas has per CSS pixel:
// the screen's, unless the canvas would grow past MAX_CANVAS_PIXELS.
export function canvasRatio(cssWidth: number, cssHeight: number, devicePixelRatio: number): number {
  const ratio = devicePixelRatio > 0 ? devicePixelRatio : 1;
  const area = cssWidth * cssHeight;
  if (!(area > 0)) return ratio;
  return Math.min(ratio, Math.sqrt(MAX_CANVAS_PIXELS / area));
}

// currentPage is the page (1-based) that holds the middle of the view:
// tops are the pages' offsets from the top of the scrolled content, in
// order.
export function currentPage(tops: number[], scrollTop: number, viewHeight: number): number {
  const middle = scrollTop + viewHeight / 2;
  let page = 1;
  for (let index = 0; index < tops.length; index++) {
    if (tops[index] <= middle) page = index + 1;
    else break;
  }
  return page;
}
