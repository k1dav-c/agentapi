import {describe, expect, test} from "bun:test";
import {active, clearable, createDispatchAPI, forgetBlocker, hostAgents, hostsFor, jobCost, parseIssueRef, pendingAnswers, prLink, prNumber, rowJobs, withAnswers, type DispatchHost, type DispatchJob, type DispatchRun, type RowJob} from "./hub-dispatch";
import {ApiError} from "./http";

const host = (over: Partial<DispatchHost>): DispatchHost => ({
  hostname: "pve",
  url: "http://pve:3291",
  agentapi_version: "3.9.0",
  agents: ["claude"],
  default_agent: "claude",
  repos: ["acme/widget"],
  jobs: [],
  max_jobs: 2,
  active: 0,
  clone: false,
  online: true,
  credentials_available: false,
  hub_credentials: true,
  heartbeat_seconds: 60,
  last_seen: "2026-11-08T10:00:00Z",
  ...over,
});

const job = (over: Partial<DispatchJob>): DispatchJob => ({
  key: "acme/widget#12",
  repo: "acme/widget",
  issue: 12,
  host: "pve",
  agent: "claude",
  instance_id: "pve~acme~widget~12",
  state: "working",
  issue_url: "https://github.com/acme/widget/issues/12",
  credentials: true,
  created_at: "2026-11-08T10:00:00Z",
  updated_at: "2026-11-08T10:00:00Z",
  runs: [],
  round: 1,
  ...over,
});

describe("the machines", () => {
  const hosts = [
    host({hostname: "a", agents: ["claude", "codex"]}),
    host({hostname: "b", agents: ["codex"], default_agent: "codex", repos: [], clone: true}),
    host({hostname: "c", agents: ["pi"], online: false}),
    host({hostname: "d", agents: ["codex"], repos: [], clone: false}),
  ];

  test("the agents online, the most machines' first", () => {
    expect(hostAgents(hosts)).toEqual(["codex", "claude"]);
  });

  test("the machines that can start an issue: with the repository first, cloning, with room", () => {
    expect(hostsFor(hosts, "acme/widget", "codex").map((h) => h.hostname)).toEqual(["a", "b"]);
    expect(hostsFor(hosts, "acme/widget", "").map((h) => h.hostname)).toEqual(["a", "b"]);
    expect(hostsFor(hosts, "acme/widget", "pi")).toEqual([]);
    expect(hostsFor([host({active: 2})], "acme/widget", "claude")).toEqual([]);
  });
});

describe("jobs", () => {
  test("active until it is done or stopped", () => {
    expect(active(job({state: "review"}))).toBe(true);
    expect(active(job({state: "failed"}))).toBe(true);
    expect(active(job({state: "done"}))).toBe(false);
    expect(active(job({state: "stopped"}))).toBe(false);
  });

  test("the cost of all its runs", () => {
    const run = (usd: number) => ({round: 1, agent: "claude", host: "pve", instance_id: "x", started_at: "", cost: {usd, calls: 0, tasks: 0, work_seconds: 0, tokens: {input: 0, output: 0, cache_read: 0, cache_write: 0}}});
    expect(jobCost(job({runs: [run(1.25), run(0.5)]}))).toBe(1.75);
    expect(jobCost(job({runs: null}))).toBe(0);
  });

  test("an issue by its reference or URL", () => {
    expect(parseIssueRef(" acme/widget#12 ")).toEqual({repo: "acme/widget", issue: 12});
    expect(parseIssueRef("https://github.com/acme/my.repo/issues/7")).toEqual({repo: "acme/my.repo", issue: 7});
    expect(parseIssueRef("acme/widget")).toBeUndefined();
    expect(parseIssueRef("acme/widget#0")).toBeUndefined();
    expect(parseIssueRef("../x#1")).toBeUndefined();
    expect(prNumber("https://github.com/acme/widget/pull/34")).toBe(34);
    expect(prNumber(undefined)).toBeUndefined();
  });

  test("prLink links to http(s) URLs only", () => {
    expect(prLink("https://github.com/acme/widget/pull/34")).toBe("https://github.com/acme/widget/pull/34");
    expect(prLink("javascript:alert(1)//github.com/acme/widget/pull/34")).toBeUndefined();
    expect(prLink("data:text/html,x/pull/1")).toBeUndefined();
    expect(prLink("/pull/1")).toBeUndefined();
    expect(prLink(undefined)).toBeUndefined();
  });
});

