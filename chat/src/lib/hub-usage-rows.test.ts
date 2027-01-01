import {describe, expect, test} from "bun:test";
import type {HubInstance} from "./hub";
import {hubInstance, summary} from "./hub-fixtures";
import type {MachineUsage} from "./hub-machine-usage";
import {MAX_SERIES, stackOf, type UsageHistory, type UsageSplit} from "./hub-usage";
import {foldRows, liveUsage, usageRows} from "./hub-usage-rows";

const tokens = (n: number) => ({input: n, output: 0, cache_read: 0, cache_write: 0, total: n});

// An agent that spent week this week and a tenth of it today, a thousand
// tokens a dollar.
const spending = (id: string, name: string, hostname: string, week: number, scope: string, overrides: Partial<HubInstance> = {}, more: object = {}): HubInstance =>
  hubInstance(id, {
    name,
    hostname,
    summary: summary({spend: {day_usd: week / 10, week_usd: week, scope, updated_at: "2026-11-03T11:00:00Z", day_tokens: tokens(week * 100), week_tokens: tokens(week * 1000), ...more}}),
    ...overrides,
  });

const report = (machine: string, scopes: [scope: string, directory: string, week: number, outside: boolean][]): MachineUsage => ({
  machine,
  reported_at: "2026-11-03T11:00:00Z",
  scopes: scopes.map(([scope, directory, week, outside]) => ({
    scope, agent: "claude", directory, outside, day_usd: week / 10, week_usd: week, day_tokens: tokens(week * 100), week_tokens: tokens(week * 1000),
  })),
});

const history = (by: UsageSplit, series: [key: string, label: string, usd: number, machine?: string][]): UsageHistory => ({
  range: "30d", by, time_zone: "UTC", from: "2026-11-03", to: "2026-11-03", since: "2026-10-01",
  totals: {usd: series.reduce((sum, [, , usd]) => sum + usd, 0), tokens: tokens(0), work_seconds: 0},
  series: series.map(([key, label, usd, machine]) => ({key, label, machine, usd, tokens: tokens(usd * 1000), work_seconds: 0})),
  days: [{date: "2026-11-03", usd: 0, tokens: tokens(0), work_seconds: 0, series: null}],
});

// The rows of by as [name, 24 hours, 7 days, range].
function rowsOf(instances: HubInstance[], reports: MachineUsage[], h: UsageHistory | undefined, by: UsageSplit, names?: ReadonlyMap<string, string>) {
  const rows = usageRows(liveUsage(instances, reports), h, h && stackOf(h, by, "usd", names), by, names);
  return rows.map((row) => [row.name, row.day?.usd, row.week?.usd, row.range?.usd]);
}

describe("liveUsage", () => {
  test("counts each scope once, and the sessions only a machine's reporter has", () => {
    const live = liveUsage(
      [
        spending("a", "api", "dev-1", 40, "s1"),
        // The same sessions as a.
        spending("b", "api again", "dev-1", 40, "s1"),
        spending("c", "web", "dev-2", 50, "s2"),
        spending("d", "stopped", "dev-2", 500, "s3", {connection: "stopped", state: "stopped"}),
      ],
      [report("dev-1", [["s1", "api", 40, false], ["x", "scripts", 30, true]])],
    );
    expect(live.week.usd).toBe(120);
    expect(live.week.tokens.total).toBe(120_000);
    expect(live.day.usd).toBe(12);
    expect(live.elsewhere.usd).toBe(30);
    expect(live.counted).toBe(3);
  });
});

describe("usageRows", () => {
  const fleet = [spending("a", "api", "dev-1", 40, "s1", {group: "Client work"}), spending("c", "web", "dev-2", 50, "s2")];
  const reports = [report("dev-1", [["s1", "api", 40, false], ["x", "scripts", 30, true]])];

  test("by agent: the history's order, sessions outside Tendyard, one not connected, and one the history doesn't have yet", () => {
    const h = history("agent", [
      ["dev-1/api", "api", 200, "dev-1"],
      ["dev-1/outside/claude/scripts", "scripts (Claude Code, outside Tendyard)", 90, "dev-1"],
      ["dev-3/old", "old", 10, "dev-3"],
    ]);
    expect(rowsOf(fleet, reports, h, "agent")).toEqual([
      ["api", 4, 40, 200],
      ["scripts (Claude Code, outside Tendyard)", 3, 30, 90],
      ["old", undefined, undefined, 10],
      ["web", 5, 50, undefined],
    ]);
  });

  test("by machine and group: every session counts, those outside under no group", () => {
    const machines = usageRows(liveUsage(fleet, reports), undefined, undefined, "machine");
    expect(machines.map((row) => [row.name, row.week?.usd, row.whole])).toEqual([["dev-1", 70, true], ["dev-2", 50, false]]);
    expect(rowsOf(fleet, reports, history("group", [["", "", 300], ["Client work", "Client work", 200]]), "group")).toEqual([["No group", 8, 80, 300], ["Client work", 4, 40, 200]]);
  });

  test("by provider, by the hub's names; by model, the range alone", () => {
    const provider = (id: string, week: number) => ({provider: id, day_usd: 0, week_usd: week, day_tokens: tokens(0), week_tokens: tokens(7)});
    const on = [spending("a", "api", "dev-1", 40, "s1", {}, {providers: [provider("default", 40), provider("gateway", 0)]})];
    expect(rowsOf(on, [], history("provider", [["default", "default", 90]]), "provider", new Map([["gateway", "Team gateway"]]))).toEqual([["Own provider", 0, 40, 90], ["Team gateway", 0, 0, undefined]]);
    expect(rowsOf(on, [], history("model", [["opus", "opus", 90]]), "model")).toEqual([["opus", undefined, undefined, 90]]);
  });
});

describe("foldRows", () => {
  const rows = (n: number) => {
    const h = history("agent", Array.from({length: n}, (_, i) => [`m/${i}`, `${i}`, 100 - i, "m"]));
    return foldRows(usageRows(liveUsage([]), h, stackOf(h, "agent", "usd"), "agent"));
  };

  test("what the bars have in Other folds into one row", () => {
    const {shown, rest, other} = rows(MAX_SERIES + 3);
    expect(shown).toHaveLength(MAX_SERIES - 1);
    expect(shown.every((row) => row.color !== undefined)).toBe(true);
    expect(rest).toHaveLength(4);
    expect(other?.name).toBe("Other 4");
    expect(other?.range?.usd).toBe(94 + 93 + 92 + 91);
    expect(other?.week).toBeUndefined();
  });

  test("as many as the colors all show", () => {
    const {shown, rest, other} = rows(MAX_SERIES);
    expect(shown).toHaveLength(MAX_SERIES);
    expect(rest).toEqual([]);
    expect(other).toBeUndefined();
  });
});
