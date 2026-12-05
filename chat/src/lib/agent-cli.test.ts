import {describe, expect, test} from "bun:test";
import {
  ALLOW_AGENT_UPDATE,
  agentCLITotals,
  agentCLIVersion,
  agentConfirmText,
  agentResultsText,
  agentUpdateAction,
  agentUpdateBadge,
  agentUpdateURL,
  cancelAgentUpdate,
  compareCLIVersions,
  newestCLIVersions,
  olderAgents,
  outcomeOf,
  parseAgentCLI,
  parseCLIVersion,
  requestAgentUpdate,
  runOneAtATime,
  shownAgentUpdate,
  waitUntil,
  type AgentCLI,
  type AgentCLIUpdate,
} from "./agent-cli";
import type {HubInstance, Summary} from "./hub";
import {hubInstance, summary, update} from "./hub-fixtures";

const cliUpdate = (overrides: Partial<AgentCLIUpdate> = {}): AgentCLIUpdate => ({state: "updating", when: "idle", from: "2.1.300", to: "", at: "2026-12-05T10:00:00Z", ...overrides});

// agent is an instance the hub follows whose summary reports its CLI.
function agent(id: string, type: string, cli: Partial<AgentCLI> | null, overrides: Partial<HubInstance> = {}, allowed = true): HubInstance {
  return hubInstance(id, {
    agent_type: type,
    hostname: id.split(":")[0],
    summary: {...summary({update: update({allowed})}), ...(cli ? {agent_cli: {version: "", updatable: true, ...cli} as Summary["agent_cli"]} : {})},
    ...overrides,
  });
}

describe("parseAgentCLI", () => {
  test("reads the contract's shape", () => {
    expect(parseAgentCLI({version: " 2.1.302 ", updatable: true, update: {state: "waiting", when: "idle", from: "2.1.300", to: "2.1.302", error: "", at: "t"}})).toEqual({
      version: "2.1.302",
      updatable: true,
      update: {state: "waiting", when: "idle", from: "2.1.300", to: "2.1.302", at: "t"},
    });
  });

  test("leaves out what isn't one", () => {
    expect(parseAgentCLI(undefined)).toBeUndefined();
    expect(parseAgentCLI([1])).toBeUndefined();
    expect(parseAgentCLI({version: 3, updatable: "yes", update: {}})).toEqual({version: "", updatable: false});
  });
});

describe("CLI versions", () => {
  test("read dotted numbers of any length, with a pre-release", () => {
    expect(parseCLIVersion("2.1.302")).toEqual({parts: [2, 1, 302], pre: ""});
    expect(parseCLIVersion("v0.172.0-alpha.3")).toEqual({parts: [0, 172, 0], pre: "alpha.3"});
    expect(parseCLIVersion("0.172")).toEqual({parts: [0, 172], pre: ""});
    expect(parseCLIVersion("codex-cli 0.172.0")).toBeUndefined();
    expect(parseCLIVersion("")).toBeUndefined();
  });

  test("compare by number, a missing part as 0, a pre-release before its release", () => {
    expect(compareCLIVersions("2.1.302", "2.1.300")).toBeGreaterThan(0);
    expect(compareCLIVersions("2.1.99", "2.1.302")).toBeLessThan(0);
    expect(compareCLIVersions("0.172.0", "0.99.9")).toBeGreaterThan(0);
    expect(compareCLIVersions("1.2", "1.2.0")).toBe(0);
    expect(compareCLIVersions("1.2.0-beta.2", "1.2.0")).toBeLessThan(0);
    expect(compareCLIVersions("1.2.0-beta.10", "1.2.0-beta.2")).toBeGreaterThan(0);
    expect(compareCLIVersions("dev", "1.0.0")).toBeUndefined();
  });
});

