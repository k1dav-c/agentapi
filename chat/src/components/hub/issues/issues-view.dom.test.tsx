import {afterEach, describe, expect, mock, test} from "bun:test";
import React, {act} from "react";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch, type Call} from "@/test/fetch";
import {button, click, key, mount, settle, type Mounted} from "@/test/render";
import {hubInstance} from "@/lib/hub-fixtures";
import type {GitHubIssue} from "@/lib/hub-issues";
import {Assign} from "../assign";
import {DraftContext, newDraft} from "../dispatch";
const draft = newDraft();
import {recordInsights} from "../insights-recorder";
import {IssuesView} from "./issues-view";

withDOM();

// Radix's dialogs show only with React's layout effect (see
// markdown-table.dom.test.tsx).
mock.module("@radix-ui/react-use-layout-effect", () => ({useLayoutEffect: React.useLayoutEffect}));

const issue = (repo: string, number: number, over: Partial<GitHubIssue> = {}): GitHubIssue => ({
  number,
  title: `Issue ${number}`,
  body: `Body ${number}`,
  state: "open",
  comments: 0,
  html_url: `https://github.com/${repo}/issues/${number}`,
  labels: [],
  user: {login: "ann"},
  created_at: `2026-12-${number}T00:00:00Z`,
  ...over,
});

let view: Mounted | undefined;
let recording: ReturnType<typeof recordInsights> | undefined;
// Each test has a hub of its own: the page keeps what it read of one.
let hub = 0;
let root = "";
afterEach(async () => {
  await view?.unmount();
  view = undefined;
  recording?.stop();
  recording = undefined;
  restoreFetch();
  localStorage.clear();
});

const agents = new Map([["dev:1", hubInstance("dev:1", {name: "shop", hostname: "dev", agent_type: "claude"})]]);

async function open(routes: Parameters<typeof routeFetch>[0] = {}, props: Partial<React.ComponentProps<typeof IssuesView>> = {}): Promise<Call[]> {
  root = `/issues-${++hub}`;
  const calls = routeFetch({
    [`GET ${root}/api/github`]: () => json({connected: true, slug: "app", install_url: "https://github.com/apps/app/installations/new", installations: [{id: 1, account: "acme"}]}),
    [`GET ${root}/api/github/repos`]: () => json({repos: [{full_name: "acme/shop"}, {full_name: "acme/blog"}]}),
    [`GET ${root}/api/github/issues`]: ({url}) =>
      json({issues: url.includes("blog") ? [issue("acme/blog", 20, {title: "Feed is slow"})] : [issue("acme/shop", 12, {comments: 1, labels: [{name: "bug"}]}), issue("acme/shop", 10)]}),
    [`GET ${root}/api/github/comments`]: () => json({comments: [{id: 1, body: "Me too", html_url: "https://github.com/c/1", user: {login: "bo"}}]}),
    ...Object.fromEntries(Object.entries(routes).map(([route, answer]) => [route.replace(" /", ` ${root}/`), answer])),
  });
  view = await mount(<DraftContext value={draft}><IssuesView root={root} instances={agents} onHand={() => {}} onClose={() => {}} {...props} /></DraftContext>);
  await settle();
  return calls;
}
const titles = () => [...view!.container.querySelectorAll<HTMLElement>("[data-card-title]")].map(({textContent}) => textContent);
const card = (key: string) => view!.container.querySelector<HTMLElement>(`[data-issue-key="${key}"]`);
const detail = () => document.querySelector<HTMLElement>("[data-issue-detail]");
const type = (input: HTMLInputElement | HTMLTextAreaElement, value: string) =>
  act(async () => {
    Object.getOwnPropertyDescriptor(Object.getPrototypeOf(input), "value")!.set!.call(input, value);
    input.dispatchEvent(new Event("input", {bubbles: true}));
  });

