import {describe, expect, test} from "bun:test";
import {idleInstance as instance, summary} from "./hub-fixtures";
import type {HubInstance} from "./hub";
import {matchesSearch} from "./hub-filter";
import {compareVersions, instanceVersion, olderThanHub, parseVersion, versionTitle, versionTotals} from "./hub-version";

describe("versions", () => {
  const running = (id: string, version: string, overrides: Partial<HubInstance> = {}): HubInstance =>
    instance(id, {server_id: "s", agentapi_version: version, hostname: "dev-1", summary: summary({instance: {id, server_id: "s", agent_type: "claude", transport: "native", agentapi_version: version}}), ...overrides});

  test("versions: releases compare by number; development builds compare with nothing", () => {
    expect(parseVersion("2.1.0")).toEqual([2, 1, 0]);
    expect(parseVersion("v1.6.1")).toEqual([1, 6, 1]);
    for (const build of ["0.0.0-dev", "7.0.0-21-g61be34f", "7.0.0-21-g61be34f-dirty", "0.0.0", "2.1", "", undefined]) expect(parseVersion(build)).toBeUndefined();
    expect(compareVersions("6.8.1", "7.1.0")).toBeLessThan(0);
    expect(compareVersions("6.10.0", "6.9.3")).toBeGreaterThan(0);
    expect(compareVersions("7.1.0", "v7.1.0")).toBe(0);
    expect(compareVersions("0.0.0-dev", "7.1.0")).toBeUndefined();
    expect(compareVersions("7.1.0", "0.0.0-dev")).toBeUndefined();
  });

  test("versions: an instance's is its summary's, unless that summary is of an earlier run", () => {
    expect(instanceVersion(running("a", "7.0.0"))).toBe("7.0.0");
    // A summary is the instance's latest word.
    expect(instanceVersion(running("a", "7.0.0", {agentapi_version: "6.10.1"}))).toBe("7.0.0");
    // Restarted in place: the new run's event came, its first summary not yet.
    const restarted = running("a", "7.0.0", {server_id: "s2", agentapi_version: "7.1.0", connection: "connecting", state: "idle"});
    expect(instanceVersion(restarted)).toBe("7.1.0");
    expect(instanceVersion(instance("b", {agentapi_version: "6.9.1", summary: undefined, connection: "connecting", state: "connecting"}))).toBe("6.9.1");
    expect(instanceVersion(running("c", "6.10.1", {server_id: undefined, agentapi_version: undefined}))).toBe("6.10.1");
    expect(instanceVersion(instance("d"))).toBe("");
  });

  test("versions: older than the hub, only when both are releases and the hub follows it", () => {
    expect(olderThanHub(running("a", "6.9.1"), "7.1.0")).toBe(true);
    expect(olderThanHub(running("a", "7.1.0"), "7.1.0")).toBe(false);
    expect(olderThanHub(running("a", "7.2.0"), "7.1.0")).toBe(false);
    expect(olderThanHub(running("a", "0.0.0-dev"), "7.1.0")).toBe(false);
    expect(olderThanHub(running("a", "6.9.1"), "0.0.0-dev")).toBe(false);
    expect(olderThanHub(running("a", "6.9.1"), undefined)).toBe(false);
    expect(olderThanHub(running("a", "6.9.1", {connection: "stopped", state: "stopped"}), "7.1.0")).toBe(false);
    expect(versionTitle("6.9.1", "7.1.0")).toBe("Tendyard v6.9.1, older than the hub (v7.1.0)");
    expect(versionTitle("0.0.0-dev", "7.1.0")).toBe("Tendyard v0.0.0-dev, a development build");
    expect(versionTitle("6.9.1", "7.1.0", true)).toBe("Last known: Tendyard v6.9.1");
  });

  test("versions: the overview counts each version of the instances the hub follows, and those older than the hub", () => {
    const rows = [
      running("a", "6.9.1", {hostname: "dev-2"}),
      running("b", "6.9.1", {hostname: "dev-1"}),
      running("c", "6.9.1", {hostname: "dev-2"}),
      running("d", "7.1.0"),
      running("e", "6.10.1", {hostname: "dev-3"}),
      running("f", "0.0.0-dev"),
      running("g", "6.10.0"),
      instance("h"),
      // Not followed now: its version is the last it ran.
      running("i", "6.2.0", {connection: "stopped", state: "stopped"}),
    ];
    const totals = versionTotals(rows, "7.1.0");
    expect(totals.versions.map((v) => [v.version, v.relation, v.instances, v.machines])).toEqual([
      ["7.1.0", "same", 1, ["dev-1"]],
      ["6.10.1", "older", 1, ["dev-3"]],
      ["6.10.0", "older", 1, ["dev-1"]],
      ["6.9.1", "older", 3, ["dev-1", "dev-2"]],
      ["0.0.0-dev", "unknown", 1, ["dev-1"]],
      ["", "unknown", 1, []],
    ]);
    expect(totals.older).toBe(5);
    expect(totals.counted).toBe(8);
    // A development build of the hub tells no instance older.
    expect(versionTotals(rows, "0.0.0-dev").older).toBe(0);
  });

  test("search finds the instances of a version", () => {
    const old = running("a", "6.9.1");
    expect(matchesSearch(old, "6.9.1")).toBe(true);
    expect(matchesSearch(old, "v6.9.1")).toBe(true);
    expect(matchesSearch(old, "6.10.1")).toBe(false);
  });
});
