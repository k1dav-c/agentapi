// The hub's insights for the Usage page's Maintenance card (GET /api/insights):
// which features the pages used in a range, which they never did, how the
// dialogs ended, how long approvals, questions and plans waited, the
// errors the pages showed and what the instances saw of their agents; the
// range as CSV; and the switch that turns them off (PUT
// /api/insights/settings). Counts only: no user, no text.

import type {HubWire} from "./hub";
import {hubCall} from "./hub-api";
import {jsonInit, type Fetcher} from "./http";
import {errorCode, statusOf} from "./insights";

export type InsightsBody = HubWire["InsightsBody"];
export type InsightsState = HubWire["InsightsState"];
export type InsightsFeature = HubWire["InsightsFeature"];
export type InsightsFunnel = HubWire["InsightsFunnel"];
export type InsightsWait = HubWire["InsightsWait"];
export type InsightsErrorCode = HubWire["InsightsErrorCode"];
export type InsightsAgent = HubWire["InsightsAgent"];

// InsightsRange is the range the card shows.
export type InsightsRange = InsightsBody["range"];
export const insightsRanges: {key: InsightsRange; label: string; title: string}[] = [
  {key: "7d", label: "7 d", title: "The last 7 days"},
  {key: "30d", label: "30 d", title: "The last 30 days"},
  {key: "90d", label: "90 d", title: "The last 90 days"},
];
export const defaultInsightsRange: InsightsRange = "30d";

// parseInsightsRange reads what the browser kept; anything else is the
// default.
export function parseInsightsRange(value: unknown): InsightsRange {
  return insightsRanges.some((r) => r.key === value) ? (value as InsightsRange) : defaultInsightsRange;
}

// insightsPath is the card's path for range, as format.
export function insightsPath(range: InsightsRange, format?: "csv"): string {
  const query = new URLSearchParams({range});
  if (format) query.set("format", format);
  return `/api/insights?${query}`;
}

// fetchInsights reads the card's body for range; it throws ApiError.
export async function fetchInsights(root: string, range: InsightsRange, fetcher?: Fetcher): Promise<InsightsBody> {
  const response = await hubCall(root, fetcher)(insightsPath(range));
  const body = (await response.json().catch(() => null)) as InsightsBody | null;
  if (!body || typeof body.enabled !== "boolean" || !Array.isArray(body.features)) throw new Error("The hub's answer has no insights.");
  // A field a hub leaves out is empty.
  return {
    ...body,
    unused: body.unused ?? [],
    funnels: body.funnels ?? [],
    waits: body.waits ?? [],
    errors: body.errors ?? [],
    friction: body.friction ?? [],
    devices: body.devices ?? {unknown: 0},
    framing: body.framing ?? {unknown: 0},
  };
}

// fetchInsightsCSV reads the range as CSV, with the file name the hub
// gives it.
export async function fetchInsightsCSV(root: string, range: InsightsRange, fetcher?: Fetcher): Promise<{blob: Blob; name: string}> {
  const response = await hubCall(root, fetcher)(insightsPath(range, "csv"));
  const name = /filename="([^"]+)"/.exec(response.headers.get("Content-Disposition") ?? "")?.[1] ?? "tendyard-insights.csv";
  return {blob: await response.blob(), name};
}

// setInsightsSwitch turns the hub's insights on or off, and returns what
// the hub says now; it throws ApiError.
export async function setInsightsSwitch(root: string, enabled: boolean, fetcher?: Fetcher): Promise<InsightsState> {
  const response = await hubCall(root, fetcher)("/api/insights/settings", jsonInit("PUT", {enabled} satisfies HubWire["InsightsSwitch"]));
  const body = (await response.json().catch(() => null)) as Partial<InsightsState> | null;
  if (typeof body?.enabled !== "boolean") throw new Error("The hub's answer doesn't say whether insights are on.");
  return {enabled: body.enabled, time: body.time};
}

