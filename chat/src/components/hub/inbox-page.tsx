"use client";

import {useEffect, useRef} from "react";
import {ArrowLeft, ChevronRight, Inbox as InboxIcon} from "lucide-react";
import {Button} from "@/components/ui/button";
import type {HubInstance} from "@/lib/hub";
import {inboxOf} from "@/lib/hub-inbox";
import {cn} from "@/lib/utils";
import {Assign} from "./assign";
import {Inbox, type InboxProps} from "./inbox";

// InboxBar opens the Inbox from the list on a narrow screen, which has no
// overview beside it: what waits, counted, or that a task can be handed out
// there.
export function InboxBar({instances, onOpen}: {instances: HubInstance[]; onOpen: () => void}) {
  const {waiting, finished} = inboxOf(instances);
  if (instances.length === 0) return null;
  const says = [waiting.length > 0 && `${waiting.length} ${waiting.length === 1 ? "needs" : "need"} you`, finished.length > 0 && `${finished.length} finished`].filter(Boolean).join(" · ");
  return (
    <button
      type="button"
      onClick={onOpen}
      className={cn(
        "flex min-h-11 w-full items-center gap-2.5 border-b px-4 text-left text-sm outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset md:hidden",
        waiting.length > 0 && "bg-state-needs/8",
      )}
      data-inbox-bar
    >
      <InboxIcon className={cn("size-4 shrink-0 text-muted-foreground", waiting.length > 0 && "text-state-needs")} aria-hidden="true" />
      <span className="font-medium">Inbox</span>
      <span className="min-w-0 flex-1 truncate text-muted-foreground">{says || "Hand a task to an agent"}</span>
      <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
    </button>
  );
}

// InboxPage is the Inbox as a page of its own, with the box that hands out
// a task: what the overview shows at its top, for a phone.
export function InboxPage({instances, onClose, ...inbox}: Omit<InboxProps, "instances"> & {instances: HubInstance[]; onClose: () => void}) {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus({preventScroll: true}), []);
  const {waiting, finished} = inboxOf(instances);
  return (
    <div className="flex h-full flex-col">
      <header className="flex items-center gap-2 border-b bg-background px-2 pt-[max(0.5rem,env(safe-area-inset-top))] pb-2">
        <Button variant="ghost" size="icon" className="size-10" aria-label="Back to the list" onClick={onClose}>
          <ArrowLeft className="size-5" />
        </Button>
        <h2 ref={heading} tabIndex={-1} className="text-base font-semibold outline-none">
          Inbox
        </h2>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-3 pt-3 pb-[max(1.5rem,env(safe-area-inset-bottom))]">
        <Assign root={inbox.root} instances={instances} onOpen={inbox.onOpen} />
        <Inbox instances={instances} {...inbox} />
        {waiting.length + finished.length === 0 && <p className="mt-10 text-center text-sm text-muted-foreground">Nothing waits for you.</p>}
      </div>
    </div>
  );
}
