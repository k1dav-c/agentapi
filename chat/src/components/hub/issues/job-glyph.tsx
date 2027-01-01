import type {DispatchJob} from "@/lib/hub-dispatch";
import type {Card} from "@/lib/hub-issues";
import {cn} from "@/lib/utils";
import {Creature, type Mood} from "../creature";

// What a card's state is called, and its tone, by what the glyph shows.
export type Look = "todo" | "starting" | "working" | "waiting" | "review" | "failed" | "done" | "stopped";

export function lookOf(card: Pick<Card, "job" | "waiting">): Look {
  const state: DispatchJob["state"] | undefined = card.job?.state;
  if (!state) return "todo";
  if (card.waiting) return "waiting";
  return state === "starting" ? "starting" : state === "working" ? "working" : state;
}

export const lookLabel: Record<Look, string> = {
  todo: "To do",
  starting: "Starting",
  working: "Working",
  waiting: "Waits for you",
  review: "In review",
  failed: "Failed",
  done: "Done",
  stopped: "Stopped",
};

// The text color of each look; the state colors mean what they mean in
// the rest of the hub: needs (amber) wants you, working (blue) runs,
// ready (green) has something to look at, fault (red) broke.
export const lookTone: Record<Look, string> = {
  todo: "text-muted-foreground",
  starting: "text-state-working",
  working: "text-state-working",
  waiting: "text-state-needs",
  review: "text-state-ready",
  failed: "text-state-fault",
  done: "text-muted-foreground",
  stopped: "text-muted-foreground",
};

// The ring a card flashes in when it changes to the look.
export const lookRing: Record<Look, string> = {
  todo: "var(--muted-foreground)",
  starting: "var(--state-working)",
  working: "var(--state-working)",
  waiting: "var(--state-needs)",
  review: "var(--state-ready)",
  failed: "var(--state-fault)",
  done: "var(--muted-foreground)",
  stopped: "var(--muted-foreground)",
};

const moods: Record<Look, Mood> = {
  todo: "seed",
  starting: "waking",
  working: "busy",
  waiting: "surprised",
  review: "branching",
  failed: "hurt",
  done: "done",
  stopped: "stopped",
};

// JobGlyph draws a card's look as a creature, as StatusGlyph does an
// agent's: a seed to do, a branch for review, a check done.
export function JobGlyph({look, className}: {look: Look; className?: string}) {
  return <Creature mood={moods[look]} className={cn("size-7", className)} />;
}