describe("agentUpdateBadge", () => {
  test("says each state", () => {
    expect(agentUpdateBadge(cliUpdate(), "Claude Code")).toMatchObject({label: "Updating Claude Code", tone: "working"});
    expect(agentUpdateBadge(cliUpdate({state: "waiting", to: "2.1.302"}), "Claude Code")).toMatchObject({label: "Claude Code update waits for the task", short: "Update waits", tone: "waiting"});
    expect(agentUpdateBadge(cliUpdate({state: "restarting", to: "2.1.302"}), "Codex").label).toBe("Restarting into Codex 2.1.302");
    expect(agentUpdateBadge(cliUpdate({state: "done", to: "2.1.302"}), "Pi")).toMatchObject({label: "Updated Pi 2.1.302", title: "Updated Pi from 2.1.300 to 2.1.302", tone: "done"});
    expect(agentUpdateBadge(cliUpdate({state: "done", to: "2.1.300"}), "Pi").label).toBe("Pi is up to date");
    expect(agentUpdateBadge(cliUpdate({state: "failed", error: "npm: 429"}), "Codex")).toMatchObject({title: "The Codex update failed: npm: 429", tone: "fault"});
    expect(agentUpdateBadge(cliUpdate({state: "brand-new"}), "Codex").title).toBe("Updating Codex: brand-new");
    // As the server reports DELETE /agent/update while the update waited.
    const cancelled = cliUpdate({state: "failed", error: "cancelled: the updated CLI stays installed, and the agent starts it when it restarts"});
    expect(agentUpdateBadge(cancelled, "Codex")).toMatchObject({label: "Codex update cancelled", short: "Cancelled", tone: "waiting"});
  });
});

describe("an instance's agent CLI", () => {
  test("the version, the last known too; the action only while the hub follows it", () => {
    const gone = agent("dev-1:3284", "claude", {version: "2.1.300"}, {connection: "unreachable"});
    expect(agentCLIVersion(gone)).toBe("2.1.300");
    expect(agentUpdateAction(gone)).toBeUndefined();
    expect(agentUpdateAction(agent("dev-1:3284", "claude", {version: "2.1.300"}))).toEqual({kind: "update"});
  });

  test("a summary of an earlier run says nothing", () => {
    const old = agent("dev-1:3284", "claude", {version: "2.1.300"}, {server_id: "new"});
    (old.summary!.instance as {server_id: string}).server_id = "old";
    expect(agentCLIVersion(old)).toBe("");
  });

  test("the menu's action follows the update and the opt-in", () => {
    expect(agentUpdateAction(agent("a:1", "claude", null))).toBeUndefined();
    expect(agentUpdateAction(agent("a:1", "claude", {updatable: false}))).toBeUndefined();
    expect(agentUpdateAction(agent("a:1", "claude", {}, {}, false))).toEqual({kind: "off"});
    expect(agentUpdateAction(agent("a:1", "claude", {update: cliUpdate({state: "waiting"})}))?.kind).toBe("cancel");
    expect(agentUpdateAction(agent("a:1", "claude", {update: cliUpdate()}))?.kind).toBe("busy");
    expect(agentUpdateAction(agent("a:1", "claude", {update: cliUpdate({state: "restarting"})}))?.kind).toBe("busy");
    expect(agentUpdateAction(agent("a:1", "claude", {update: cliUpdate({state: "failed", error: "no network"})}))).toEqual({kind: "update", failed: "no network"});
    expect(agentUpdateAction(agent("a:1", "claude", {update: cliUpdate({state: "done"})}))).toEqual({kind: "update"});
    // A cancelled update is no failure: the menu offers the update again, and the row shows no chip.
    const cancelled = agent("a:1", "claude", {update: cliUpdate({state: "failed", error: "cancelled: the updated CLI stays installed"})});
    expect(agentUpdateAction(cancelled)).toEqual({kind: "update"});
    expect(shownAgentUpdate(cancelled)).toBeUndefined();
  });

  test("the row shows an update under way or one that failed", () => {
    expect(shownAgentUpdate(agent("a:1", "claude", {update: cliUpdate()}))?.state).toBe("updating");
    expect(shownAgentUpdate(agent("a:1", "claude", {update: cliUpdate({state: "failed"})}))?.state).toBe("failed");
    expect(shownAgentUpdate(agent("a:1", "claude", {update: cliUpdate({state: "done"})}))).toBeUndefined();
  });
});