describe("forgetBlocker", () => {
  test("the hub forgets a machine offline whose jobs ended", () => {
    const offline = host({online: false});
    expect(forgetBlocker(host({}), [])).toBe("It is online: stop its launcher first");
    expect(forgetBlocker(offline, [])).toBeUndefined();
    expect(forgetBlocker(offline, [job({state: "done"}), job({state: "stopped"}), job({state: "failed"}), job({host: "other", state: "working"})])).toBeUndefined();
    expect(forgetBlocker(offline, [job({state: "working"})])).toBe("Stop its job first");
    expect(forgetBlocker(offline, [job({state: "review"}), job({state: "starting"})])).toBe("Stop its 2 jobs first");
  });
});

describe("clearable", () => {
  test("an ended job its machine no longer has", () => {
    const pve = host({jobs: [{key: "acme/widget#7"} as NonNullable<DispatchHost["jobs"]>[number]]});
    expect(clearable(job({state: "done"}), [pve])).toBe(true);
    expect(clearable(job({state: "stopped"}), [])).toBe(true);
    expect(clearable(job({key: "acme/widget#7", state: "stopped"}), [pve])).toBe(false);
    expect(clearable(job({state: "failed"}), [pve])).toBe(false);
    expect(clearable(job({state: "review"}), [pve])).toBe(false);
  });

  test("the hub answers the jobs it forgot", async () => {
    const calls: string[] = [];
    const api = createDispatchAPI("http://hub", async (url, init) => {
      calls.push(`${init.method} ${url} ${init.body}`);
      return new Response(JSON.stringify({cleared: ["acme/widget#1", 3]}));
    });
    expect(await api.clearJobs(["acme/widget#1", "acme/widget#2"])).toEqual(["acme/widget#1"]);
    expect(calls).toEqual(['POST http://hub/api/jobs/clear {"keys":["acme/widget#1","acme/widget#2"]}']);
  });
});

describe("createDispatchAPI", () => {
  test("calls the hub's routes, and throws the hub's message", async () => {
    const calls: string[] = [];
    const api = createDispatchAPI("http://hub", async (url, init) => {
      calls.push(`${init.method ?? "GET"} ${url} ${init.body ?? ""}`);
      if (url.endsWith("/api/dispatch")) return new Response(JSON.stringify({code: "no_host", message: "no machine online runs codex"}), {status: 503});
      if (url.includes("/api/github/issues")) return new Response(JSON.stringify({issues: null}));
      return new Response(JSON.stringify({repos: [{full_name: "acme/widget"}]}));
    });
    expect((await api.repos()).map((r) => r.full_name)).toEqual(["acme/widget"]);
    expect(await api.issues("acme/my repo")).toEqual([]);
    await api.forgetHost("old box");
    const refused = api.dispatch({action: "start", repo: "acme/widget", issue: 12, agent: "codex"});
    await expect(refused).rejects.toThrow("no machine online runs codex");
    await expect(refused).rejects.toBeInstanceOf(ApiError);
    expect(calls).toEqual([
      "GET http://hub/api/github/repos ",
      "GET http://hub/api/github/issues?repo=acme%2Fmy%20repo ",
      "DELETE http://hub/api/hosts/old%20box ",
      'POST http://hub/api/dispatch {"action":"start","repo":"acme/widget","issue":12,"agent":"codex"}',
    ]);
  });

  test("answers checked at the door: what doesn't belong is left out, an answer it can't read throws", async () => {
    const answers: Record<string, unknown> = {
      "/api/github": {connected: true, slug: "app", installations: [{id: 1, account: "acme"}, {id: 2}, "junk"]},
      "/api/github/repos": {repos: [{full_name: "acme/widget"}, {name: "no full name"}, null]},
      "/api/github/issues": {issues: [{number: 3, title: "Fix"}, {title: "no number"}]},
      "/api/dispatch": {created: true},
    };
    const api = createDispatchAPI("", async (url) => new Response(JSON.stringify(answers[url.split("?")[0]])));
    expect((await api.github()).installations?.map((i) => i.account)).toEqual(["acme"]);
    expect((await api.repos()).map((r) => r.full_name)).toEqual(["acme/widget"]);
    expect((await api.issues("acme/widget")).map((i) => i.number)).toEqual([3]);
    // No job: not a dispatch's answer.
    const odd = api.dispatch({action: "stop", repo: "acme/widget", issue: 3});
    await expect(odd).rejects.toThrow("The hub's answer to /api/dispatch isn't one the page can read.");
    await expect(odd).rejects.toBeInstanceOf(ApiError);
    answers["/api/github"] = {slug: "no connected"};
    await expect(api.github()).rejects.toThrow("isn't one the page can read");
    answers["/api/github/issues"] = {issue: {number: 24, title: "New"}, job: {key: ""}};
    expect(await api.createIssue({repo: "acme/widget", title: "New", body: ""})).toMatchObject({issue: {number: 24, title: "New"}, job: undefined});
  });

  test("the hub's sign-in error, which has error and no message", async () => {
    const api = createDispatchAPI("", async () => new Response(JSON.stringify({error: "sign in to the hub"}), {status: 401}));
    await expect(api.github()).rejects.toThrow("sign in to the hub");
  });

  test("a hub that doesn't answer", async () => {
    const api = createDispatchAPI("", async () => {
      throw new TypeError("offline");
    });
    await expect(api.github()).rejects.toThrow("The hub didn't answer.");
  });
});

