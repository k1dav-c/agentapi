import {describe, expect, test} from "bun:test";
import {readFileSync} from "node:fs";
import {join} from "node:path";
import {agentCLIVersion, agentUpdateAction, parseAgentCLI} from "./agent-cli";
import {applyHubEvent, hasRun, hubEventNames, instanceState, parseHubEvent, stateLabel, usagePercent, type HubEvent, type HubEventName, type HubInstance} from "./hub";
import {activity} from "./hub-format";
import {machineOf} from "./hub-machines";
import {currentSpend} from "./hub-spend";
import {updateAction} from "./hub-update";
import {instanceVersion, olderThanHub, unsupportedVersion, versionRelation} from "./hub-version";

// The hub serves its own page, but the instances it follows run other
// releases: the page reads their summaries, which the hub passes on as they
// sent them. These fixtures were captured from real binaries, so a field the
// page reads that an older AgentAPI names otherwise, or a field the types
// newly require that it doesn't send, fails here rather than on the hub.
//
// testdata/hub-skew holds, from the oldest release the hub supports on an
// instance (hubLimits.min_instance_version, 5.20.0, the v5.20.0 release's
// agentapi-linux-amd64) and from this tree (built with go build, stamped
// 6.0.0):
//   - summary-*.json: GET /summary of `agentapi server --type native-demo`
//     waiting for an approval (its third task, "approve");
//   - events-*.sse: the first events of GET /api/events of this tree's hub
//     (hub serve --allow-loopback-instances), which both instances joined by
//     their webhooks (--webhook-url <hub>/hooks --webhook-events '*'):
//     while both work on "second task" (working, with the instance events
//     of the task's end), after it (finished), during "approve"
//     (needs-you), and as one is removed (removed);
//   - events-hub-5.20.0.sse: the v5.20.0 hub's stream during "approve",
//     with the instances added by POST /api/instances.
// Host names, paths, PIDs and the workspace URL are placeholders. Capture
// them again the same way when the oldest supported release changes.

const dir = join(import.meta.dir, "testdata", "hub-skew");
const OLD = "inst-520";
const CURRENT = "inst-current";

type SSE = {event: string; data: string};

// readStream reads a captured event stream: its events with their data.
function readStream(name: string): SSE[] {
  const events: SSE[] = [];
  for (const block of readFileSync(join(dir, name), "utf8").split(/\n\n+/)) {
    let event = "message";
    const data: string[] = [];
    for (const line of block.split("\n")) {
      if (line.startsWith("event:")) event = line.slice(6).trim();
      else if (line.startsWith("data:")) data.push(line.slice(5).replace(/^ /, ""));
    }
    if (data.length) events.push({event, data: data.join("\n")});
  }
  return events;
}

// parseStream reads each event of a stream as the page does, failing on
// one it doesn't take; but for the issue dispatch of a hub before 7.0,
// which it passes over.
function parseStream(name: string): HubEvent[] {
  const events = readStream(name).filter(({event}) => event !== "dispatch");
  return events.map(({event, data}) => {
    expect(hubEventNames as readonly string[]).toContain(event);
    const parsed = parseHubEvent(event as HubEventName, data);
    expect(parsed, `${name}: ${event}`).toBeDefined();
    return parsed!;
  });
}

// listed is the first event, instances, by instance ID, with the hub's
// version.
function listed(name: string): {byID: Map<string, HubInstance>; hubVersion: string; sent: unknown[]} {
  const [first] = readStream(name);
  expect(first.event).toBe("instances");
  const event = parseHubEvent("instances", first.data);
  if (event?.type !== "instances") throw new Error(`${name}: no instances event`);
  return {
    byID: new Map(event.instances.map((instance) => [instance.id, instance])),
    hubVersion: event.hubVersion,
    sent: (JSON.parse(first.data) as {instances: unknown[]}).instances,
  };
}

// A JSON schema, as far as the checks below read one.
type Schema = {
  $ref?: string;
  type?: string | string[];
  enum?: unknown[];
  properties?: Record<string, Schema>;
  required?: string[];
  additionalProperties?: boolean | Schema;
  items?: Schema;
};

