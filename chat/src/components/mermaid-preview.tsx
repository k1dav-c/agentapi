"use client";

import {useEffect, useId, useRef, useState} from "react";
import {useTheme} from "next-themes";
import {Minus, Plus, Workflow} from "lucide-react";
import {loadPart} from "@/lib/load-part";
import {track} from "@/lib/insights";
import {Dialog, DialogContent, DialogDescription, DialogTitle, DialogTrigger} from "./ui/dialog";
import {clampZoom, diagramTitle, ZOOM_STEP} from "@/lib/mermaid";

type Rendered = {source: string; dark: boolean} & ({svg: string} | {error: string});

// Mermaid renders one diagram at a time: it measures text in a node it
// adds to the page, and its configuration is global.
let queue: Promise<unknown> = Promise.resolve();

// renderMermaid draws source as SVG. Mermaid is loaded on the first
// diagram, so the chat doesn't load it until one is opened. strict
// security sanitizes the SVG and turns off click handlers and HTML labels.
function renderMermaid(id: string, source: string, dark: boolean): Promise<string> {
  const run = queue.then(async () => {
    const {default: mermaid} = await loadPart(() => import("mermaid"));
    mermaid.initialize({startOnLoad: false, securityLevel: "strict", suppressErrorRendering: true, theme: dark ? "dark" : "default"});
    const {svg} = await mermaid.render(id, source);
    return svg;
  });
  queue = run.catch(() => undefined);
  return run;
}

// Zoom is a factor of the diagram's own size, or fit: as large as its box
// holds.
type Zoom = number | "fit";

// A Mermaid diagram drawn from its source, or why it can't be. The
// theme follows the chat's.
export function MermaidDiagram({source, zoom = "fit"}: {source: string; zoom?: Zoom}) {
  const {resolvedTheme} = useTheme();
  const dark = resolvedTheme === "dark";
  // Mermaid uses the id for the SVG's element and its styles.
  const id = `mermaid-${useId().replace(/[^a-zA-Z0-9-]/g, "")}`;
  const [rendered, setRendered] = useState<Rendered | null>(null);
  useEffect(() => {
    let current = true;
    renderMermaid(id, source, dark).then(
      (svg) => current && setRendered({source, dark, svg}),
      (error: unknown) => current && setRendered({source, dark, error: error instanceof Error ? error.message : String(error)}),
    );
    return () => {
      current = false;
    };
  }, [id, source, dark]);

  if (!rendered || rendered.source !== source || rendered.dark !== dark) {
    return <p className="p-4 text-sm text-muted-foreground">Drawing the diagram…</p>;
  }
  if ("error" in rendered) {
    return (
      <div className="p-4 text-sm" role="alert">
        <p className="font-medium text-status-error">Couldn&apos;t draw the diagram</p>
        <pre className="mt-2 whitespace-pre-wrap break-words font-mono text-xs text-muted-foreground">{rendered.error}</pre>
      </div>
    );
  }
  // Mermaid gives the SVG its own size as max-width, inline.
  return (
    <div
      className={
        zoom === "fit"
          ? "size-full p-4 [&_svg]:size-full [&_svg]:!max-w-none"
          : "mx-auto w-fit p-4 [&_svg]:h-auto [&_svg]:!max-w-none"
      }
      style={zoom === "fit" ? undefined : {zoom}}
      data-mermaid-diagram=""
      // strict security: Mermaid sanitizes the SVG with DOMPurify.
      dangerouslySetInnerHTML={{__html: rendered.svg}}
    />
  );
}

// The button of a mermaid code block that opens the diagram in a dialog,
// with zoom.
export function MermaidPreviewButton({source, className}: {source: string; className?: string}) {
  const [zoom, setZoom] = useState<Zoom>("fit");
  const panel = useRef<HTMLDivElement>(null);
  const title = diagramTitle(source);
  // The factor fit shows the diagram at, which zooming starts from.
  const factor = () => {
    if (zoom !== "fit") return zoom;
    const svg = panel.current?.querySelector("svg");
    const width = svg?.viewBox.baseVal?.width;
    return svg && width ? svg.getBoundingClientRect().width / width : 1;
  };
  return (
    <Dialog
      onOpenChange={(open) => {
        if (!open) return;
        setZoom("fit");
        track("preview.open", {variant: "mermaid"});
      }}
    >
      <DialogTrigger asChild>
        <button type="button" className={className} aria-label="Preview diagram" title="Preview diagram">
          <Workflow className="size-3.5" />
        </button>
      </DialogTrigger>
      {/* Centered with inset-x-0 and mx-auto, as the image preview is. */}
      <DialogContent className="inset-x-0 mx-auto flex h-[90dvh] w-[min(72rem,calc(100vw-2rem))] max-w-none translate-x-0 flex-col gap-2 p-3 data-[state=closed]:slide-out-to-left-0 data-[state=open]:slide-in-from-left-0 sm:max-w-none">
        <div className="flex items-center gap-2 pr-8">
          <DialogTitle className="min-w-0 flex-1 truncate text-sm font-medium">{title}</DialogTitle>
          <DialogDescription className="sr-only">Mermaid diagram preview</DialogDescription>
          <ZoomControls zoom={zoom} factor={factor} onZoom={setZoom} />
        </div>
        <div ref={panel} className="min-h-0 flex-1 overflow-auto rounded-md border bg-background">
          <MermaidDiagram source={source} zoom={zoom} />
        </div>
      </DialogContent>
    </Dialog>
  );
}

function ZoomControls({zoom, factor, onZoom}: {zoom: Zoom; factor: () => number; onZoom: (zoom: Zoom) => void}) {
  const button = "grid size-7 place-items-center rounded-md border text-muted-foreground transition hover:bg-muted hover:text-foreground disabled:opacity-40";
  // Steps land on multiples of the step, from wherever fit was.
  const step = (direction: 1 | -1) => {
    const current = factor();
    const next = direction > 0 ? Math.floor(current / ZOOM_STEP + 1e-6) + 1 : Math.ceil(current / ZOOM_STEP - 1e-6) - 1;
    onZoom(clampZoom(next * ZOOM_STEP));
  };
  return (
    <div className="flex shrink-0 items-center gap-1">
      <button type="button" className={button} onClick={() => step(-1)} disabled={zoom !== "fit" && zoom <= clampZoom(0)} aria-label="Zoom out">
        <Minus className="size-3.5" />
      </button>
      <button
        type="button"
        className="h-7 min-w-14 rounded-md border px-2 font-mono text-xs tabular-nums text-muted-foreground hover:bg-muted"
        onClick={() => onZoom(zoom === "fit" ? 1 : "fit")}
        aria-label={zoom === "fit" ? "Actual size" : "Fit to window"}
        title={zoom === "fit" ? "Actual size" : "Fit to window"}
      >
        {zoom === "fit" ? "Fit" : `${Math.round(zoom * 100)}%`}
      </button>
      <button type="button" className={button} onClick={() => step(1)} disabled={zoom !== "fit" && zoom >= clampZoom(Infinity)} aria-label="Zoom in">
        <Plus className="size-3.5" />
      </button>
    </div>
  );
}