describe("the answers to the page's actions on the board", () => {
  const at = (minute: number) => `2026-11-08T10:${String(minute).padStart(2, "0")}:00Z`;
  const answer = job({state: "stopped", updated_at: at(5)});
  const answers = new Map([[answer.key, answer]]);

  test("an answer stands in for the stream's job until the stream has it as new", () => {
    const late = job({state: "working", updated_at: at(4)});
    expect(withAnswers([late], answers)).toEqual([answer]);
    expect(pendingAnswers(answers, [late])).toBe(answers);
    // As new, or newer: the stream's.
    const caught = job({state: "stopped", updated_at: at(5)});
    expect(withAnswers([caught], answers)).toEqual([caught]);
    expect(pendingAnswers(answers, [caught]).size).toBe(0);
    const newer = job({state: "starting", updated_at: at(6)});
    expect(withAnswers([newer], answers)).toEqual([newer]);
  });

  test("a job the stream hasn't sent yet comes first; the others keep their place", () => {
    const other = job({key: "acme/widget#13", issue: 13});
    expect(withAnswers([other], answers)).toEqual([answer, other]);
    expect(withAnswers([other], new Map())).toEqual([other]);
  });

  test("an answer without a time it changed gives way to the stream's job", () => {
    const odd = job({updated_at: ""});
    expect(pendingAnswers(new Map([[odd.key, odd]]), [job({})]).size).toBe(0);
  });
});

describe("rowJobs", () => {
  test("each job by the AgentAPIs that worked on it, as the rows' chips show it", () => {
    const jobs = rowJobs([job({runs: [{instance_id: "pve~acme~widget~12~1"} as DispatchRun], pr_url: "https://github.com/acme/widget/pull/14"})]);
    const shown: RowJob = {key: "acme/widget#12", state: "working", pr_url: "https://github.com/acme/widget/pull/14"};
    expect(Object.fromEntries(jobs)).toEqual({"pve~acme~widget~12~1": shown, "pve~acme~widget~12": shown});
  });

  test("the same map while the chips show the same", () => {
    const before = rowJobs([job({})]);
    // Another event of the dispatch: new objects, a new cost, the same chip.
    expect(rowJobs([job({updated_at: "2026-11-08T10:09:00Z", round: 2})], before)).toBe(before);
    expect(rowJobs([job({state: "review"})], before)).not.toBe(before);
    expect(rowJobs([job({pr_url: "https://github.com/acme/widget/pull/14"})], before)).not.toBe(before);
    expect(rowJobs([job({}), job({key: "acme/widget#13", issue: 13, instance_id: "pve~acme~widget~13"})], before)).not.toBe(before);
    expect(rowJobs([], before).size).toBe(0);
    expect(rowJobs([], new Map())).toEqual(new Map());
  });
});