const repo = join(import.meta.dir, "..", "..", "..");
const apiSchemas = (JSON.parse(readFileSync(join(repo, "openapi.json"), "utf8")) as {components: {schemas: Record<string, Schema>}}).components.schemas;
const hubSchemas = (JSON.parse(readFileSync(join(repo, "lib", "hub", "hub-schema.json"), "utf8")) as {components: {schemas: Record<string, Schema>}}).components.schemas;

// mismatches are where value differs from this tree's schema: a field it
// requires that value lacks (a field added as required, or renamed), a
// field value has that it doesn't know (renamed or dropped), and a value
// outside an enum. The hub's Instance has the AgentAPI's SummaryBody as
// its summary.
function mismatches(value: unknown, schema: Schema, schemas: Record<string, Schema>, path: string): string[] {
  if (schema.$ref) {
    const name = schema.$ref.split("/").pop()!;
    return mismatches(value, schemas[name], schemas, path);
  }
  if (value === null || value === undefined) return [];
  const found: string[] = [];
  if (schema.enum && !schema.enum.includes(value)) found.push(`${path}: ${JSON.stringify(value)} not in ${JSON.stringify(schema.enum)}`);
  if (Array.isArray(value)) {
    if (schema.items) value.forEach((item, i) => found.push(...mismatches(item, schema.items!, schemas, `${path}[${i}]`)));
    return found;
  }
  if (typeof value !== "object" || !schema.properties) return found;
  const fields = value as Record<string, unknown>;
  for (const key of schema.required ?? []) if (!(key in fields)) found.push(`${path}.${key}: missing`);
  for (const [key, field] of Object.entries(fields)) {
    if (key === "$schema") continue;
    if (schemas === hubSchemas && path.endsWith("]") && key === "summary") {
      found.push(...mismatches(field, apiSchemas.SummaryBody, apiSchemas, `${path}.summary`));
      continue;
    }
    const sub = schema.properties[key];
    if (!sub) found.push(`${path}.${key}: unknown to this tree`);
    else found.push(...mismatches(field, sub, schemas, `${path}.${key}`));
  }
  return found;
}

describe("summaries of the oldest supported AgentAPI and this one", () => {
  for (const [file, version] of [
    ["summary-5.20.0.json", "5.20.0"],
    ["summary-current.json", "6.0.0"],
  ] as const) {
    const summary = JSON.parse(readFileSync(join(dir, file), "utf8")) as Record<string, unknown>;

    test(`${version}: match this tree's SummaryBody`, () => {
      expect(mismatches(summary, apiSchemas.SummaryBody, apiSchemas, "summary")).toEqual([]);
    });

    test(`${version}: reach the page through this hub as sent`, () => {
      const sent = {...summary};
      delete sent.$schema;
      const instance = listed("events-needs-you.sse").byID.get((sent.instance as {id: string}).id);
      expect(instance?.summary as unknown).toEqual(sent);
    });
  }
});

