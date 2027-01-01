"use client";

// The pages' cards follow the hub's stream instead of a timer: each of
// the hub's limits, usage and activity events moves its topic's count on
// (useHubStream), and a card reads what it shows again when its topic's
// count moves (useLiveRefresh). The first event of a page's stream changes
// nothing; the next connection's first ones have the cards read what they
// missed.

import {createContext, useContext, useEffect, useRef} from "react";
import type {HubTopic} from "@/lib/hub";
import {useLatest} from "@/lib/use-stable-callback";

// HubLive is the count of each topic's events: undefined until the hub
// sends one, 0 after its first, one more for each after it (the first of a
// connection after a drop included).
export type HubLive = Partial<Record<HubTopic, number>>;

// nextLive is live after an event of topic.
export function nextLive(live: HubLive, topic: HubTopic): HubLive {
  const count = live[topic];
  return {...live, [topic]: count === undefined ? 0 : count + 1};
}

// HubLiveContext has the Usage page's cards the counts; without it (a
// test), they read once.
export const HubLiveContext = createContext<HubLive | undefined>(undefined);

// useLiveCount is the count of topic's events.
export function useLiveCount(topic: HubTopic): number | undefined {
  return useContext(HubLiveContext)?.[topic];
}

// useLiveRefresh has load read now and when load changes, and again after
// each event of topic; while the page is hidden, once it shows again.
export function useLiveRefresh(topic: HubTopic, load: () => void) {
  const count = useLiveCount(topic);
  const latest = useLatest(load);
  useEffect(() => {
    load();
  }, [load]);

  // The count load last read at; a count that moves from it reads again.
  const seen = useRef(count);
  const pending = useRef(false);
  useEffect(() => {
    const last = seen.current;
    seen.current = count;
    // The hub's first event says nothing changed since the card read.
    if (count === undefined || last === undefined || count === last) return;
    if (document.visibilityState === "hidden") {
      pending.current = true;
      return;
    }
    latest.current();
  }, [count, latest]);
  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState !== "visible" || !pending.current) return;
      pending.current = false;
      latest.current();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, [latest]);
}
