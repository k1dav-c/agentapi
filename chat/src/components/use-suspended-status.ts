import {useEffect, useState} from "react";
import type {ChatAPI} from "@/lib/chat-api";
import {applyStatusChange, type AgentStatus} from "@/lib/agent-status";

// How often a suspended chat that still alerts reads the agent's status.
export const SUSPENDED_STATUS_MS = 15_000;

// useSuspendedStatus keeps the agent's status current while watching: the
// chat is suspended (lib/chat-activity.ts) in a background tab, with no
// stream, yet the hub doesn't keep it out of sight, so its alerts (the tab
// icon, the title, a notification or chime when the agent needs you or
// finishes: BackgroundAlerts) still count. It reads GET /status now and
// then, a request each time rather than a connection held, and applies it
// as a status_change. It returns the requests the agent waits on as the
// status counts them, which the chat's own list doesn't know of without
// the stream; null when not watching.
export function useSuspendedStatus(
  api: Pick<ChatAPI, "readStatus">,
  watching: boolean,
  updateAgentStatus: (change: (status: AgentStatus) => AgentStatus) => void,
): number | null {
  const [pending, setPending] = useState<number | null>(null);
  useEffect(() => {
    if (!watching) return;
    let cancelled = false;
    const read = async () => {
      try {
        const {change, pendingRequests} = await api.readStatus();
        if (cancelled) return;
        updateAgentStatus((status) => applyStatusChange(status, change));
        setPending(pendingRequests);
      } catch {
        // The next read tries again; the stream catches up on resume.
      }
    };
    const timer = window.setInterval(() => void read(), SUSPENDED_STATUS_MS);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
      setPending(null);
    };
  }, [api, watching, updateAgentStatus]);
  return watching ? pending : null;
}