describe("the requests", () => {
  const recorded: {url: string; init: RequestInit}[] = [];
  const answer = (status: number, body: unknown) => async (url: string, init: RequestInit) => {
    recorded.push({url, init});
    return new Response(JSON.stringify(body), {status, headers: {"Content-Type": "application/json"}});
  };

  test("go through the hub's proxy with when", async () => {
    expect(agentUpdateURL("/hub", "dev-1:3284")).toBe("/hub/i/dev-1%3A3284/agent/update");
    const got = await requestAgentUpdate("/hub", "dev-1:3284", "now", answer(202, {version: "2.1.300", updatable: true, update: cliUpdate()}));
    expect(got).toEqual({ok: true, cli: {version: "2.1.300", updatable: true, update: cliUpdate()}});
    expect(recorded.at(-1)?.init.method).toBe("POST");
    expect(recorded.at(-1)?.init.body).toBe('{"when":"now"}');
    expect((await cancelAgentUpdate("/hub", "a", answer(200, {version: "1", updatable: true}))).ok).toBe(true);
    expect(recorded.at(-1)?.init.method).toBe("DELETE");
  });

  test("a 403 says how to allow updates; other refusals say what the server said", async () => {
    expect(await requestAgentUpdate("", "a", "idle", answer(403, {detail: "updates are off"}))).toEqual({ok: false, status: 403, error: ALLOW_AGENT_UPDATE});
    expect(await requestAgentUpdate("", "a", "idle", answer(409, {detail: "an update is under way"}))).toEqual({ok: false, status: 409, error: "an update is under way"});
    const down = await requestAgentUpdate("", "a", "idle", () => Promise.reject(new Error("offline")));
    expect(down).toEqual({ok: false, status: 0, error: "The hub didn't answer."});
  });
});

