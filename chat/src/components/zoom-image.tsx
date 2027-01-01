"use client";

import {useEffect, useLayoutEffect, useRef, useState, type ReactNode} from "react";
import {Maximize2, Minus, Plus} from "lucide-react";
import {closerScale, fitScale, MAX_SCALE, scrollFor, ZOOM_IN, zoomTo, type ImageZoom, type Point, type Size} from "@/lib/image-zoom";
import {useStableCallback} from "@/lib/use-stable-callback";
import {cn} from "@/lib/utils";
import {Button} from "./ui/button";

// How soon and how near a second tap is a double one.
const doubleTap = {ms: 350, px: 30};

// ZoomImage shows an image as large as its box holds, and closer: by the
// buttons, a double click or tap, a pinch, the wheel with Ctrl or ⌘ (a
// touchpad's pinch), and + - 0. Zoomed in, it is dragged with a mouse, and
// scrolls as anything else does. note is beside the buttons. It fills a
// flex column.
export function ZoomImage({src, alt, note, onError, className}: {src: string; alt: string; note?: ReactNode; onError?: () => void; className?: string}) {
  const box = useRef<HTMLDivElement>(null);
  const [room, setRoom] = useState<Size>({width: 0, height: 0});
  const [image, setImage] = useState<Size>();
  const [zoom, setZoom] = useState<ImageZoom>("fit");
  // Where the box scrolls once the new size is drawn.
  const next = useRef<Point>(undefined);
  const fit = image && room.width ? fitScale(room, image) : 1;
  const scale = zoom === "fit" ? fit : zoom;

  useLayoutEffect(() => {
    const element = box.current;
    if (!element) return;
    const measure = () => setRoom({width: element.clientWidth, height: element.clientHeight});
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, []);

  useLayoutEffect(() => {
    const element = box.current;
    if (!element || !next.current) return;
    element.scrollLeft = next.current.x;
    element.scrollTop = next.current.y;
    next.current = undefined;
  }, [scale]);

  // zoomAt zooms to scale with what is at point, of the window, kept there;
  // the middle without one.
  const zoomAt = useStableCallback((to: number, point?: Point) => {
    const element = box.current;
    if (!element || !image) return;
    const zoomed = zoomTo(to, fit);
    const rect = element.getBoundingClientRect();
    const at = point ? {x: point.x - rect.left, y: point.y - rect.top} : {x: room.width / 2, y: room.height / 2};
    const target = zoomed === "fit" ? fit : zoomed;
    if (target !== scale) next.current = scrollFor(room, image, at, {x: element.scrollLeft, y: element.scrollTop}, scale, target);
    setZoom(zoomed);
  });
  const current = useStableCallback(() => scale);

  // Not React's handlers, which can't keep the page from zooming itself.
  useEffect(() => {
    const element = box.current;
    if (!element) return;
    const onWheel = (event: WheelEvent) => {
      if (!event.ctrlKey && !event.metaKey) return;
      event.preventDefault();
      zoomAt(current() * Math.exp(-Math.max(-50, Math.min(50, event.deltaY)) / 100), {x: event.clientX, y: event.clientY});
    };
    let pinch: {distance: number; scale: number} | undefined;
    const fingers = ({touches: [a, b]}: TouchEvent) => ({
      distance: Math.max(1, Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY)),
      middle: {x: (a.clientX + b.clientX) / 2, y: (a.clientY + b.clientY) / 2},
    });
    const onTouchStart = (event: TouchEvent) => {
      if (event.touches.length !== 2) {
        pinch = undefined;
        return;
      }
      event.preventDefault();
      pinch = {distance: fingers(event).distance, scale: current()};
    };
    const onTouchMove = (event: TouchEvent) => {
      if (!pinch || event.touches.length !== 2) return;
      event.preventDefault();
      const {distance, middle} = fingers(event);
      zoomAt((pinch.scale * distance) / pinch.distance, middle);
    };
    const onTouchEnd = (event: TouchEvent) => {
      if (event.touches.length < 2) pinch = undefined;
    };
    element.addEventListener("wheel", onWheel, {passive: false});
    element.addEventListener("touchstart", onTouchStart, {passive: false});
    element.addEventListener("touchmove", onTouchMove, {passive: false});
    element.addEventListener("touchend", onTouchEnd);
    element.addEventListener("touchcancel", onTouchEnd);
    return () => {
      element.removeEventListener("wheel", onWheel);
      element.removeEventListener("touchstart", onTouchStart);
      element.removeEventListener("touchmove", onTouchMove);
      element.removeEventListener("touchend", onTouchEnd);
      element.removeEventListener("touchcancel", onTouchEnd);
    };
  }, [zoomAt, current]);

  // A mouse's drag, which scrolls; the click at its end isn't one.
  const drag = useRef<{x: number; y: number; left: number; top: number; moved: boolean}>(undefined);
  const dragged = useRef(false);
  const tapped = useRef<Point & {at: number}>(undefined);
  const onClick = (event: React.MouseEvent) => {
    if (dragged.current) {
      dragged.current = false;
      return;
    }
    // Counted here: a phone's browser may say nothing of a double tap.
    const last = tapped.current;
    const tap = {x: event.clientX, y: event.clientY, at: event.timeStamp};
    if (last && tap.at - last.at < doubleTap.ms && Math.hypot(tap.x - last.x, tap.y - last.y) < doubleTap.px) {
      tapped.current = undefined;
      zoomAt(zoom === "fit" ? closerScale(fit) : fit, tap);
    } else {
      tapped.current = tap;
    }
  };
  const onKeyDown = (event: React.KeyboardEvent) => {
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    if (event.key === "+" || event.key === "=") zoomAt(scale * ZOOM_IN);
    else if (event.key === "-") zoomAt(scale / ZOOM_IN);
    else if (event.key === "0") zoomAt(fit);
    else return;
    event.preventDefault();
  };

  const button = "size-9 sm:size-7";
  return (
    <div className={cn("flex min-h-0 flex-1 flex-col", className)}>
      <div
        ref={box}
        tabIndex={0}
        role="group"
        aria-label={`${alt}, zoomable`}
        data-zoom-image={zoom === "fit" ? "fit" : "zoomed"}
        onKeyDown={onKeyDown}
        onClick={onClick}
        onPointerDown={(event) => {
          dragged.current = false;
          if (event.pointerType !== "mouse" || event.button !== 0 || zoom === "fit") return;
          const {scrollLeft: left, scrollTop: top} = event.currentTarget;
          drag.current = {x: event.clientX, y: event.clientY, left, top, moved: false};
          event.currentTarget.setPointerCapture?.(event.pointerId);
        }}
        onPointerMove={(event) => {
          const from = drag.current;
          if (!from) return;
          const x = event.clientX - from.x;
          const y = event.clientY - from.y;
          if (!from.moved && Math.hypot(x, y) < 4) return;
          from.moved = true;
          event.currentTarget.scrollLeft = from.left - x;
          event.currentTarget.scrollTop = from.top - y;
        }}
        onPointerUp={() => {
          dragged.current = !!drag.current?.moved;
          drag.current = undefined;
        }}
        onPointerCancel={() => {
          drag.current = undefined;
        }}
        className={cn(
          "min-h-0 flex-1 touch-pan-x touch-pan-y overflow-auto overscroll-contain bg-muted/30 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset",
          zoom === "fit" ? "cursor-zoom-in overflow-hidden" : "cursor-grab active:cursor-grabbing",
        )}
      >
        <div className="grid min-h-full w-max min-w-full place-items-center">
          {/* eslint-disable-next-line @next/next/no-img-element -- served by AgentAPI, not optimizable */}
          <img
            key={src}
            src={src}
            alt={alt}
            draggable={false}
            onLoad={({currentTarget: {naturalWidth, naturalHeight}}) => {
              // A drawing may have no size of its own: the box is its.
              setImage(naturalWidth && naturalHeight ? {width: naturalWidth, height: naturalHeight} : {width: room.width || 1, height: room.height || 1});
            }}
            onError={onError}
            style={image ? {width: image.width * scale, height: image.height * scale} : {maxWidth: room.width, maxHeight: room.height}}
            className="max-w-none bg-[repeating-conic-gradient(var(--muted)_0_25%,transparent_0_50%)] bg-[length:16px_16px] select-none"
          />
        </div>
      </div>
      <div className="flex shrink-0 items-center gap-0.5 border-t px-3 py-1 text-xs text-muted-foreground">
        <span className="min-w-0 truncate">{note}</span>
        <span className="ml-auto" />
        <Button type="button" size="icon" variant="ghost" className={button} aria-label="Zoom out" title="Zoom out (-)" disabled={zoom === "fit"} onClick={() => zoomAt(scale / ZOOM_IN)}>
          <Minus className="size-4" />
        </Button>
        <span className="w-12 text-center tabular-nums" aria-live="polite">
          {Math.round(scale * 100)}%
        </span>
        <Button type="button" size="icon" variant="ghost" className={button} aria-label="Zoom in" title="Zoom in (+)" disabled={!image || scale >= MAX_SCALE} onClick={() => zoomAt(scale * ZOOM_IN)}>
          <Plus className="size-4" />
        </Button>
        <Button type="button" size="icon" variant="ghost" className={button} aria-label="Fit to window" title="Fit to window (0)" disabled={zoom === "fit"} onClick={() => zoomAt(fit)}>
          <Maximize2 className="size-4" />
        </Button>
      </div>
    </div>
  );
}