// Friendly words for the vocabulary's events; one without falls back to
// its name.
const eventLabels: Record<string, string> = {
  "composer.send": "Send a message",
  "composer.steer": "Steer the running turn",
  "composer.attach": "Attach a file",
  "file.open": "Open a file",
  "file.tab_pin": "Keep a file tab",
  "file.tab_close": "Close a file tab",
  "preview.open": "Preview (PDF, HTML, Mermaid)",
  "changes.open": "Changes tab",
  "changes.draft": "Draft a commit or PR",
  "changes.commit": "Commit or open a PR",
  "diff.note_add": "Note on a diff line",
  "terminal.open": "Terminal",
  "terminal.paste": "Paste into the terminal",
  "settings.change": "Change the agent's settings",
  "sessions.resume": "Resume or fork a session",
  "copy.markdown": "Copy Markdown",
  "usage.open": "Usage details",
  "request.answer": "Answer a request",
  "hub.open_agent": "Open an agent",
  "hub.update": "Update Tendyard",
  "hub.agent_update": "Update an agent CLI",
  "hub.dispatch_start": "Dispatch an issue",
  "hub.filter": "Filter the list",
  "hub.group": "Group an agent",
  "hub.pin": "Pin an agent",
  "hub.trends_range": "Usage range",
  "hub.trends_by": "Usage split",
  "hub.limits_expand": "Limits history",
  "hub.card_fold": "Fold a card",
  "hub.push_enable": "Turn on push",
  "hub.settings_tab": "Hub settings tab",
  "hub.insights_range": "Insights range",
  "hub.inbox_open": "Inbox",
  "hub.inbox_answer": "Answer a request in the hub",
  "hub.assign": "Hand out a task",
  "hub.tasks_open": "Tasks page",
  "hub.issues_open": "Issues page",
  "hub.issue_hand": "Hand an issue to an agent",
  "hub.issue_comment": "Comment on an issue",
  "hub.usage_open": "Usage page",
  "hub.tasks_search": "Search the tasks",
  "hub.task_open": "Open a task card",
  "hub.task_show": "Show a task in its chat",
  "hub.task_review": "Review a task",
  "hub.task_delete": "Delete a task card",
  "dialog.open": "Open a dialog",
  "dialog.end": "Close a dialog",
  "error.shown": "Error shown",
  "request.wait": "Request waited",
  "agent.limit_stop": "Usage limit stop",
  "agent.turn_failed": "Failed turn",
  "agent.error": "Agent error",
  "agent.restart": "Agent restart",
  "agent.login_required": "Login needed",
  "instance.update": "Tendyard update",
  "agent_cli.update": "Agent CLI update",
};

// eventLabel is how the card names the event name.
export function eventLabel(name: string): string {
  return eventLabels[name] ?? name;
}

const dialogLabels: Record<string, string> = {
  add_account: "Add account",
  join_hub: "Join a hub",
  webhook: "Webhook",
  earlier_sessions: "Earlier sessions",
  terminal_paste: "Terminal paste",
  hub_add_instance: "Add an agent",
  hub_dispatch: "New issue",
  hub_settings: "Hub settings",
  hub_wrapped: "Year in review",
  hub_agent_update: "Update agent CLIs",
  hub_update: "Update Tendyard",
};

// dialogLabel is how the card names a dialog of the funnels.
export function dialogLabel(dialog: string): string {
  return dialogLabels[dialog] ?? dialog;
}

const errorLabels: Record<InsightsErrorCode, string> = {
  network: "no answer",
  refused: "refused",
  server: "server error",
  conflict: "conflict",
  not_signed_in: "not signed in",
  too_large: "too large",
  busy: "agent busy",
  login: "login needed",
  download: "download failed",
  verify: "checksum mismatch",
  install: "install failed",
  restart: "restart failed",
  unsupported: "unsupported",
  other: "other",
};

// errorLabel is how the card names an error code.
export function errorLabel(code: string | undefined): string {
  return code ? (errorLabels[code as InsightsErrorCode] ?? code) : "";
}

// formatWait says a wait in ms as people do: "8 s", "2.5 min", "1.2 h".
export function formatWait(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return "–";
  if (ms < 1000) return "<1 s";
  const s = ms / 1000;
  if (s < 60) return `${Math.round(s)} s`;
  const min = s / 60;
  if (min < 60) return `${min < 10 ? Math.round(min * 10) / 10 : Math.round(min)} min`;
  const h = min / 60;
  if (h < 24) return `${h < 10 ? Math.round(h * 10) / 10 : Math.round(h)} h`;
  const d = h / 24;
  return `${d < 10 ? Math.round(d * 10) / 10 : Math.round(d)} d`;
}

// share is part of whole as a whole percent; undefined without a whole.
export function share(part: number | undefined, whole: number): number | undefined {
  return whole > 0 ? Math.round(((part ?? 0) / whole) * 100) : undefined;
}

// insightsAgent is an instance's agent type as the insights name it;
// undefined when the vocabulary has no such agent.
export function insightsAgent(agentType: string | undefined): InsightsAgent | undefined {
  switch (agentType) {
    case "claude":
    case "codex":
    case "pi":
    case "agy":
    case "custom":
      return agentType;
  }
  return undefined;
}

// The error codes of the hub page's error toasts by their IDs, which the
// page's watcher of the toasts (useErrorToastInsights) records them with;
// one without is "other".
const toastCodes = new Map<string | number, InsightsErrorCode>();

// noteToastError keeps the code of error for the toast id.
export function noteToastError(id: string | number, error: unknown): string | number {
  return noteToastCode(id, errorCode(statusOf(error)));
}

// noteToastCode keeps code for the toast id.
export function noteToastCode(id: string | number, code: InsightsErrorCode): string | number {
  toastCodes.set(id, code);
  // At most a few dozen are kept.
  if (toastCodes.size > 50) toastCodes.delete(toastCodes.keys().next().value!);
  return id;
}

// toastErrorCode is the code kept for the toast id, and forgets it.
export function toastErrorCode(id: string | number): InsightsErrorCode {
  const code = toastCodes.get(id) ?? "other";
  toastCodes.delete(id);
  return code;
}
