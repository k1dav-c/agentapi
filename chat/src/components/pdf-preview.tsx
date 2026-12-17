"use client";

import {memo, useCallback, useEffect, useLayoutEffect, useRef, useState} from "react";
import {FileLock, Minus, MoveHorizontal, Plus, TriangleAlert} from "lucide-react";
import type {PDFDocumentProxy} from "pdfjs-dist";
import {Button} from "./ui/button";
import {useChatActions} from "./chat-provider";
import {LoadError, Loading, Notice} from "./file-viewer-status";
import {canvasRatio, currentPage, fitWidthScale, loadPDFJS, PDF_DOCUMENT_OPTIONS, zoomedScale, type PDFZoom} from "@/lib/pdf";

type Size = {width: number; height: number};

type Loaded =
  | {state: "loading"}
  | {state: "error"; error: unknown; password?: boolean}
  | {state: "ready"; doc: PDFDocumentProxy; first: Size};

// A PDF file's pages, drawn with pdf.js (loaded when the first PDF opens)
// from GET /files/pdf: as wide as the panel at first, zoomed with the
// toolbar's buttons, each page drawn as it comes near the view, with a
// text layer to select and copy its text. version reads the file again.
export function PDFPreview({path, version}: {path: string; version: number}) {
  const {getFilePDF} = useChatActions();
  const [loaded, setLoaded] = useState<Loaded>({state: "loading"});
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let active = true;
    let doc: PDFDocumentProxy | null = null;
    let destroy: (() => Promise<void>) | null = null;
    setLoaded({state: "loading"});
    (async () => {
      const [pdfjs, data] = await Promise.all([loadPDFJS(), getFilePDF(path)]);
      if (!active) return;
      const task = pdfjs.getDocument({data, ...PDF_DOCUMENT_OPTIONS});
      destroy = () => task.destroy();
      try {
        doc = await task.promise;
      } catch (error) {
        if (active) setLoaded({state: "error", error, password: error instanceof pdfjs.PasswordException});
        return;
      }
      const page = await doc.getPage(1);
      const {width, height} = page.getViewport({scale: 1});
      if (active) setLoaded({state: "ready", doc, first: {width, height}});
    })().catch((error: unknown) => {
      if (active) setLoaded({state: "error", error});
    });
    return () => {
      active = false;
      void destroy?.();
    };
  }, [getFilePDF, path, version, attempt]);

  if (loaded.state === "loading") return <Loading>Loading the PDF…</Loading>;
  if (loaded.state === "error") {
    if (loaded.password) return <Notice icon={FileLock} title="The PDF is password-protected" text="It can't be shown here." />;
    if (loaded.error instanceof Error && loaded.error.name === "InvalidPDFException") {
      return <Notice alert icon={TriangleAlert} title="Couldn't read the PDF" text="The file may be damaged." detail={loaded.error.message} />;
    }
    return <LoadError error={loaded.error} subject="preview" onRetry={() => setAttempt((n) => n + 1)} />;
  }
  return <PDFPages doc={loaded.doc} first={loaded.first} />;
}

