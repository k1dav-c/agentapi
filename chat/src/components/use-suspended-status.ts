import {useEffect, useState} from "react";
import type {ChatAPI} from "@/lib/chat-api";
import {applyStatusChange, type AgentStatus} from "@/lib/agent-status";
import {raiseAlert} from "@/lib/alert-bus";
import {missedFinish, type TurnPoint} from "@/lib/background-alerts";

// How often a suspended chat that still alerts reads the agent's status.
export const SUSPENDED_STATUS_MS = 15_000;

// useSuspendedStatus keeps the agent's status current while watching: the
// chat is suspended (lib/chat-activity.ts) on its own, outside the hub, in
// a background tab, with no stream, yet its alerts (the tab icon, the
// title, a notification or chime when the agent needs you or finishes:
// BackgroundAlerts) still count. (In the hub's frame the hub's stream
// tells it instead.) It reads GET /status now and then, a request each time
// rather than a connection held, and applies it as a status_change. A turn
// that started and ended between two reads leaves no status change, but
// moves the status's turn count on: that raises the finished alert
// (missedFinish). It returns the requests the agent waits on as the status
// counts them, which the chat's own list doesn't know of without the
// stream; null when not watching.
export function useSuspendedStatus(
  api: Pick<ChatAPI, "readStatus">,
  watching: boolean,
  updateAgentStatus: (change: (status: AgentStatus) => AgentStatus) => void,
): number | null {
  const [pending, setPending] = useState<number | null>(null);
  useEffect(() => {
    if (!watching) return;
    let cancelled = false;
    let last: TurnPoint | null = null;
    const read = async () => {
      try {
        const {change, pendingRequests} = await api.readStatus();
        if (cancelled) return;
        const point = {turn: change.turn ?? 0, status: change.status, pendingRequests};
        if (missedFinish(last, point)) raiseAlert("finished");
        last = point;
        updateAgentStatus((status) => applyStatusChange(status, change));
        setPending(pendingRequests);
      } catch {
        // The next read tries again; the stream catches up on resume.
      }
    };
    // The first read is where the turns count from.
    void read();
    const timer = window.setInterval(() => void read(), SUSPENDED_STATUS_MS);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
      setPending(null);
    };
  }, [api, watching, updateAgentStatus]);
  return watching ? pending : null;
}