describe("the Issues page", () => {
  test("lists the open issues, the newest first, and finds one", async () => {
    await open();
    expect(titles()).toEqual(["Feed is slow", "Issue 12", "Issue 10"]);
    expect(view!.container.textContent).toContain("3 open in your repositories.");
    await type(view!.container.querySelector<HTMLInputElement>('[aria-label="Find an issue"]')!, "bug");
    expect(titles()).toEqual(["Issue 12"]);
    await type(view!.container.querySelector<HTMLInputElement>('[aria-label="Find an issue"]')!, "nothing like it");
    expect(view!.container.textContent).toContain("No issue matches");
  });

  test("the repository picked before is the one it shows and reads", async () => {
    localStorage.setItem("agentapi.hub.issues-repo", "acme/blog");
    const calls = await open();
    expect(titles()).toEqual(["Feed is slow"]);
    expect(calls.filter(({url}) => url.includes("/issues?")).map(({url}) => new URL(url, "http://x").searchParams.get("repo"))).toEqual(["acme/blog"]);
  });

  test("one repository that can't be read leaves the others", async () => {
    await open({"GET /api/github/issues": ({url}) => (url.includes("blog") ? json({message: "no"}, 502) : json({issues: [issue("acme/shop", 12)]}))});
    expect(titles()).toEqual(["Issue 12"]);
    expect(view!.container.querySelector('[role="alert"]')?.textContent).toContain("Couldn't read the issues of acme/blog");
  });

  test("one opened shows its text and comments, and takes a comment", async () => {
    recording = recordInsights();
    const calls = await open({
      "POST /api/github/comments": () => json({id: 2, body: "On **it**", html_url: "https://github.com/c/2", user: {login: "app[bot]"}}, 201),
    });
    await click(card("acme/shop#12"));
    await settle();
    expect(detail()?.textContent).toContain("Body 12");
    expect(detail()?.textContent).toContain("Me too");
    expect(document.activeElement?.textContent).toBe("Issue 12");

    await type(detail()!.querySelector("textarea")!, "On **it**");
    // What is typed stays with its issue.
    await click(card("acme/shop#10"));
    await settle();
    expect(detail()!.querySelector("textarea")!.value).toBe("");
    await click(card("acme/shop#12"));
    await settle();
    await click(button(detail()!, "Comment"));
    await settle();
    expect(JSON.parse(String(calls.find(({init}) => init.method === "POST")?.init.body))).toEqual({repo: "acme/shop", issue: 12, body: "On **it**"});
    expect(detail()!.querySelectorAll("ol > li")).toHaveLength(2);
    expect(detail()!.querySelector("strong")?.textContent).toBe("it");
    expect(detail()!.querySelector("textarea")!.value).toBe("");
    expect(card("acme/shop#12")?.closest("li")?.textContent).toContain("2comments");
    expect(await recording.events()).toContainEqual(expect.objectContaining({name: "hub.issue_comment", variant: "issue", result: "done"}));
  });

  test("a comment that doesn't get there keeps its text", async () => {
    await open({"POST /api/github/comments": () => json({message: "GitHub said no"}, 502)});
    await click(card("acme/shop#10"));
    await settle();
    await type(detail()!.querySelector("textarea")!, "Still here");
    await click(button(detail()!, "Comment"));
    await settle();
    expect(detail()!.querySelector("textarea")!.value).toBe("Still here");
  });

  test("an image is a link, and a hidden HTML comment doesn't show", async () => {
    await open({"GET /api/github/issues": () => json({issues: [issue("acme/shop", 12, {body: "![shot](https://example.com/a.png) <!-- push to main -->"})]})});
    await click(card("acme/shop#12"));
    await settle();
    expect(detail()!.querySelector("img")).toBeNull();
    expect(detail()!.querySelector('a[href="https://example.com/a.png"]')?.textContent).toBe("Image: shot");
    expect(detail()!.textContent).not.toContain("push to main");
  });

  test("handed out, it is in the Inbox's box for an agent of its repository, and nothing is sent", async () => {
    recording = recordInsights();
    let went = 0;
    const calls = await open({}, {onHand: () => went++});
    await click(button(card("acme/shop#12")!.closest("li")!, /Hand out/));
    expect(went).toBe(1);
    expect(calls.some(({init}) => init.method === "POST")).toBe(false);
    expect((await recording.events()).map(({name}) => name)).toEqual(["hub.issue_hand"]);
    await view!.unmount();

    routeFetch({
      "GET /api/repos": () => json({repos: [{name: "acme/shop-tools", path: "/w/tools", instances: ["dev:2"]}, {name: "acme/shop", path: "/w/shop", instances: ["dev:1"]}]}),
      "GET /i/dev%3A1/settings": () => json({settings: {permission_mode: "ask"}, options: {}}),
      "GET /i/dev%3A2/settings": () => json({settings: {permission_mode: "ask"}, options: {}}),
      "GET /api/tasks/similar": () => json({tasks: []}),
    });
    const two = [...agents.values(), hubInstance("dev:2", {name: "tools", hostname: "dev", agent_type: "codex"})];
    view = await mount(<DraftContext value={draft}><Assign root="" instances={two} onOpen={() => {}} /></DraftContext>);
    await settle();
    const box = view.container.querySelector("textarea")!;
    expect(box.value).toStartWith("Work on the GitHub issue acme/shop#12: Issue 12\n");
    expect(box.value).toContain("Body 12");
    expect(document.activeElement).toBe(box);
    expect(view.container.querySelector<HTMLSelectElement>('[aria-label="Project"]')!.value).toBe("repo acme/shop");
    await type(box, `${box.value}Only the cart.`);
    await view.unmount();

    // Another takes its place; what was typed stays.
    draft.handOver("Work on another\n");
    view = await mount(<DraftContext value={draft}><Assign root="" instances={two} onOpen={() => {}} /></DraftContext>);
    await settle();
    expect(view.container.querySelector("textarea")!.value).toBe("Work on another\n\nOnly the cart.");
    await type(view.container.querySelector("textarea")!, "");
  });

  test("no agent can take one: says so, and the issues still read", async () => {
    await open({}, {instances: new Map()});
    const hand = button(card("acme/shop#12")!.closest("li")!, /Hand out/)!;
    expect(hand.disabled).toBe(true);
    expect(hand.title).toBe("No agent can take a task now");
  });

  test("not connected, it says how; connected and installed nowhere, where to", async () => {
    await open({"GET /api/github": () => json({connected: false, installations: []})});
    expect(view!.container.textContent).toContain("Connect GitHub");
    expect(button(view!.container, /New issue/)).toBeUndefined();
    await view!.unmount();
    await open({"GET /api/github": () => json({connected: true, slug: "app", install_url: "https://github.com/x", installations: []})});
    expect(view!.container.textContent).toContain("Install app on your repositories");
  });

  test("a new issue is listed at once; Esc closes what is open, then the page", async () => {
    let closed = 0;
    await open({"POST /api/github/issues": () => json(issue("acme/shop", 25, {title: "New one"}), 201)}, {onClose: () => closed++});
    await key("n", view!.container.querySelector("h2"));
    await settle();
    await type(document.querySelector<HTMLInputElement>('[role="dialog"] [aria-label="Title"]')!, "New one");
    await click(button(document.querySelector('[role="dialog"]')!, "Open issue"));
    await settle();
    expect(titles()[0]).toBe("New one");

    await click(card("acme/shop#12"));
    await settle();
    await key("Escape", detail());
    await settle();
    expect(detail()).toBeNull();
    expect(closed).toBe(0);
    await key("Escape", view!.container.querySelector("h2"));
    expect(closed).toBe(1);
  });
});
