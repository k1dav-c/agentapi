"use client";

// The year in review's dialog, which the Activity card opens: the card for
// a year, read from the hub (GET /api/wrapped) in the browser's time zone,
// scaled to fit, with its PNG to download or copy. It loads with the
// dialog, and the PNG's drawing when first asked for, so neither adds to
// the hub's first load.

import {useEffect, useLayoutEffect, useRef, useState} from "react";
import {Check, Copy, Download, RefreshCw} from "lucide-react";
import {toast} from "sonner";
import {Button} from "@/components/ui/button";
import {Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle} from "@/components/ui/dialog";
import {downloadFile} from "@/lib/download";
import {getErrorMessage} from "@/lib/error-utils";
import {ApiError} from "@/lib/http";
import {browserTimeZone} from "@/lib/hub-activity";
import {fetchWrapped, WRAPPED_COLORS, wrappedFileName, type Wrapped} from "@/lib/hub-wrapped";
import {loadPart} from "@/lib/load-part";
import {cn} from "@/lib/utils";
import {WRAPPED_HEIGHT, WRAPPED_WIDTH, WrappedCard} from "./wrapped-card";
import {useHubFunnel} from "./use-funnel";

// readWrapped reads year in the browser's time zone; a time zone the hub
// doesn't know falls back to UTC, as the Activity card's.
async function readWrapped(root: string, year: number): Promise<Wrapped> {
  const zone = browserTimeZone();
  try {
    return await fetchWrapped(root, year, zone);
  } catch (error) {
    if (!(error instanceof ApiError && error.status === 400) || zone === "UTC") throw error;
    return fetchWrapped(root, year, "UTC");
  }
}

// drawPNG draws the card at twice its size, with the page's fonts in it.
export async function drawPNG(node: HTMLElement): Promise<Blob> {
  const {toBlob} = await loadPart(() => import("html-to-image"));
  const blob = await toBlob(node, {
    pixelRatio: 2,
    backgroundColor: WRAPPED_COLORS.ground,
    // Square corners in the picture: the card's ground fills it.
    style: {borderRadius: "0", transform: "none", margin: "0"},
  });
  if (!blob) throw new Error("The browser couldn't draw the card.");
  return blob;
}

// canCopyImage says whether the browser can put a picture on the
// clipboard.
function canCopyImage(): boolean {
  return typeof window !== "undefined" && typeof window.ClipboardItem === "function" && typeof navigator.clipboard?.write === "function";
}

// A year as read: its figures, or why not.
export type LoadedYear = {wrapped?: Wrapped; error?: string};

// useWrappedYears reads year each time open turns true, then the year
// before, quietly: before is that year's when the hub has work in it.
function useWrappedYears(root: string, year: number, open: boolean): {loaded: LoadedYear; before?: Wrapped} {
  const [loaded, setLoaded] = useState<LoadedYear>({});
  const [before, setBefore] = useState<Wrapped>();
  useEffect(() => {
    if (!open) return;
    let live = true;
    setLoaded((last) => ({wrapped: last.wrapped}));
    void (async () => {
      let wrapped: Wrapped;
      try {
        wrapped = await readWrapped(root, year);
      } catch (error) {
        if (live) setLoaded((last) => ({wrapped: last.wrapped, error: getErrorMessage(error)}));
        return;
      }
      if (!live) return;
      setLoaded({wrapped});
      const earlier = await readWrapped(root, year - 1).catch(() => undefined);
      if (live && earlier && earlier.work_seconds > 0) setBefore(earlier);
    })();
    return () => {
      live = false;
    };
  }, [open, year, root]);
  return {loaded, before};
}

// WrappedDialog shows the year in review of year, and of the year before
// when the hub has work in it.
export function WrappedDialog({root, year, open, onOpenChange}: {root: string; year: number; open: boolean; onOpenChange: (open: boolean) => void}) {
  const {loaded, before} = useWrappedYears(root, year, open);
  // Done once the picture is downloaded or copied.
  const funnel = useHubFunnel("hub_wrapped", open);
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) funnel.closing();
        onOpenChange(next);
      }}
    >
      <DialogContent className="max-h-[94dvh] grid-cols-[minmax(0,1fr)] gap-3 overflow-y-auto p-4 sm:max-w-[464px] sm:p-6">
        <WrappedPanel year={year} loaded={loaded} before={before} onDone={funnel.done} onFailed={funnel.failed} />
      </DialogContent>
    </Dialog>
  );
}

