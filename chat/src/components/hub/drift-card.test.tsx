import {describe, expect, test} from "bun:test";
import {renderToStaticMarkup} from "react-dom/server";
import type {HubInstance} from "@/lib/hub";
import {hubInstance, summary} from "@/lib/hub-fixtures";
import {DriftCard, DriftMark} from "./drift-card";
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

const agent = (id: string, name: string, drift?: WireDrift[]): HubInstance =>
  hubInstance(id, {name, agent_type: "claude", summary: summary(drift ? {drift} : {})});

const text = (html: string) => html.replace(/<[^>]+>/g, " ").replaceAll("&#x27;", "'").replace(/\s+/g, " ");

describe("DriftCard", () => {
  test("nothing without drift", () => {
    expect(renderToStaticMarkup(<DriftCard instances={[agent("a", "api")]} onOpen={() => {}} />)).toBe("");
  });

  test("groups by agent and version, with the keys and who sees them", () => {
    const instances = [
      agent("a", "api", [entry(), entry({kind: "changed", key: "assistant message.usage"})]),
      agent("b", "web", [entry({count: 4})]),
      agent("c", "docs"),
      hubInstance("d", {name: "jobs", agent_type: "codex", summary: summary({drift: [entry({agent: "codex", version: "0.177.4", key: "skills/reshuffled"})]})}),
    ];
    const html = renderToStaticMarkup(<DriftCard instances={instances} onOpen={() => {}} />);
    const shown = text(html);
    expect(shown).toContain("Protocol drift");
    expect(shown).toContain("3 agents see it.");
    expect(shown).toContain("Claude Code 2.1.346 2 agents");
    expect(shown).toContain("Unknown type rate_limit_event_v2 api , web ×5");
    expect(shown).toContain("Changed field assistant message.usage api ×1");
    expect(shown).toContain("Codex 0.177.4 1 agent");
    expect(shown).toContain("skills/reshuffled jobs ×1");
    expect(shown).not.toContain("docs");
  });

  test("names three agents of a key, then counts the rest", () => {
    const instances = ["a", "b", "c", "d", "e"].map((id) => agent(id, `agent-${id}`, [entry()]));
    expect(text(renderToStaticMarkup(<DriftCard instances={instances} onOpen={() => {}} />))).toContain("agent-a , agent-b , agent-c and 2 more");
  });

  test("shows the drift the hub kept, over the instances' summaries", () => {
    // The instance restarted and forgot its drift; the hub kept it.
    const instances = [agent("a", "api"), agent("b", "web", [entry({key: "live only"})])];
    const kept = [{instance_id: "a", ...entry({count: 7})}, {instance_id: "gone", ...entry({count: 1})}];
    const shown = text(renderToStaticMarkup(<DriftCard instances={instances} kept={kept} onOpen={() => {}} />));
    expect(shown).toContain("Unknown type rate_limit_event_v2 api , gone ×8");
    expect(shown).not.toContain("live only");
    expect(renderToStaticMarkup(<DriftCard instances={instances} kept={[]} onOpen={() => {}} />)).toBe("");
  });

  test("folded, only the number of keys", () => {
    const html = renderToStaticMarkup(<DriftCard instances={[agent("a", "api", [entry()])]} onOpen={() => {}} fold={{folded: true, onToggle() {}}} />);
    expect(text(html)).toContain("1 key");
    expect(html).not.toContain("rate_limit_event_v2");
  });

  test("a row's mark says what it means", () => {
    expect(renderToStaticMarkup(<DriftMark count={2} />)).toContain("Protocol drift: its agent sent 2 things this Tendyard doesn&#x27;t understand");
  });
});
