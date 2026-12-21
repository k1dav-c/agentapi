// Records the insights a test's components track: recordInsights sets a
// tracker whose transport keeps what it is sent, and events flushes it and
// returns the events since the last call, without device or frame.

import {setTracker, Tracker, type InsightsEvent} from "@/lib/insights";

export function recordInsights() {
  const sent: InsightsEvent[] = [];
  const tracker = new Tracker(
    "chat",
    {
      post: async (events) => {
        sent.push(...events);
        return {enabled: true};
      },
      beacon: () => true,
    },
    () => ({}),
  );
  setTracker(tracker);
  return {
    // Loosely typed, so a test compares them with plain objects.
    async events(): Promise<Record<string, unknown>[]> {
      await tracker.flush();
      return sent.splice(0);
    },
    stop: () => setTracker(undefined),
  };
}
