import {describe, expect, test} from "bun:test";
import {hubInstance, summary} from "./hub-fixtures";
import {driftHeadline, driftKindLabel, fleetDrift, groupDrift, instanceDriftKeys} from "./drift";
import type {components} from "@/lib/api-schema";

type WireDrift = components["schemas"]["DriftEntry"];

const entry = (overrides: Partial<WireDrift> = {}): WireDrift => ({
  kind: "unknown",
  agent: "claude",
  version: "2.1.346",
  key: "rate_limit_event_v2",
  count: 1,
  first_seen: "2026-12-18T09:00:00Z",
  last_seen: "2026-12-18T09:00:00Z",
  ...overrides,
});

describe("groupDrift", () => {
  test("by agent and version, the newest version first, each key once with who saw it", () => {
    const groups = groupDrift([
      {id: "a", drift: [entry({count: 2}), entry({kind: "changed", key: "assistant message.usage", last_seen: "2026-12-18T10:00:00Z"})]},
      {id: "b", drift: [entry({count: 3, last_seen: "2026-12-18T11:00:00Z"}), entry({version: "2.1.400"})]},
      {id: "c", drift: [entry({agent: "codex", version: "0.177.4", key: "skills/reshuffled"})]},
    ]);
    expect(groups.map((g) => `${g.agent} ${g.version}`)).toEqual(["claude 2.1.400", "claude 2.1.346", "codex 0.177.4"]);
    const claude = groups[1];
    expect(claude.instances).toEqual(["a", "b"]);
    expect(claude.keys).toEqual([
      {kind: "unknown", key: "rate_limit_event_v2", count: 5, lastSeen: "2026-12-18T11:00:00Z", instances: ["a", "b"]},
      {kind: "changed", key: "assistant message.usage", count: 1, lastSeen: "2026-12-18T10:00:00Z", instances: ["a"]},
    ]);
  });

  test("says what a group is", () => {
    const [sent] = groupDrift([{id: "", drift: [entry(), entry({kind: "changed", key: "x.y"})]}]);
    expect(driftHeadline(sent)).toBe("Claude Code 2.1.346 sent 2 things this Tendyard doesn't understand");
    const [logged] = groupDrift([{id: "", drift: [entry({agent: "codex", version: "", kind: "log_unknown", key: "world_state_v2"})]}]);
    expect(driftHeadline(logged)).toBe("Codex logged 1 thing this Tendyard doesn't understand");
    expect(driftKindLabel("log_unknown")).toBe("Log record");
    expect(driftKindLabel("from_a_newer_release")).toBe("from_a_newer_release");
  });

  test("the fleet's: instances without drift don't count", () => {
    const instances = [
      hubInstance("a", {summary: summary({drift: [entry()]})}),
      hubInstance("b", {summary: summary()}),
      hubInstance("c"),
    ];
    expect(fleetDrift(instances).map((g) => g.instances)).toEqual([["a"]]);
    expect(instances.map(instanceDriftKeys)).toEqual([1, 0, 0]);
  });
});
