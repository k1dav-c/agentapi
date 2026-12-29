import {describe, expect, test} from "bun:test";
import {cloneFor, namedProject, namedRepo, projectsOf, suggested, type Repo, type SimilarTask} from "./hub-assign";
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

describe("git repositories", () => {
  const repo = (name: string, path: string, ...instances: string[]): Repo => ({name, path, instances});
  const repos = [repo("acme/api", "/w/api-2", "a", "b"), repo("acme/api", "/w/api", "a", "b"), repo("acme/api-docs", "/w/docs", "c"), repo("acme/api", "/srv/api", "gone")];
  const agents = [agent("a", {group: "Shop", changed_at: "2026-12-28T09:00:00Z"}), agent("b", {group: "Shop", cwd: "/w/api/cmd"}), agent("c", {group: "Blog"})];

  test("one is a project of the agents that have it, the one working in it first", () => {
    const projects = projectsOf(agents, {repos});
    expect(projects.map(({key, agents}) => [key, agents.map(({id}) => id)])).toEqual([
      ["group Blog", ["c"]],
      ["group Shop", ["a", "b"]],
      ["repo acme/api", ["b", "a"]],
      ["repo acme/api-docs", ["c"]],
    ]);
  });

  test("the clone an agent works in, else the last used", () => {
    expect(cloneFor(repos, "acme/api", agents[1])).toEqual({path: "/w/api", inside: true});
    expect(cloneFor(repos, "acme/api", agents[0])).toEqual({path: "/w/api-2", inside: false});
    expect(cloneFor(repos, "acme/api", agents[2])).toBeUndefined();
  });

  test("a task names one with its owner or without", () => {
    expect(namedRepo("fix ACME/api please", repos)).toEqual({name: "acme/api", whole: true});
    expect(namedRepo("修api-docs的連結", repos)).toEqual({name: "acme/api-docs", whole: false});
    expect(namedRepo("rapid fixes", repos)).toBeUndefined();
  });

  test("the owner and name go before a group, the name alone after; a group's agents with it first", () => {
    const pick = (text: string, similar: SimilarTask[] = []) => {
      const named = namedRepo(text, repos);
      const project = suggested(text, projectsOf(agents, {repos, named: named?.name, similar}), named, similar);
      return project && [project.key, project.agents[0].id];
    };
    expect(pick("shop: fix acme/api")).toEqual(["repo acme/api", "b"]);
    expect(pick("shop: fix the api")).toEqual(["group Shop", "b"]);
    expect(pick("fix the api")).toEqual(["repo acme/api", "b"]);
    expect(pick("fix the feed")).toBeUndefined();
    const did = (instance: string, score: number): SimilarTask => ({id: instance, instance, prompt: "p", score});
    expect(pick("fix the feed", [did("gone", 1), did("c", 0.5)])).toEqual(["group Blog", "c"]);
    expect(pick("shop: the cart", [did("b", 0.5)])).toEqual(["group Shop", "b"]);
  });
});