describe("the Versions card", () => {
  const instances = [
    agent("dev-1:3284", "claude", {version: "2.1.302"}),
    agent("dev-1:3285", "claude", {version: "2.1.300"}),
    agent("dev-2:3284", "claude", {version: "2.1.300"}, {}, false),
    agent("dev-2:3285", "codex", {version: "0.172.0"}),
    agent("dev-3:3284", "codex", {version: "0.99.0", update: cliUpdate()}),
    agent("dev-3:3285", "codex", {version: "0.98.0", updatable: false}),
    agent("dev-3:3286", "claude", {version: ""}),
    // Not followed now: not counted.
    agent("dev-4:3284", "claude", {version: "1.0.0"}, {connection: "unreachable"}),
  ];

  test("the newest version seen of each agent type", () => {
    expect(newestCLIVersions(instances)).toEqual(
      new Map([
        ["claude", "2.1.302"],
        ["codex", "0.172.0"],
      ]),
    );
  });

  test("counts each type's versions, newest first, the older marked", () => {
    const totals = agentCLITotals(instances);
    expect(totals.map((each) => [each.name, each.newest, each.older])).toEqual([
      ["Claude Code", "2.1.302", 2],
      ["Codex", "0.172.0", 2],
    ]);
    expect(totals[0].versions).toEqual([
      {version: "2.1.302", older: false, instances: 1, machines: ["dev-1"]},
      {version: "2.1.300", older: true, instances: 2, machines: ["dev-1", "dev-2"]},
      {version: "", older: false, instances: 1, machines: ["dev-3"]},
    ]);
  });

  test("sorts the older ones by what the card can do", () => {
    const older = olderAgents(instances);
    expect(older.targets.map((each) => each.id)).toEqual(["dev-1:3285"]);
    expect(older.off.map((each) => each.id)).toEqual(["dev-2:3284"]);
    expect(older.updating.map((each) => each.id)).toEqual(["dev-3:3284"]);
    expect(older.fixed.map((each) => each.id)).toEqual(["dev-3:3285"]);
  });

  test("how an update ended", () => {
    const one = instances[1];
    expect(outcomeOf(one, {version: "2.1.300", updatable: true, update: cliUpdate()})).toBeUndefined();
    expect(outcomeOf(one, {version: "2.1.300", updatable: true, update: cliUpdate({state: "waiting", to: "2.1.302"})})).toEqual({instance: one, result: "asked"});
    expect(outcomeOf(one, {version: "2.1.300", updatable: true, update: cliUpdate({state: "done", to: "2.1.300"})})).toEqual({instance: one, result: "upToDate"});
    expect(outcomeOf(one, {version: "2.1.300", updatable: true, update: cliUpdate({state: "failed", error: "EACCES"})})).toEqual({instance: one, result: "failed", error: "EACCES"});
    // A summary that still has an earlier update.
    const earlier = {version: "2.1.300", updatable: true, update: cliUpdate({state: "done", to: "2.1.302", at: "2026-12-05T09:00:00Z"})};
    expect(outcomeOf(one, earlier, "2026-12-05T10:00:00Z")).toBeUndefined();
    expect(outcomeOf(one, earlier, "2026-12-05T09:00:00Z")).toEqual({instance: one, result: "asked"});
    expect(
      agentResultsText([
        {instance: one, result: "asked"},
        {instance: one, result: "asked"},
        {instance: one, result: "upToDate"},
        {instance: one, result: "failed", error: "x"},
      ]),
    ).toBe("Updated 2 agents; each restarts into it once its task ends. 1 runs the latest release already. 1 failed.");
    expect(agentConfirmText([one])).toBe("Update the CLI of 1 agent, one at a time? Each restarts into it once its task ends.");
  });
});

describe("runOneAtATime", () => {
  test("runs each in turn with the gap between them", async () => {
    const log: string[] = [];
    const wait = async (ms: number) => {
      log.push(`wait ${ms}`);
    };
    const results = await runOneAtATime(
      ["a", "b", "c"],
      async (item) => {
        log.push(`run ${item}`);
        await Promise.resolve();
        log.push(`end ${item}`);
        return item.toUpperCase();
      },
      {wait, onStart: (item, i) => log.push(`start ${i} ${item}`)},
    );
    expect(results).toEqual(["A", "B", "C"]);
    expect(log).toEqual(["start 0 a", "run a", "end a", "wait 2000", "start 1 b", "run b", "end b", "wait 2000", "start 2 c", "run c", "end c"]);
  });

  test("stops when told", async () => {
    let stop = false;
    const results = await runOneAtATime(
      [1, 2, 3],
      async (n) => {
        stop = n === 2;
        return n;
      },
      {wait: async () => {}},
    );
    expect(results).toEqual([1, 2, 3]);
    stop = false;
    const stopped = await runOneAtATime(
      [1, 2, 3],
      async (n) => {
        if (n === 2) stop = true;
        return n;
      },
      {wait: async () => {}, stopped: () => stop},
    );
    expect(stopped).toEqual([1, 2]);
  });
});

describe("waitUntil", () => {
  test("checks until it holds, or gives up at the timeout", async () => {
    let n = 0;
    const waits: number[] = [];
    const wait = async (ms: number) => {
      waits.push(ms);
      n++;
    };
    expect(await waitUntil(() => n >= 3, {intervalMs: 500, wait})).toBe(true);
    expect(waits).toEqual([500, 500, 500]);
    expect(await waitUntil(() => false, {intervalMs: 1000, timeoutMs: 2000, wait})).toBe(false);
  });
});
