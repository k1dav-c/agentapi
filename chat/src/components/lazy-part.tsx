"use client";

import {useEffect, type ComponentType} from "react";
import {CloudOff, RefreshCw} from "lucide-react";
import {toast} from "sonner";
import {loadPart, STALE_EVENT} from "@/lib/load-part";
import {Button} from "./ui/button";

const reload = () => window.location.reload();

// viewPart loads a view that fills its place on the page, for dynamic():
// when it can't load, its place says so, rather than the page stopping.
export function viewPart<P extends object>(load: () => Promise<ComponentType<P>>): () => Promise<ComponentType<P>> {
  return () => loadPart(load).catch(() => PartFailed);
}

// dialogPart is viewPart for a dialog, which has no place of its own: a
// toast says it when the dialog opens (isOpen of its props).
export function dialogPart<P extends object>(load: () => Promise<ComponentType<P>>, isOpen: (props: P) => boolean): () => Promise<ComponentType<P>> {
  return () =>
    loadPart(load).catch(() => {
      const Failed = (props: P) => <DialogFailed open={isOpen(props)} />;
      return Failed;
    });
}

export function PartFailed() {
  return (
    <div role="alert" className="m-auto flex max-w-sm flex-col items-center gap-3 p-6 text-center">
      <CloudOff className="size-6 text-muted-foreground" aria-hidden="true" />
      <p className="text-sm">This part of the page couldn&apos;t load.</p>
      <Button variant="outline" size="sm" onClick={reload}>
        <RefreshCw aria-hidden="true" /> Reload
      </Button>
    </div>
  );
}

function DialogFailed({open}: {open: boolean}) {
  useEffect(() => {
    if (open) toast.error("This part of the page couldn't load", {id: "part-failed", action: {label: "Reload", onClick: reload}});
  }, [open]);
  return null;
}

// StalePageNotice offers the reload that a page of an old build needs but
// doesn't do by itself: something typed would be lost (lib/load-part.ts).
export function StalePageNotice() {
  useEffect(() => {
    const offer = () =>
      toast("This page is from before an update", {
        // In place of the hub's note of its update (use-hub-updated.ts).
        id: "hub-updated",
        description: "Parts of it can't load any more. Send or copy what you typed, then reload.",
        duration: Infinity,
        action: {label: "Reload", onClick: reload},
      });
    window.addEventListener(STALE_EVENT, offer);
    return () => window.removeEventListener(STALE_EVENT, offer);
  }, []);
  return null;
}
