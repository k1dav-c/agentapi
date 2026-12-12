// Alerts raised apart from the agent's status changes, which the chat's
// BackgroundAlerts tells as it tells those: a turn a suspended chat on its
// own found started and ended between two reads of the status
// (useSuspendedStatus), with no status change to show for it.

import type {BackgroundAlert} from "./background-alerts";

const listeners = new Set<(alert: BackgroundAlert) => void>();

export function raiseAlert(alert: BackgroundAlert) {
  for (const listener of [...listeners]) listener(alert);
}

// onAlert calls listener with each alert raised; it returns what stops it.
export function onAlert(listener: (alert: BackgroundAlert) => void): () => void {
  listeners.add(listener);
  return () => void listeners.delete(listener);
}
