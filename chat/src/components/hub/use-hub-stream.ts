"use client";

import {useCallback, useEffect, useState} from "react";
import {applyHubEvent, hubEventNames, parseHubEvent, topicOf, type HubEventName, type HubEventOf, type HubInstance} from "@/lib/hub";
import type {Favorite} from "@/lib/hub-favorites";
import {checkHubSession, type HubSession} from "@/lib/hub-session";
import {setInsightsEnabled} from "@/lib/insights";
import {getReconnectDelay} from "@/lib/reconnect";
import {useEventSource} from "../use-event-source";
import {nextLive, type HubLive} from "./live";

// The hub sends a heartbeat every 15 s.
const STALE_STREAM_MS = 45_000;

// Latest is the last of each event that carries what it is about whole; the
// others are the instances' and those that only say something changed.
type Latest = {[N in Exclude<HubEventName, "instances" | "instance" | "removed" | "limits" | "usage" | "activity">]?: HubEventOf<N>};

// useHubStream keeps the hub page signed in and in step with the hub:
// whether this browser is signed in (undefined until the hub says), the
// instances and their changes from one stream kept open, the hub's own
// version, which the older instances are marked against, and the
// favorites (undefined until the hub sends them).
export function useHubStream(root: string) {
  const [session, setSession] = useState<HubSession | undefined>(undefined);
  const [instances, setInstances] = useState<Map<string, HubInstance>>(new Map());
  const [hubVersion, setHubVersion] = useState("");
  const [latest, setLatest] = useState<Latest>({});
  // The counts of the pages' topics' events, which its cards read
  // again on (HubLiveContext); empty from a hub before 6.2.
  const [live, setLive] = useState<HubLive>({});
  const setFavorites = useCallback((favorites: Favorite[]) => setLatest((previous) => ({...previous, favorites: {type: "favorites", favorites}})), []);
  const setInsights = useCallback((enabled: boolean) => {
    setInsightsEnabled(enabled);
    setLatest((previous) => ({...previous, insights: {type: "insights", enabled}}));
  }, []);
  const setTasks = useCallback((enabled: boolean) => setLatest((previous) => ({...previous, tasks: {type: "tasks", enabled}})), []);
  // The last session check after the stream failed found the hub
  // unreachable.
  const [unreachable, setUnreachable] = useState(false);

  // Signed in or not; a hub that doesn't answer is asked again, with a
  // backoff, and at once when the browser comes back online.
  const [sessionAttempt, setSessionAttempt] = useState(0);
  useEffect(() => {
    if (!root) return;
    let active = true;
    void checkHubSession(root).then((result) => {
      if (active) setSession(result);
    });
    return () => {
      active = false;
    };
  }, [root, sessionAttempt]);
  useEffect(() => {
    if (session !== "unreachable") return;
    const retry = () => setSessionAttempt((n) => n + 1);
    const timer = setTimeout(retry, getReconnectDelay(sessionAttempt + 1));
    window.addEventListener("online", retry);
    return () => {
      clearTimeout(timer);
      window.removeEventListener("online", retry);
    };
  }, [session, sessionAttempt]);

  const stream = useEventSource({
    url: session === "signed-in" && root ? `${root}/api/events` : null,
    withCredentials: true,
    staleAfter: STALE_STREAM_MS,
    listeners: () => {
      // An event that isn't what its name says is left out.
      const on = (type: HubEventName) => (message: MessageEvent<string>) => {
        const event = parseHubEvent(type, message.data);
        if (!event) return;
        const topic = topicOf(event.type);
        if (topic) setLive((previous) => nextLive(previous, topic));
        switch (event.type) {
          case "instances":
            setHubVersion(event.hubVersion);
            setInstances((previous) => applyHubEvent(previous, event));
            return;
          case "instance":
          case "removed":
            setInstances((previous) => applyHubEvent(previous, event));
            return;
          case "limits":
          case "usage":
          case "activity":
            return;
          case "insights":
            // The page's tracker stops, or starts again, as the hub says.
            setInsightsEnabled(event.enabled);
            break;
        }
        setLatest((previous) => ({...previous, [event.type]: event}));
      };
      return Object.fromEntries(hubEventNames.map((type) => [type, on(type)]));
    },
    onOpen: () => setUnreachable(false),
    // EventSource hides the status: a session that expired comes back as a
    // sign-in, a hub that doesn't answer as unreachable.
    onError: () => {
      void checkHubSession(root).then((result) => {
        if (result === "signed-out") setSession("signed-out");
        setUnreachable(result === "unreachable");
      });
    },
  });

  return {
    session,
    signedIn: () => setSession("signed-in"),
    signedOut: () => setSession("signed-out"),
    // Asks the hub again now, as the user asked.
    retrySession: () => setSessionAttempt((n) => n + 1),
    instances,
    hubVersion,
    // Each undefined until the hub says, which an older one, or one
    // without the feature, never does.
    favorites: latest.favorites?.favorites,
    // The issue dispatch's machines and jobs.
    dispatch: latest.dispatch?.board,
    // How the snapshots of the hub's database go.
    backup: latest.backup?.backup,
    // The login tokens with a last day.
    logins: latest.logins?.logins,
    live,
    // The protocol drift the hub kept; without it, the Protocol drift card
    // reads the instances' summaries.
    drift: latest.drift?.entries,
    // Whether the hub takes insights.
    insights: latest.insights?.enabled,
    // Whether the hub keeps task cards; without it, there is no Tasks page.
    tasks: latest.tasks?.enabled,
    // The favorites and the switches as the hub answered a change, before
    // its stream tells of it.
    setFavorites,
    setInsights,
    setTasks,
    unreachable,
    status: stream.status,
  };
}