describe("this hub's stream with a 5.20.0 and a current instance", () => {
  const streams = ["events-working.sse", "events-finished.sse", "events-needs-you.sse", "events-removed.sse"];

  test("every event parses", () => {
    for (const name of streams) {
      const events = parseStream(name);
      expect(events.map((event) => event.type).slice(0, 2)).toEqual(["instances", "favorites"]);
    }
  });

  test("its instances match this tree's schema", () => {
    for (const name of streams) {
      const {sent} = listed(name);
      expect(mismatches({instances: sent, hub_version: "6.0.0"}, hubSchemas.InstanceList, hubSchemas, name)).toEqual([]);
    }
  });

  test("keeps both instances, with the hub's version", () => {
    for (const name of streams) {
      const {byID, hubVersion, sent} = listed(name);
      expect(byID.size).toBe(sent.length);
      expect([...byID.keys()].sort()).toEqual([OLD, CURRENT]);
      expect(hubVersion).toBe("6.0.0");
      for (const instance of byID.values()) expect(parseHubEvent("instance", JSON.stringify(instance))).toEqual({type: "instance", instance});
    }
  });

  test("tells each instance's version", () => {
    const {byID, hubVersion} = listed("events-needs-you.sse");
    const old = byID.get(OLD)!;
    const current = byID.get(CURRENT)!;
    expect(instanceVersion(old)).toBe("5.20.0");
    expect(instanceVersion(current)).toBe("6.0.0");
    expect(versionRelation(instanceVersion(old), hubVersion)).toBe("older");
    expect(versionRelation(instanceVersion(current), hubVersion)).toBe("same");
    expect(olderThanHub(old, hubVersion)).toBe(true);
    expect(olderThanHub(current, hubVersion)).toBe(false);
    expect(unsupportedVersion(instanceVersion(old))).toBe(false);
  });

  for (const id of [OLD, CURRENT]) {
    describe(id, () => {
      test("working", () => {
        const instance = listed("events-working.sse").byID.get(id)!;
        expect(instanceState(instance)).toBe("working");
        expect(stateLabel(instance)).toBe("Working");
        expect(activity(instance)).toEqual({label: "Working", text: "second task", tone: "working", since: instance.summary!.task!.started_at});
        expect(hasRun(instance)).toBe(true);
      });

      test("the instance events of the task's end", () => {
        const events = parseStream("events-working.sse").filter((event) => event.type === "instance");
        const states = events.flatMap((event) => (event.type === "instance" && event.instance.id === id ? [instanceState(event.instance)] : []));
        expect(states.at(-1)).toBe("unread");
        expect(states).toContain("working");
      });

      test("finished", () => {
        const instance = listed("events-finished.sse").byID.get(id)!;
        expect(instanceState(instance)).toBe("unread");
        expect(stateLabel(instance)).toBe("Finished");
        expect(instance.summary!.task!.prompt).toBe("second task");
        expect(activity(instance)).toEqual({label: "Finished", text: "Native demo", tone: "ready", since: instance.summary!.task!.ended_at});
        expect(instance.summary!.task!.ended_at).toBeString();
      });

      test("needs you", () => {
        const instance = listed("events-needs-you.sse").byID.get(id)!;
        expect(instanceState(instance)).toBe("needs-you");
        expect(stateLabel(instance)).toBe("Needs your answer");
        expect(activity(instance)).toEqual({
          label: "Approval",
          text: "Run rm -rf ./build && make release",
          tone: "needs",
          since: instance.summary!.request!.created_at,
        });
        expect(usagePercent(instance.summary)).toBe(24);
        expect(machineOf(instance)).toBe("host-a");
        // Started without --allow-update; the demo agent has no CLI to
        // update, nor session logs to spend from.
        expect(updateAction(instance)).toEqual({kind: "off"});
        expect(parseAgentCLI(instance.summary!.agent_cli)).toEqual({version: "", updatable: false});
        expect(agentUpdateAction(instance)).toBeUndefined();
        expect(agentCLIVersion(instance)).toBe("");
        expect(currentSpend(instance)).toBeUndefined();
      });
    });
  }

  test("removed", () => {
    const events = parseStream("events-removed.sse");
    const removed = events.find((event) => event.type === "removed");
    expect(removed).toEqual({type: "removed", id: CURRENT});
    const first = events[0];
    if (first.type !== "instances") throw new Error("no instances event");
    const after = applyHubEvent(applyHubEvent(new Map(), first), removed as Extract<HubEvent, {type: "removed"}>);
    expect([...after.keys()]).toEqual([OLD]);
  });

  test("favorites", () => {
    const events = parseStream("events-needs-you.sse");
    expect(events[1]).toEqual({type: "favorites", favorites: []});
  });
});

describe("the 5.20.0 hub's stream", () => {
  // The hub serves its own page, so this page never reads it; it shows what
  // a hub left at 5.20.0 sends for the same instances.
  test("parses, with both instances needing you", () => {
    parseStream("events-hub-5.20.0.sse");
    const {byID, hubVersion} = listed("events-hub-5.20.0.sse");
    expect(hubVersion).toBe("5.20.0");
    expect([...byID.values()].map(instanceState)).toEqual(["needs-you", "needs-you"]);
    expect([...byID.values()].map(instanceVersion).sort()).toEqual(["5.20.0", "6.0.0"]);
  });
});
