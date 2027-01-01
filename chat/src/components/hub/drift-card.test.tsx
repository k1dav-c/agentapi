import {describe, expect, test} from "bun:test";
import {renderToStaticMarkup} from "react-dom/server";
import {keptDrift} from "@/lib/drift";
import type {HubDriftEntry, HubInstance} from "@/lib/hub";
import {hubInstance} from "@/lib/hub-fixtures";
import {DriftBody, DriftMark} from "./drift-card";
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

const agent = (id: string, name: string): HubInstance => hubInstance(id, {name, agent_type: "claude"});

const text = (html: string) => html.replace(/<[^>]+>/g, " ").replaceAll("&#x27;", "'").replace(/\s+/g, " ");

const card = (instances: HubInstance[], kept: HubDriftEntry[]) =>
  renderToStaticMarkup(<DriftBody groups={keptDrift(kept)} instances={instances} onOpen={() => {}} />);

describe("the protocol drift", () => {
  test("nothing without drift", () => {
    expect(keptDrift([])).toEqual([]);
  });

  test("groups by agent and version, with the keys and who sees them", () => {
    const instances = [agent("a", "api"), agent("b", "web"), agent("c", "docs"), hubInstance("d", {name: "jobs", agent_type: "codex"})];
    const html = card(instances, [
      {instance_id: "a", ...entry()},
      {instance_id: "a", ...entry({kind: "changed", key: "assistant message.usage"})},
      {instance_id: "b", ...entry({count: 4})},
      {instance_id: "d", ...entry({agent: "codex", version: "0.177.4", key: "skills/reshuffled"})},
    ]);
    const shown = text(html);
    expect(shown).toContain("3 agents see it.");
    expect(shown).toContain("Claude Code 2.1.346 2 agents");
    expect(shown).toContain("Unknown type rate_limit_event_v2 api , web ×5");
    expect(shown).toContain("Changed field assistant message.usage api ×1");
    expect(shown).toContain("Codex 0.177.4 1 agent");
    expect(shown).toContain("skills/reshuffled jobs ×1");
    expect(shown).not.toContain("docs");
  });

  test("names three agents of a key, then counts the rest", () => {
    const instances = ["a", "b", "c", "d", "e"].map((id) => agent(id, `agent-${id}`));
    expect(text(card(instances, instances.map(({id}) => ({instance_id: id, ...entry()}))))).toContain("agent-a , agent-b , agent-c and 2 more");
  });

  test("names an agent the hub no longer lists by its ID", () => {
    const kept = [{instance_id: "a", ...entry({count: 7})}, {instance_id: "gone", ...entry()}];
    expect(text(card([agent("a", "api")], kept))).toContain("Unknown type rate_limit_event_v2 api , gone ×8");
  });

  test("a row's mark says what it means", () => {
    expect(renderToStaticMarkup(<DriftMark count={2} />)).toContain("Protocol drift: its agent sent 2 things this Tendyard doesn&#x27;t understand");
  });
});
