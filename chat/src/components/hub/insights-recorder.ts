// A tracker for tests that keeps what the page tracked: recordInsights sets
// it as the page's, and events() sends the queue and returns all of it.

import {setTracker, Tracker, type InsightsEvent} from "@/lib/insights";

export function recordInsights() {
  const sent: InsightsEvent[] = [];
  const tracker = new Tracker(
    "hub",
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
    tracker,
    events: async (): Promise<InsightsEvent[]> => {
      await tracker.flush();
      return [...sent];
    },
    stop: () => setTracker(undefined),
  };
}
