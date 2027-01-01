"use client";

// The year in review's dialog, which the Work card opens: a year read from
// the hub (GET /api/wrapped) in the browser's time zone, told a page at a
// time (wrapped-story.tsx), and last its card, with its PNG to download or
// copy. It loads with the dialog, and the PNG's drawing when first asked
// for, so neither adds to the hub's first load.

import {useEffect, useLayoutEffect, useMemo, useRef, useState} from "react";
import {ArrowLeft, ArrowRight, Check, Copy, Download, RefreshCw, RotateCcw} from "lucide-react";
import {toast} from "sonner";
import {Button} from "@/components/ui/button";
import {Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle} from "@/components/ui/dialog";
import {downloadFile} from "@/lib/download";
import {getErrorMessage} from "@/lib/error-utils";
import {ApiError} from "@/lib/http";
import {browserTimeZone} from "@/lib/hub-activity";
import {fetchWrapped, storyPages, wrappedFileName, type Wrapped} from "@/lib/hub-wrapped";
import {loadPart} from "@/lib/load-part";
import {cn} from "@/lib/utils";
import {WRAPPED_HEIGHT, WRAPPED_WIDTH, WrappedCard} from "./wrapped-card";
import {StoryScene} from "./wrapped-story";
import {useHubFunnel} from "./use-funnel";

// readWrapped reads year in the browser's time zone; a time zone the hub
// doesn't know falls back to UTC, as the Work card's.
async function readWrapped(root: string, year: number): Promise<Wrapped> {
  const zone = browserTimeZone();
  try {
    return await fetchWrapped(root, year, zone);
  } catch (error) {
    if (!(error instanceof ApiError && error.status === 400) || zone === "UTC") throw error;
    return fetchWrapped(root, year, "UTC");
  }
}

// The colors the yard's drawing names, which the picture has to carry.
const YARD_COLORS = ["grass", "grass-2", "soil", "soil-2", "leaf", "leaf-2", "on-grass"].map((name) => `--yard-${name}`);

