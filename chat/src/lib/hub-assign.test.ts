import {describe, expect, test} from "bun:test";
import {namedProject, projectsOf} from "./hub-assign";
import {hubInstance, summary} from "./hub-fixtures";
import type {HubInstance} from "./hub";

const agent = (id: string, over: Partial<HubInstance> = {}) => hubInstance(id, {hostname: "m1", summary: summary(), ...over});
const shown = (instances: HubInstance[]) => projectsOf(instances).map(({label, agents}) => [label, agents.map(({id}) => id)]);

describe("projectsOf", () => {
  test("the groups by name, then the machines of the agents in none", () => {
    expect(shown([agent("a", {hostname: "m2"}), agent("b", {group: "shop"}), agent("c", {group: "blog"}), agent("d")])).toEqual([
      ["blog", ["c"]],
      ["shop", ["b"]],
      ["m1", ["d"]],
      ["m2", ["a"]],
    ]);
  });

  test("an idle agent first, the one that worked last among them; a working one last", () => {
    const at = (hour: number) => `2026-12-28T0${hour}:00:00Z`;
    expect(
      shown([
        agent("busy", {state: "working", changed_at: at(9)}),
        agent("old", {changed_at: at(1)}),
        agent("new", {changed_at: at(3)}),
        agent("done", {state: "unread", changed_at: at(8)}),
      ]),
    ).toEqual([["m1", ["new", "old", "done", "busy"]]]);
  });

  test("one nearly out of its usage limit goes below a busy one", () => {
    const out = summary({usage: {rate_limits: [{id: "5h", label: "5h", used_percent: 95}]} as never});
    expect(shown([agent("out", {summary: out}), agent("busy", {state: "working"})])).toEqual([["m1", ["busy", "out"]]]);
  });

  test("none that waits, is muted, stopped or can't be reached", () => {
    const states = ["needs-you", "muted", "stopped", "unreachable", "connecting", "unknown"].map((state) => agent(state, {state}));
    expect(shown([...states, agent("off", {connection: "unreachable"})])).toEqual([]);
  });
});

describe("namedProject", () => {
  const projects = projectsOf([agent("a", {group: "app"}), agent("b", {group: "app-web"}), agent("c", {group: "金流"})]);
  const named = (text: string) => namedProject(text, projects)?.label;

  test("the longest name the task has, in any case, also in Chinese without spaces", () => {
    expect(named("Fix the login of App-Web")).toBe("app-web");
    expect(named("fix app, please")).toBe("app");
    expect(named("修一下金流的逾時")).toBe("金流");
    expect(named("把app的登入修好")).toBe("app");
  });

  test("not a part of another word", () => {
    expect(named("make users happy")).toBeUndefined();
    expect(named("the application")).toBeUndefined();
  });
});
