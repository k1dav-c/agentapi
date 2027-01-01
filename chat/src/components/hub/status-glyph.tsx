import {finishedLately, type InstanceState} from "@/lib/hub";
import {cn} from "@/lib/utils";
import {useHubTime} from "./clock";
import {Creature, type Mood} from "./creature";

const moods: Record<InstanceState, Mood> = {
  "needs-you": "surprised",
  working: "busy",
  unread: "proud",
  idle: "asleep",
  muted: "hushed",
  connecting: "waking",
  unreachable: "lost",
  stopped: "stopped",
  unknown: "puzzled",
};

// StatusGlyph draws an instance's state as a creature, whose face or badge
// is the state's own, so it reads without its color.
// finished: when an idle agent finished (finishedAt); while lately, it is
// still awake and happy, without the check of one unseen.
export function StatusGlyph({state, finished, className}: {state: InstanceState; finished?: number; className?: string}) {
  const lately = useHubTime((now) => finishedLately(finished, now));
  const happy = state === "idle" && lately;
  return <Creature mood={happy ? "happy" : (moods[state] ?? "puzzled")} className={cn("size-7", className)} data-glyph-finished={happy || undefined} />;
}

// The text color of each state, for labels next to the glyph.
export const stateTone: Record<InstanceState, string> = {
  "needs-you": "text-state-needs",
  working: "text-state-working",
  unread: "text-state-ready",
  idle: "text-muted-foreground",
  muted: "text-muted-foreground",
  connecting: "text-muted-foreground",
  unreachable: "text-state-fault",
  stopped: "text-muted-foreground",
  unknown: "text-muted-foreground",
};
