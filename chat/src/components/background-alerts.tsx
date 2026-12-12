"use client";

import { useEffect, useRef, useState } from "react";
import {useChatSelector} from "./chat-provider";
import {agentDisplayName} from "@/lib/agents";
import { loginTitle } from "@/lib/login";
import { alertForHubTransition, alertForTransition, faviconDataUrl, notificationsEnabled, type BackgroundAlert, type FaviconBadge } from "@/lib/background-alerts";
import { awayFromPage, playChime } from "@/lib/alert-sound";
import {onAlert} from "@/lib/alert-bus";
import {useLatest} from "@/lib/use-stable-callback";
import {frameHidden} from "./hub/frame-shown";
import {onFrameState} from "./hub/frame-state";
import {useChatActivity} from "./use-chat-activity";

// Lets people who aren't looking at the tab know what the agent is doing:
// a state dot on the tab icon, and (if they turned it on) a browser
// notification when the agent needs them or finishes while the tab is in
// the background, and (with the sound on) a chime while they look away.
// In the hub's frame the hub chimes for an agent that needs you, so the
// chat chimes only when it finishes; a chat the hub keeps loaded out of
// sight, behind another agent's, doesn't alert at all, as one it closed.
// A suspended chat (lib/chat-activity.ts) has no stream: in the hub's frame
// it alerts from the instance's state the hub forwards from its own stream
// (frame-state.ts), on its own from the status it reads now and then
// (useSuspendedStatus, which raises a turn it missed whole on the alert
// bus). Either way one alert per change: the live stream's status changes
// stop while it is suspended.
export function BackgroundAlerts() {
  const kind = useChatSelector((chat) => chat.agentState);
  const loginRequired = useChatSelector((chat) => chat.loginRequired);
  const limitStop = useChatSelector((chat) => chat.limitStop);
  const requests = useChatSelector((chat) => chat.requests);
  const agentType = useChatSelector((chat) => chat.agentType);
  const task = useChatSelector((chat) => chat.currentTask?.content ?? "");
  const previous = useRef(kind);
  // A task finished while the tab was hidden and hasn't been seen yet.
  const [unseenFinish, setUnseenFinish] = useState(false);
  const name = agentDisplayName(agentType, "The agent");
  const activity = useChatActivity();
  const hubDriven = activity.suspended && !activity.frameHidden;

  useEffect(() => {
    const onVisible = () => {
      if (!document.hidden) setUnseenFinish(false);
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, []);

  // Tells of alert: a chime while you look away, and a notification while
  // the tab is hidden. It reads the latest of what it says.
  const fire = useLatest((alert: BackgroundAlert | null) => {
    if (frameHidden()) return;
    if (alert && awayFromPage() && !(alert === "needs-you" && inFrame())) playChime(alert);
    if (!alert || !document.hidden) return;
    if (alert === "finished") setUnseenFinish(true);
    if (!notificationsEnabled() || typeof Notification === "undefined" || Notification.permission !== "granted") return;
    const notification = new Notification(alert === "needs-you" ? `${name} needs you` : `${name} finished`, {
      body: alert === "needs-you"
        ? loginRequired
          ? `${loginTitle(loginRequired)}: run ${loginRequired.command}`
          : requests.find((request) => request.status === "pending")?.title ??
            (limitStop ? limitStop.message || "The account reached its usage limit" : "The agent is waiting for your answer")
        : task.replace(/\s+/g, " ").slice(0, 120),
      tag: `agentapi-${alert}`,
    });
    notification.onclick = () => {
      window.focus();
      notification.close();
    };
  });

  useEffect(() => {
    const alert = alertForTransition(previous.current, kind);
    previous.current = kind;
    fire.current(alert);
    // Only state transitions should notify; name, task and requests are
    // read at that moment.
  }, [fire, kind]);

  // A suspended chat the hub shows: the hub's stream says what changed.
  useEffect(() => {
    if (!hubDriven) return;
    return onFrameState((before, now) => fire.current(alertForHubTransition(before, now)));
  }, [fire, hubDriven]);

  // A turn a suspended chat on its own missed whole.
  useEffect(() => onAlert((alert) => fire.current(alert)), [fire]);

  useEffect(() => {
    const badge: FaviconBadge =
      kind === "needs-you" ? "needs-you" : kind === "working" ? "working" : unseenFinish ? "finished" : null;
    let link = document.querySelector<HTMLLinkElement>("link[data-agentapi-icon]");
    if (!link) {
      // Replace the static icon so browsers don't prefer it.
      document.querySelectorAll<HTMLLinkElement>('link[rel~="icon"]').forEach((icon) => icon.remove());
      link = document.createElement("link");
      link.rel = "icon";
      link.type = "image/svg+xml";
      link.setAttribute("data-agentapi-icon", "");
      document.head.appendChild(link);
    }
    link.href = faviconDataUrl(badge, agentType);
  }, [kind, unseenFinish, agentType]);

  return null;
}

// inFrame is whether the chat shows in another page's frame (the hub's).
function inFrame(): boolean {
  try {
    return window.self !== window.top;
  } catch {
    return true;
  }
}