function PDFPages({doc, first}: {doc: PDFDocumentProxy; first: Size}) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  const [zoom, setZoom] = useState<PDFZoom>("fit");
  const [page, setPage] = useState(1);
  const pageRefs = useRef<(HTMLDivElement | null)[]>([]);
  const count = doc.numPages;

  useLayoutEffect(() => {
    const element = scrollRef.current;
    if (!element) return;
    setWidth(element.clientWidth);
    const observer = new ResizeObserver(() => setWidth(element.clientWidth));
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  const scale = zoom === "fit" ? fitWidthScale(width, first.width) : zoom;

  // The page under the middle of the view, as the toolbar says.
  const onScroll = useCallback(() => {
    const element = scrollRef.current;
    if (!element) return;
    const tops = pageRefs.current.map((page) => page?.offsetTop ?? 0);
    setPage(currentPage(tops, element.scrollTop, element.clientHeight));
  }, []);

  // Keeps the same place in view when the zoom changes.
  const zoomTo = (next: PDFZoom) => {
    const element = scrollRef.current;
    const ratio = element && element.scrollHeight > 0 ? element.scrollTop / element.scrollHeight : 0;
    setZoom(next);
    requestAnimationFrame(() => {
      if (element) element.scrollTop = ratio * element.scrollHeight;
    });
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex shrink-0 items-center gap-1 border-b px-3 py-1 text-xs text-muted-foreground sm:px-4">
        <span className="tabular-nums" aria-live="polite">
          Page {page} of {count}
        </span>
        <span className="ml-auto flex items-center gap-0.5">
          <Button type="button" size="icon" variant="ghost" className="size-9 sm:size-7" aria-label="Zoom out" title="Zoom out" onClick={() => zoomTo(zoomedScale(scale, false))}>
            <Minus className="size-4" />
          </Button>
          <span className="w-12 text-center tabular-nums">{Math.round(scale * 100)}%</span>
          <Button type="button" size="icon" variant="ghost" className="size-9 sm:size-7" aria-label="Zoom in" title="Zoom in" onClick={() => zoomTo(zoomedScale(scale, true))}>
            <Plus className="size-4" />
          </Button>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="size-9 sm:size-7"
            aria-label="Fit the width"
            title="Fit the width"
            aria-pressed={zoom === "fit"}
            onClick={() => zoomTo("fit")}
          >
            <MoveHorizontal className="size-4" />
          </Button>
        </span>
      </div>
      <div
        ref={scrollRef}
        onScroll={onScroll}
        tabIndex={0}
        role="document"
        aria-label={`PDF, ${count} ${count === 1 ? "page" : "pages"}`}
        className="min-h-0 flex-1 overflow-auto overscroll-contain bg-muted/40 pb-[env(safe-area-inset-bottom)] outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
      >
        {width > 0 && (
          <div className="flex min-w-max flex-col items-center gap-3 p-4">
            {Array.from({length: count}, (_, index) => (
              <PDFPage
                key={index}
                ref={(element) => {
                  pageRefs.current[index] = element;
                }}
                doc={doc}
                number={index + 1}
                scale={scale}
                estimate={first}
                root={scrollRef}
              />
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

// One page: a box of its size, drawn once it comes within a screen of the
// view and dropped again when it leaves, so a long PDF holds a few
// canvases.
const PDFPage = memo(function PDFPage({
  ref,
  doc,
  number,
  scale,
  estimate,
  root,
}: {
  ref: (element: HTMLDivElement | null) => void;
  doc: PDFDocumentProxy;
  number: number;
  scale: number;
  // The page's size until it is read: the first page's.
  estimate: Size;
  root: React.RefObject<HTMLDivElement | null>;
}) {
  const boxRef = useRef<HTMLDivElement | null>(null);
  const canvasRef = useRef<HTMLDivElement>(null);
  const textRef = useRef<HTMLDivElement>(null);
  const [near, setNear] = useState(false);
  const [size, setSize] = useState(estimate);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    const box = boxRef.current;
    if (!box) return;
    const observer = new IntersectionObserver(([entry]) => setNear(entry.isIntersecting), {root: root.current, rootMargin: "100% 0px"});
    observer.observe(box);
    return () => observer.disconnect();
  }, [root]);

  useEffect(() => {
    const holder = canvasRef.current;
    const text = textRef.current;
    if (!near || !holder || !text) {
      holder?.replaceChildren();
      text?.replaceChildren();
      return;
    }
    let active = true;
    let cancel: (() => void) | null = null;
    (async () => {
      const [pdfjs, page] = await Promise.all([loadPDFJS(), doc.getPage(number)]);
      if (!active) return;
      const viewport = page.getViewport({scale});
      setSize({width: viewport.width / scale, height: viewport.height / scale});
      const ratio = canvasRatio(viewport.width, viewport.height, window.devicePixelRatio);
      const canvas = document.createElement("canvas");
      canvas.width = Math.floor(viewport.width * ratio);
      canvas.height = Math.floor(viewport.height * ratio);
      canvas.style.width = `${viewport.width}px`;
      canvas.style.height = `${viewport.height}px`;
      canvas.setAttribute("aria-hidden", "true");
      const render = page.render({canvas, viewport, transform: ratio === 1 ? undefined : [ratio, 0, 0, ratio, 0, 0]});
      cancel = () => render.cancel();
      await render.promise;
      if (!active) return;
      holder.replaceChildren(canvas);
      text.replaceChildren();
      const layer = new pdfjs.TextLayer({textContentSource: page.streamTextContent(), container: text, viewport});
      cancel = () => layer.cancel();
      await layer.render();
    })().catch((error: unknown) => {
      if (active && !(error instanceof Error && error.name === "RenderingCancelledException") && !(error instanceof Error && error.name === "AbortException")) {
        setFailed(true);
      }
    });
    return () => {
      active = false;
      cancel?.();
    };
  }, [doc, near, number, scale]);

  return (
    <div
      ref={(element) => {
        boxRef.current = element;
        ref(element);
      }}
      data-pdf-page={number}
      aria-label={`Page ${number}`}
      role="group"
      className="relative shrink-0 bg-white shadow-sm ring-1 ring-black/10"
      style={{width: size.width * scale, height: size.height * scale}}
    >
      <div ref={canvasRef} className="absolute inset-0" />
      <div ref={textRef} className="pdf-text-layer textLayer" style={{"--total-scale-factor": scale} as React.CSSProperties} />
      {failed && <p className="absolute inset-x-0 top-1/2 text-center text-xs text-status-error">Couldn&apos;t draw page {number}</p>}
    </div>
  );
});