// drawPNG draws the card at twice its size, with the page's fonts in it.
export async function drawPNG(node: HTMLElement): Promise<Blob> {
  const {toBlob} = await loadPart(() => import("html-to-image"));
  // An SVG is copied as it is written, its colors' names with it, and the
  // picture has no stylesheet to look them up in: the card says them itself.
  const computed = getComputedStyle(node);
  for (const name of YARD_COLORS) node.style.setProperty(name, computed.getPropertyValue(name));
  const blob = await toBlob(node, {
    pixelRatio: 2,
    // Square corners in the picture: the card's paper fills it.
    style: {borderRadius: "0", transform: "none", margin: "0"},
  }).finally(() => {
    for (const name of YARD_COLORS) node.style.removeProperty(name);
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

// How far a finger has to move across the story to turn its page.
const SWIPE = 40;

// WrappedPanel is the dialog's content: the title, the switch to the year
// before when there is one, the story's page with the way to the others,
// and on the last, the card, its picture's buttons.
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
  const pages = useMemo(() => (loaded.wrapped ? storyPages(loaded.wrapped) : []), [loaded.wrapped]);
  const [turned, setTurned] = useState(0);
  const last = pages.length - 1;
  const at = Math.max(0, Math.min(turned, last));
  const page = pages[at];
  const turn = (to: number) => setTurned(Math.max(0, Math.min(last, to)));
  // The story's own element takes the arrow keys, and the focus when the
  // button that had it goes.
  const story = useRef<HTMLDivElement>(null);
  const jump = (to: number) => {
    turn(to);
    story.current?.focus({preventScroll: true});
  };
  const touch = useRef<{x: number; y: number}>(undefined);
  const swiped = useRef(false);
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
        <DialogDescription className="sr-only">What every agent this hub watches did in the year, a page at a time.</DialogDescription>
      </DialogHeader>
      {before && (
        <div role="radiogroup" aria-label="Year" className="flex w-fit rounded-lg border bg-muted/40 p-0.5 text-xs">
          {[before.year, year].map((which) => (
            <button
              key={which}
              type="button"
              role="radio"
              aria-checked={shown === which}
              onClick={() => {
                setShown(which);
                setTurned(0);
              }}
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
      <div
        ref={story}
        tabIndex={last > 0 ? 0 : undefined}
        role="group"
        aria-roledescription={last > 0 ? "story" : undefined}
        aria-label={last > 0 ? `Page ${at + 1} of ${pages.length}` : undefined}
        className={cn("mx-auto w-full rounded-[28px] outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50", last > 0 && "touch-pan-y select-none")}
        onKeyDown={(event) => {
          if (event.key === "ArrowRight") turn(at + 1);
          else if (event.key === "ArrowLeft") turn(at - 1);
          else if (event.key === "Home") turn(0);
          else if (event.key === "End") turn(last);
          else return;
          event.preventDefault();
        }}
        onTouchStart={(event) => {
          touch.current = {x: event.touches[0].clientX, y: event.touches[0].clientY};
          swiped.current = false;
        }}
        onTouchEnd={(event) => {
          const from = touch.current;
          const to = event.changedTouches[0];
          touch.current = undefined;
          if (!from || !to) return;
          const x = to.clientX - from.x;
          if (Math.abs(x) < SWIPE || Math.abs(x) < Math.abs(to.clientY - from.y)) return;
          swiped.current = true;
          turn(at + (x < 0 ? 1 : -1));
        }}
        // A click on the left third goes back, elsewhere on; on the card, it
        // is a click on a picture.
        onClick={(event) => {
          if (swiped.current) {
            swiped.current = false;
            return;
          }
          if (at === last) return;
          const box = event.currentTarget.getBoundingClientRect();
          turn(at + (event.clientX - box.left < box.width / 3 ? -1 : 1));
        }}
      >
        <FitCard>
          {loaded.wrapped && page ? (
            <div className="relative" aria-live="polite">
              {page === "card" ? <WrappedCard ref={card} wrapped={loaded.wrapped} host={host} /> : <StoryScene key={page} page={page} wrapped={loaded.wrapped} />}
              {page !== "card" && (
                <div aria-hidden="true" className="absolute inset-x-6 top-5 flex gap-1.5">
                  {pages.map((each, i) => (
                    <span key={each} className={cn("h-1 flex-1 rounded-full bg-black/15 dark:bg-white/20", i <= at && "bg-black/55 dark:bg-white/70")} />
                  ))}
                </div>
              )}
            </div>
          ) : (
            <div className="yard flex items-center justify-center rounded-[28px] bg-(--yard-paper) text-sm text-(--yard-muted)" style={{width: WRAPPED_WIDTH, height: WRAPPED_HEIGHT}}>
              {loaded.error ? "" : "Adding up the year…"}
            </div>
          )}
        </FitCard>
      </div>
      {loaded.error && (
        <p role="alert" className="text-sm text-destructive">
          Couldn&apos;t read the year: {loaded.error}
        </p>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {page && page !== "card" ? (
          <>
            <Button variant="ghost" onClick={() => jump(last)}>
              Skip
            </Button>
            <Button variant="outline" size="icon" aria-label="Back" className="ml-auto" disabled={at === 0} onClick={() => turn(at - 1)}>
              <ArrowLeft />
            </Button>
            <Button onClick={() => (at + 1 === last ? jump(last) : turn(at + 1))}>
              Next <ArrowRight />
            </Button>
          </>
        ) : (
          <>
            {last > 0 && (
              <Button variant="ghost" size="icon" aria-label="Start over" title="Start over" onClick={() => jump(0)}>
                <RotateCcw />
              </Button>
            )}
            <span className="ml-auto" />
            {canCopyImage() && (
              <Button variant="outline" onClick={() => void copy()} disabled={!loaded.wrapped || !!busy}>
                {copied ? <Check /> : busy === "copy" ? <RefreshCw className="animate-spin" /> : <Copy />} {copied ? "Copied" : "Copy image"}
              </Button>
            )}
            <Button onClick={() => void download()} disabled={!loaded.wrapped || !!busy}>
              {busy === "download" ? <RefreshCw className="animate-spin" /> : <Download />} Download PNG
            </Button>
          </>
        )}
      </div>
    </>
  );
}

// What the dialog has around the card: its title, buttons and padding.
const AROUND = 190;

// FitCard scales the card down to the dialog's width and the window's
// height, keeping its own size (and so its PNG's) as it is; offsetHeight is
// the card's, unscaled.
function FitCard({children}: {children: React.ReactNode}) {
  const box = useRef<HTMLDivElement>(null);
  const inner = useRef<HTMLDivElement>(null);
  const [fit, setFit] = useState({scale: 1, height: WRAPPED_HEIGHT});
  useLayoutEffect(() => {
    const element = box.current;
    if (!element || !inner.current) return;
    const measure = () => {
      const height = inner.current?.offsetHeight || WRAPPED_HEIGHT;
      setFit({scale: Math.min(1, element.clientWidth / WRAPPED_WIDTH, Math.max(0.6, (window.innerHeight - AROUND) / height)) || 1, height});
    };
    measure();
    window.addEventListener("resize", measure);
    const stop = () => window.removeEventListener("resize", measure);
    if (typeof ResizeObserver === "undefined") return stop;
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    observer.observe(inner.current);
    return () => {
      stop();
      observer.disconnect();
    };
  }, []);
  return (
    <div ref={box} className="w-full" style={{height: fit.height * fit.scale}}>
      <div ref={inner} className="relative left-1/2 origin-top-left" style={{width: WRAPPED_WIDTH, transform: `scale(${fit.scale}) translateX(-50%)`}}>
        {children}
      </div>
    </div>
  );
}
