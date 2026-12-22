// What the hub sends, for the tests: each builder fills in every field the
// types require, as the hub and the AgentAPIs send them, so a test names
// only what it is about and a field the types add fails here, once.

import type {HubInstance, InstanceUpdate, Summary} from "./hub";
import type {InsightsBody} from "./hub-insights";

// summary is an AgentAPI's summary: ready, idle, no task yet.
export function summary(overrides: Partial<Summary> = {}): Summary {
  return {
    instance: {id: "x", server_id: "s", agent_type: "claude", transport: "native"},
    status: "stable",
    lifecycle: "ready",
    attention: "none",
    title: "",
    pending_requests: 0,
    queued_messages: 0,
    tasks: 0,
    unread: false,
    seen_at: "2026-11-01T00:00:00Z",
    ...overrides,
  };
}

// update is a summary's update: allowed, none under way.
export function update(overrides: Partial<InstanceUpdate> = {}): InstanceUpdate {
  return {allowed: true, state: "idle", keeps_conversation: true, keeps_session: true, ...overrides};
}

// hubInstance is an instance as the hub sends it: connected and idle, with
// no summary yet; its agent, run and version unknown ("" as the hub sends
// them).
export function hubInstance(id: string, overrides: Partial<HubInstance> = {}): HubInstance {
  return {
    id,
    url: `http://${id}`,
    server_id: "",
    agent_type: "",
    transport: "native",
    source: "webhook",
    last_seen: "2026-11-01T00:00:00Z",
    connection: "connected",
    state: "idle",
    ...overrides,
  };
}

// idleInstance is an instance whose AgentAPI the hub follows, idle: with
// its summary.
export function idleInstance(id: string, overrides: Partial<HubInstance> = {}): HubInstance {
  return hubInstance(id, {summary: summary(), ...overrides});
}

// insightsBody is the hub's Insights card body for 30 days: insights on, a
// few features used on both devices, one never used, a dialog's funnel,
// approvals' waits, an error and some friction.
export function insightsBody(overrides: Partial<InsightsBody> = {}): InsightsBody {
  return {
    enabled: true,
    range: "30d",
    from: "2026-11-22",
    to: "2026-12-21",
    total: 120,
    devices: {phone: 30, desktop: 90, unknown: 0},
    framing: {framed: 60, standalone: 20, unknown: 0},
    features: [
      {name: "composer.send", surface: "chat", count: 70, phone: 20, desktop: 50},
      {name: "hub.open_agent", surface: "hub", count: 25, phone: 5, desktop: 20},
      {name: "file.open", surface: "chat", count: 10, phone: 0, desktop: 10},
    ],
    unused: [{name: "terminal.paste", surface: "chat"}],
    funnels: [{dialog: "hub_add_instance", opened: 4, done: 2, cancelled: 1, failed: 1}],
    waits: [
      {kind: "approval", by: "all", count: 9, p50_ms: 8_000, p90_ms: 150_000, approve: 7, deny: 1, answer: 0, cancel: 1},
      {kind: "approval", by: "phone", count: 3, p50_ms: 45_000, p90_ms: 600_000, approve: 3, deny: 0, answer: 0, cancel: 0},
    ],
    errors: [
      {name: "error.shown", surface: "hub", variant: "toast", error: "network", count: 3},
      {name: "dialog.end", surface: "chat", variant: "add_account", error: "refused", count: 1},
    ],
    friction: [
      {name: "agent.limit_stop", count: 2},
      {name: "agent_cli.update", error: "install", count: 1},
    ],
    ...overrides,
  };
}