// WrappedPanel is the dialog's content: the title, the switch to the year
// before when there is one, the card, and its picture's buttons.
export function WrappedPanel({
  year,
  loaded: current,
  before,
  onDone,
  onFailed,
}: {
  year: number;
  loaded: LoadedYear;
  before?: Wrapped;
  // onDone and onFailed say the picture was taken, or couldn't be.
  onDone?: () => void;
  onFailed?: (error: unknown) => void;
}) {
  const [shown, setShown] = useState(year);
  const loaded = before && shown === before.year ? {wrapped: before} : current;
  const card = useRef<HTMLDivElement>(null);
  const [busy, setBusy] = useState<"download" | "copy">();
  const [copied, setCopied] = useState(false);
  const host = typeof window === "undefined" ? "" : window.location.hostname;

  const download = async () => {
    if (!card.current || !loaded.wrapped) return;
    setBusy("download");
    try {
      downloadFile(wrappedFileName(loaded.wrapped.year), await drawPNG(card.current), "image/png");
      onDone?.();
    } catch (error) {
      onFailed?.(error);
      toast.error("Couldn't draw the picture", {description: getErrorMessage(error)});
    } finally {
      setBusy(undefined);
    }
  };
  const copy = async () => {
    if (!card.current) return;
    setBusy("copy");
    try {
      // The promise goes in as it is: Safari takes a picture only while the
      // click is still being handled.
      await navigator.clipboard.write([new ClipboardItem({"image/png": drawPNG(card.current)})]);
      setCopied(true);
      onDone?.();
      window.setTimeout(() => setCopied(false), 1600);
    } catch (error) {
      onFailed?.(error);
      toast.error("Couldn't copy the picture", {description: getErrorMessage(error)});
    } finally {
      setBusy(undefined);
    }
  };

  return (
    <>
      <DialogHeader className="pr-6">
        <DialogTitle>Your {loaded.wrapped?.year ?? shown}</DialogTitle>
        <DialogDescription>Every agent and machine this hub watches, in one card.</DialogDescription>
      </DialogHeader>
      {before && (
        <div role="radiogroup" aria-label="Year" className="flex w-fit rounded-lg border bg-muted/40 p-0.5 text-xs">
          {[before.year, year].map((which) => (
            <button
              key={which}
              type="button"
              role="radio"
              aria-checked={shown === which}
              onClick={() => setShown(which)}
              className={cn(
                "rounded-md px-2.5 py-1 font-medium text-muted-foreground outline-none transition-colors hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50",
                shown === which && "bg-background text-foreground shadow-xs",
              )}
            >
              {which}
            </button>
          ))}
        </div>
      )}
      <FitCard>
        {loaded.wrapped ? (
          <WrappedCard ref={card} wrapped={loaded.wrapped} host={host} />
        ) : (
          <div
            className="flex items-center justify-center rounded-[28px] font-mono text-xs text-white/60"
            style={{width: WRAPPED_WIDTH, height: WRAPPED_HEIGHT, backgroundColor: WRAPPED_COLORS.ground}}
          >
            {loaded.error ? "" : "Adding up the year…"}
          </div>
        )}
      </FitCard>
      {loaded.error && (
        <p role="alert" className="text-sm text-destructive">
          Couldn&apos;t read the year: {loaded.error}
        </p>
      )}
      <div className="flex flex-wrap justify-end gap-2">
        {canCopyImage() && (
          <Button variant="outline" onClick={() => void copy()} disabled={!loaded.wrapped || !!busy}>
            {copied ? <Check /> : busy === "copy" ? <RefreshCw className="animate-spin" /> : <Copy />} {copied ? "Copied" : "Copy image"}
          </Button>
        )}
        <Button onClick={() => void download()} disabled={!loaded.wrapped || !!busy}>
          {busy === "download" ? <RefreshCw className="animate-spin" /> : <Download />} Download PNG
        </Button>
      </div>
    </>
  );
}

// FitCard scales the card down to the dialog's width, keeping its own size
// (and so its PNG's) as it is; offsetHeight is the card's, unscaled.
function FitCard({children}: {children: React.ReactNode}) {
  const box = useRef<HTMLDivElement>(null);
  const inner = useRef<HTMLDivElement>(null);
  const [fit, setFit] = useState({scale: 1, height: WRAPPED_HEIGHT});
  useLayoutEffect(() => {
    const element = box.current;
    if (!element || !inner.current) return;
    const measure = () => setFit({scale: Math.min(1, element.clientWidth / WRAPPED_WIDTH) || 1, height: inner.current?.offsetHeight || WRAPPED_HEIGHT});
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    observer.observe(inner.current);
    return () => observer.disconnect();
  }, []);
  return (
    <div ref={box} className="w-full" style={{height: fit.height * fit.scale}}>
      <div ref={inner} className="mx-auto origin-top-left" style={{width: WRAPPED_WIDTH, transform: fit.scale < 1 ? `scale(${fit.scale})` : undefined}}>
        {children}
      </div>
    </div>
  );
}
