// Protocol drift: what an agent's CLI sent, or its session logs held, that
// Tendyard doesn't understand (GET /drift, the summary's drift). The
// Session tab shows its own agent's (DriftNotice); the hub's Usage page adds
// up every instance's by agent and CLI version (DriftCard), the first sign
// that a CLI changed its protocol.

import type {components} from "./api-schema";
import {knownAgentName} from "./agents";
import type {HubDriftEntry, HubInstance} from "./hub";

// DriftEntry's kind stays a string: a newer AgentAPI may add kinds.
export type DriftEntry = Omit<components["schemas"]["DriftEntry"], "kind"> & {kind: string};

// What each kind is, short, as a list of keys says it.
const KIND_LABELS: Record<string, string> = {
  unknown: "Unknown type",
  changed: "Changed field",
  undecodable: "Undecodable",
  unexpected: "Unexpected",
  log_unknown: "Log record",
  log_undecodable: "Log line",
  log_call: "Log call",
};

export function driftKindLabel(kind: string): string {
  return KIND_LABELS[kind] ?? kind;
}

// isLogKind says whether the session log held it, rather than the CLI
// sending it.
export function isLogKind(kind: string): boolean {
  return kind.startsWith("log_");
}

// DriftKey is one key of a group, with whom it was seen by.
export interface DriftKey {
  kind: string;
  key: string;
  count: number;
  lastSeen: string;
  // instances are the IDs of the instances that saw it, in the order
  // given; empty for one instance's own drift.
  instances: string[];
}

// DriftGroup is the drift of one agent at one CLI version.
export interface DriftGroup {
  agent: string;
  version: string;
  keys: DriftKey[];
  // instances are the IDs of the instances with any of its keys.
  instances: string[];
}

// groupDrift groups the entries of sources (an instance's ID, and its
// entries) by agent and version, the newest version first, each key once
// with every instance that saw it.
export function groupDrift(sources: {id: string; drift: readonly DriftEntry[]}[]): DriftGroup[] {
  const groups = new Map<string, DriftGroup & {byKey: Map<string, DriftKey>}>();
  for (const {id, drift} of sources) {
    for (const entry of drift) {
      const version = entry.version ?? "";
      const groupID = `${entry.agent}\u0000${version}`;
      let group = groups.get(groupID);
      if (!group) {
        group = {agent: entry.agent, version, keys: [], instances: [], byKey: new Map()};
        groups.set(groupID, group);
      }
      if (id && !group.instances.includes(id)) group.instances.push(id);
      const keyID = `${entry.kind}\u0000${entry.key}`;
      let key = group.byKey.get(keyID);
      if (!key) {
        key = {kind: entry.kind, key: entry.key, count: 0, lastSeen: entry.last_seen, instances: []};
        group.byKey.set(keyID, key);
        group.keys.push(key);
      }
      key.count += entry.count;
      if (entry.last_seen > key.lastSeen) key.lastSeen = entry.last_seen;
      if (id && !key.instances.includes(id)) key.instances.push(id);
    }
  }
  return [...groups.values()]
    .map(({byKey, ...group}) => {
      void byKey;
      // The keys most instances see first, then the most seen.
      group.keys.sort((a, b) => b.instances.length - a.instances.length || b.count - a.count || a.key.localeCompare(b.key));
      return group;
    })
    .sort(
      (a, b) =>
        a.agent.localeCompare(b.agent) || b.version.localeCompare(a.version, undefined, {numeric: true}),
    );
}

// fleetDrift is the drift of every instance the hub follows, grouped.
export function fleetDrift(instances: readonly HubInstance[]): DriftGroup[] {
  return groupDrift(
    instances.flatMap((instance) => {
      const drift = instance.summary?.drift;
      return drift?.length ? [{id: instance.id, drift}] : [];
    }),
  );
}

// keptDrift is the drift the hub kept (its drift event), grouped.
export function keptDrift(entries: readonly HubDriftEntry[]): DriftGroup[] {
  const byInstance = new Map<string, DriftEntry[]>();
  for (const {instance_id: id, ...entry} of entries) {
    const list = byInstance.get(id) ?? [];
    list.push(entry);
    byInstance.set(id, list);
  }
  return groupDrift([...byInstance].map(([id, drift]) => ({id, drift})));
}

// instanceDriftKeys is how many keys an instance's summary has: its row's
// mark.
export function instanceDriftKeys(instance: HubInstance): number {
  return instance.summary?.drift?.length ?? 0;
}

// agentLabel names an agent type, or says it as it is.
export function agentLabel(agent: string): string {
  return knownAgentName(agent) ?? agent;
}

// driftHeadline says what a group is: "Claude Code 2.1.346 sent 2 things
// this Tendyard doesn't understand"; "logged" when only its session logs
// held them.
export function driftHeadline(group: DriftGroup): string {
  const n = group.keys.length;
  const who = group.version ? `${agentLabel(group.agent)} ${group.version}` : agentLabel(group.agent);
  const verb = group.keys.every((key) => isLogKind(key.kind)) ? "logged" : "sent";
  return `${who} ${verb} ${n} ${n === 1 ? "thing" : "things"} this Tendyard doesn't understand`;
}
