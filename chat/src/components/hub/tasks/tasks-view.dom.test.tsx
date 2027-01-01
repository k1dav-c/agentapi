import {afterEach, describe, expect, jest, mock, spyOn, test} from "bun:test";
import React, {act} from "react";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch, type Call} from "@/test/fetch";
import {button, click, key, mount, settle, type Mounted} from "@/test/render";
import type {HubInstance} from "@/lib/hub";
import type {TaskDetail, TaskSummary} from "@/lib/hub-tasks";
import {recordInsights} from "../insights-recorder";
import {HubLiveContext, type HubLive} from "../live";
import {TasksSettings} from "./tasks-settings";
import {TasksView} from "./tasks-view";

withDOM();

// Radix's dialogs show only with React's layout effect (see
// issues-view.dom.test.tsx).
mock.module("@radix-ui/react-use-layout-effect", () => ({useLayoutEffect: React.useLayoutEffect}));

const task = (id: string, over: Partial<TaskSummary> = {}): TaskSummary => ({
  id,
  scope: "personal",
  instance: "dev-a:3284",
  instance_name: "shop",
  machine: "dev-a",
  agent: "claude",
  directory: "/work/shop",
  message_id: 7,
  status: "completed",
  started_at: "2026-12-28T09:00:00Z",
  ended_at: "2026-12-28T09:01:30Z",
  prompt: `Ask ${id}`,
  excerpt: `Answer ${id}`,
  ...over,
});
const whole = (summary: TaskSummary, over: Partial<TaskDetail> = {}): TaskDetail => ({
  ...summary,
  reply: `**Answer** ${summary.id}, in full`,
  events: [{at: summary.started_at, action: "started", actor: "dev-a:3284"}],
  ...over,
});
const review = (verdict: "accepted" | "redo", note?: string) => ({verdict, at: "2026-12-28T10:00:00Z", ...(note && {note})});

const agent = (connection: HubInstance["connection"]) => new Map([["dev-a:3284", {id: "dev-a:3284", connection} as HubInstance]]);
const gone = agent("unreachable");
let view: Mounted | undefined;
let recording: ReturnType<typeof recordInsights> | undefined;
afterEach(async () => {
  await view?.unmount();
  view = undefined;
  recording?.stop();
  recording = undefined;
  restoreFetch();
});

const shown: unknown[][] = [];
const page = (live: HubLive = {tasks: 0}, enabled = true, instances = gone, hidden = false) => (
  <HubLiveContext.Provider value={live}>
    <TasksView root="/hub" instances={instances} enabled={enabled} hidden={hidden} onClose={() => {}} onOpenTask={(...args) => shown.push(args)} onSettings={() => {}} />
  </HubLiveContext.Provider>
);
const open = async (id: string) => {
  await click(document.querySelector(`[data-task-open="${id}"]`));
  await settle();
};
const panel = () => document.querySelector<HTMLElement>("[data-task-panel]");
const typeIn = (input: HTMLInputElement, value: string) =>
  act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
    input.dispatchEvent(new Event("input", {bubbles: true}));
  });
const queries = (calls: Call[]) => calls.filter(({url}) => url.includes("/api/tasks?")).map(({url}) => Object.fromEntries(new URL(url, "http://x").searchParams));

describe("the Tasks page", () => {
  test("lists the cards, a deleted one as its time only, and one whose agent went as cut off", async () => {
    routeFetch({
      "/hub/api/tasks": () =>
        json({
          enabled: true,
          has_more: false,
          tasks: [task("a", {cost: {usd: 0.42, calls: 1, tokens: {input: 1, output: 1, cache_read: 0, cache_write: 0}}}), task("b", {status: "running", gone: true, ended_at: undefined}), {id: "c", scope: "personal", started_at: "2026-12-28T08:00:00Z", prompt: "", deleted_at: "2026-12-28T09:30:00Z"}],
        }),
    });
    view = await mount(page());
    await settle();
    const text = view.container.textContent!;
    expect(text).toContain("Ask a");
    expect(text).toContain("Answer a");
    expect(text).toContain("$0.42");
    expect(text).toContain("Cut off");
    expect(view.container.querySelectorAll("[data-task-deleted]")).toHaveLength(1);
    expect(view.container.querySelectorAll("[data-task-open]")).toHaveLength(2);
  });

  test("searches after a pause, filters, and reads again as cards change", async () => {
    recording = recordInsights();
    const calls = routeFetch({"/hub/api/tasks": () => json({enabled: true, has_more: true, tasks: [task("a")]})});
    view = await mount(page());
    await settle();
    await typeIn(view.container.querySelector<HTMLInputElement>("input[type=search]")!, "登入 ");
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)));
    await click(button(view.container, "Failed"));
    await settle();
    await click(button(view.container, "Show more"));
    await settle();
    await view.rerender(page({tasks: 1}));
    await settle();
    expect(queries(calls)).toEqual([
      {limit: "50", offset: "0", stacked: "true"},
      {limit: "50", offset: "0", q: "登入"},
      {limit: "50", offset: "0", q: "登入", status: "failed"},
      {limit: "100", offset: "0", q: "登入", status: "failed"},
      {limit: "100", offset: "0", q: "登入", status: "failed"},
    ]);
    // What was searched for isn't tracked.
    expect(JSON.stringify(await recording.events())).not.toContain("登入");
    expect((await recording.events()).map(({name, variant}) => [name, variant])).toEqual([
      ["hub.tasks_search", "text"],
      ["hub.tasks_search", "status"],
    ]);
  });

  test("another verdict from the list keeps the note", async () => {
    const calls = routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [task("a", {review: review("accepted", "ship it")})]}),
      "POST /hub/api/tasks/a/review": () => json(whole(task("a", {review: review("redo", "ship it")}))),
    });
    view = await mount(page());
    await settle();
    await click(button(view.container, "Needs redo"));
    const posted = calls.find(({init}) => init.method === "POST");
    expect(JSON.parse(String(posted?.init.body))).toEqual({verdict: "redo", note: "ship it"});
  });

  test("Needs redo asks what to change, sends it to the agent and keeps it as the note", async () => {
    const calls = routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [task("a", {session_id: "s1"})]}),
      "GET /hub/i/dev-a%3A3284/status": () => json({status: "stable", agent_type: "claude", agent_session_id: "s1"}),
      "POST /hub/api/tasks": () => json(whole(task("q", {status: "queued", redo_of: "a"})), 201),
      "POST /hub/i/dev-a%3A3284/message": () => json({ok: true, queued: false}),
      "POST /hub/api/tasks/a/review": () => json(whole(task("a", {session_id: "s1", review: review("redo", "Use tenths")}))),
    });
    view = await mount(page({tasks: 0}, true, agent("connected")));
    await settle();
    await click(button(view.container, "Needs redo"));
    await settle();
    // Nothing yet but the question.
    expect(calls.some(({init}) => init.method === "POST")).toBe(false);
    const field = view.container.querySelector<HTMLTextAreaElement>('textarea[aria-label="What shop should change"]')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(field, "Use tenths");
      field.dispatchEvent(new Event("input", {bubbles: true}));
    });
    await click(button(view.container, "Send back"));
    await settle();
    expect(calls.filter(({init}) => init.method === "POST").map(({init}) => JSON.parse(String(init.body)))).toEqual([
      {instance: "dev-a:3284", prompt: "Use tenths", redo_of: "a"},
      {content: "Use tenths", type: "user"},
      {verdict: "redo", note: "Use tenths"},
    ]);
    expect(view.container.querySelector("textarea")).toBeNull();
  });

  test("Needs redo only keeps the verdict when the agent has another conversation open", async () => {
    const calls = routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [task("a", {session_id: "s1"})]}),
      "GET /hub/i/dev-a%3A3284/status": () => json({status: "stable", agent_type: "claude", agent_session_id: "s2"}),
      "POST /hub/api/tasks/a/review": () => json(whole(task("a", {session_id: "s1", review: review("redo")}))),
    });
    view = await mount(page({tasks: 0}, true, agent("connected")));
    await settle();
    await click(button(view.container, "Needs redo"));
    await settle();
    expect(calls.filter(({init}) => init.method === "POST").map(({url}) => url)).toEqual(["/hub/api/tasks/a/review"]);
    expect(view.container.querySelector("textarea")).toBeNull();
  });

  test("a click reviews a card in the list, and another takes it back", async () => {
    let now = task("a");
    const calls = routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [now]}),
      "POST /hub/api/tasks/a/review": ({init}) => {
        const {verdict} = JSON.parse(String(init.body));
        now = {...now, review: verdict ? review(verdict) : undefined};
        return json(whole(now));
      },
    });
    view = await mount(page());
    await settle();
    const accept = () => button(view!.container, "Accepted") ?? button(view!.container, "Accept");
    await click(accept());
    await settle();
    expect(accept()?.getAttribute("aria-pressed")).toBe("true");
    await click(accept());
    await settle();
    expect(accept()?.getAttribute("aria-pressed")).toBe("false");
    expect(calls.filter(({init}) => init.method === "POST").map(({init}) => JSON.parse(String(init.body)).verdict)).toEqual(["accepted", ""]);
    expect(panel()).toBeNull();
  });

  test("a card opened shows whole: its reply, its note, and the way to its conversation", async () => {
    shown.length = 0;
    const calls = routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [task("a", {review: review("redo", "try again")})]}),
      "GET /hub/api/tasks/a": () => json(whole(task("a", {review: review("redo", "try again")}))),
      "POST /hub/api/tasks/a/review": () => json(whole(task("a", {review: review("redo", "try once more")}))),
    });
    view = await mount(page());
    await settle();
    await open("a");
    expect(panel()?.querySelector("strong")?.textContent).toBe("Answer");
    const note = panel()!.querySelector<HTMLInputElement>("form input")!;
    expect(note.value).toBe("try again");
    await typeIn(note, "try once more");
    await click(button(panel()!, "Save"));
    await settle();
    const posted = calls.find(({init}) => init.method === "POST");
    expect(JSON.parse(String(posted?.init.body))).toEqual({verdict: "redo", note: "try once more"});
    await click(button(panel()!, "Show in chat"));
    expect(shown).toEqual([["dev-a:3284", 7, "2026-12-28T09:00:00Z"]]);
    await key("Escape", panel());
    await settle();
    expect(panel()).toBeNull();
  });

  test("a card accepted while open closes after 10 seconds, unless something is done in it", async () => {
    let accepted = false;
    const now = () => task("a", accepted ? {review: review("accepted")} : {});
    routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [now()]}),
      "GET /hub/api/tasks/a": () => json(whole(now())),
      "POST /hub/api/tasks/a/review": ({init}) => {
        accepted = JSON.parse(String(init.body)).verdict === "accepted";
        return json(whole(now()));
      },
    });
    view = await mount(page());
    await settle();
    await open("a");
    const closing = () => !!panel()?.querySelector("[data-task-closing]");
    const pass = (ms: number) => act(async () => void jest.advanceTimersByTime(ms));
    jest.useFakeTimers();
    try {
      await click(button(panel()!, "Accept"));
      await settle();
      expect(closing()).toBe(true);
      await click(button(panel()!, "Keep open"));
      expect(closing()).toBe(false);
      await pass(15_000);
      expect(!!panel()).toBe(true);
      // Taken back: it stays too. Accepted again, anything done in it keeps it.
      await click(button(panel()!, "Accepted"));
      await settle();
      expect(closing()).toBe(false);
      await click(button(panel()!, "Accept"));
      await settle();
      expect(closing()).toBe(true);
      await key("Tab", panel()!.querySelector("form input"));
      expect(closing()).toBe(false);
      await click(button(panel()!, "Accepted"));
      await settle();
      await click(button(panel()!, "Accept"));
      await settle();
      await pass(9_000);
      expect(!!panel()).toBe(true);
      await pass(1_000);
      expect(!!panel()).toBe(false);
    } finally {
      jest.useRealTimers();
    }
  });

  test("on a phone its sheet goes while an agent is open over the page, and is back with it", async () => {
    const phone = spyOn(window, "matchMedia").mockImplementation((media) => Object.assign(new EventTarget(), {matches: false, media}) as MediaQueryList);
    routeFetch({
      "/hub/api/tasks/a": () => json(whole(task("a"))),
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [task("a")]}),
    });
    view = await mount(page());
    await settle();
    await open("a");
    expect(!!panel()?.closest("[role=dialog]")).toBe(true);
    await view.rerender(page({tasks: 0}, true, gone, true));
    await settle();
    expect(!!panel()).toBe(false);
    await view.rerender(page());
    await settle();
    expect(panel()?.textContent).toContain("Ask a");
    phone.mockRestore();
  });

  test("a task about an issue comments on it, its reply to edit first", async () => {
    recording = recordInsights();
    const about = task("a", {prompt: "Work on the GitHub issue acme/shop#12: Rounding\nhttps://github.com/acme/shop/issues/12\n"});
    const calls = routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [about, task("b")]}),
      "GET /hub/api/tasks/a": () => json(whole(about, {reply: "Rounds half up now."})),
      "GET /hub/api/tasks/b": () => json(whole(task("b"))),
      "GET /hub/api/github": () => json({connected: true, slug: "app", installations: [{id: 1, account: "acme"}]}),
      "GET /hub/api/github/repos": () => json({repos: [{full_name: "acme/shop"}]}),
      "POST /hub/api/github/comments": () => json({id: 9, body: "Fixed.", html_url: "https://github.com/acme/shop/issues/12#issuecomment-9", user: {login: "app[bot]"}}, 201),
    });
    view = await mount(page());
    await settle();
    await open("b");
    expect(panel()?.querySelector('[aria-label="The issue"]')).toBeNull();
    await open("a");
    await click(button(panel()!, /Comment with the reply/));
    const box = panel()!.querySelector<HTMLTextAreaElement>("textarea")!;
    expect(box.value).toBe("Rounds half up now.");
    expect(calls.some(({init}) => init.method === "POST")).toBe(false);
    await click(button(panel()!, "Comment"));
    await settle();
    expect(JSON.parse(String(calls.find(({init}) => init.method === "POST")?.init.body))).toEqual({repo: "acme/shop", issue: 12, body: "Rounds half up now."});
    expect(panel()!.querySelector("textarea")).toBeNull();
    expect(await recording.events()).toContainEqual(expect.objectContaining({name: "hub.issue_comment", variant: "task", result: "done"}));
  });

  test("deleting asks first, and leaves when it was deleted", async () => {
    const deleted: TaskDetail = {id: "a", scope: "personal", message_id: 0, started_at: "2026-12-28T09:00:00Z", prompt: "", deleted_at: "2026-12-28T11:00:00Z", events: [{at: "2026-12-28T11:00:00Z", action: "deleted", actor: "owner"}]};
    const calls = routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [task("a")]}),
      "GET /hub/api/tasks/a": () => json(whole(task("a"))),
      "DELETE /hub/api/tasks/a": () => json(deleted),
    });
    view = await mount(page());
    await settle();
    await open("a");
    await click(button(panel()!, "Delete…"));
    expect(calls.some(({init}) => init.method === "DELETE")).toBe(false);
    expect(panel()!.textContent).toContain("Backups keep it for about a month");
    await click(button(panel()!, "Delete"));
    await settle();
    expect(panel()).toBeNull();
    expect(view.container.querySelectorAll("[data-task-deleted]")).toHaveLength(1);
    expect(view.container.textContent).not.toContain("Ask a");
  });

  test("handed-out tasks have a filter; one queued can be withdrawn from its agent, not reviewed", async () => {
    recording = recordInsights();
    let tasks = [task("q", {status: "queued", ended_at: undefined, excerpt: undefined, prompt: "Go"})];
    const calls = routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks}),
      "GET /hub/api/tasks/q": () => json(whole(tasks[0], {reply: undefined})),
      "GET /hub/i/dev-a%3A3284/queue": () => json({messages: [{id: 4, content: "Go on"}, {id: 5, content: "Go"}]}),
      "DELETE /hub/i/dev-a%3A3284/queue/5": () => json({ok: true}),
      "DELETE /hub/api/tasks/q": () => {
        tasks = [];
        return new Response(null, {status: 204});
      },
    });
    view = await mount(page({tasks: 0}, true, agent("connected")));
    await settle();
    await click(button(view.container, "Handed out"));
    await settle();
    expect(queries(calls).at(-1)).toEqual({limit: "50", offset: "0", latest: "true", handed: "open"});
    expect((await recording.events()).map(({name, variant}) => [name, variant])).toEqual([["hub.tasks_search", "handed"]]);
    expect(view.container.textContent).toContain("In its agent's queue");
    expect(button(view.container, "Accept")).toBeUndefined();
    await open("q");
    expect(button(panel()!, "Show in chat")).toBeUndefined();
    await click(button(panel()!, "Withdraw…"));
    await click(button(panel()!, "Withdraw"));
    await settle();
    expect(calls.filter(({init}) => init.method === "DELETE").map(({url}) => url)).toEqual(["/hub/i/dev-a%3A3284/queue/5", "/hub/api/tasks/q"]);
    expect(panel()).toBeNull();
    expect(view.container.textContent).toContain("Nothing handed out waits");
  });

  test("one no longer in the queue isn't withdrawn, and one its agent doesn't have says so", async () => {
    let gone = false;
    const queued = () => task("q", {status: "queued", gone, ended_at: undefined, prompt: "Go"});
    const calls = routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [queued()]}),
      "GET /hub/api/tasks/q": () => json(whole(queued())),
      "GET /hub/i/dev-a%3A3284/queue": () => json({messages: []}),
      "DELETE /hub/api/tasks/q": () => new Response(null, {status: 204}),
    });
    view = await mount(page({tasks: 0}, true, agent("connected")));
    await settle();
    await open("q");
    await click(button(panel()!, "Withdraw…"));
    await click(button(panel()!, "Withdraw"));
    await settle();
    expect(calls.some(({init}) => init.method === "DELETE")).toBe(false);
    gone = true;
    await view.rerender(page({tasks: 1}, true, agent("connected")));
    await settle();
    expect(view.container.textContent).toContain("Not started");
    await click(button(panel()!, "Withdraw"));
    await settle();
    expect(calls.filter(({init}) => init.method === "DELETE").map(({url}) => url)).toEqual(["/hub/api/tasks/q"]);
  });

  test("a queued card open becomes the task's once it starts", async () => {
    let now = task("q", {status: "queued", ended_at: undefined, prompt: "Go"});
    routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [now]}),
      "GET /hub/api/tasks/q": () => json(whole(now)),
      "GET /hub/api/tasks/a": () => json(whole(now)),
    });
    view = await mount(page());
    await settle();
    await open("q");
    now = task("a", {status: "completed", prompt: "Go"});
    await view.rerender(page({tasks: 1}));
    await settle();
    expect(panel()?.textContent).toContain("Completed");
    expect(document.querySelector('[data-task-open="a"]')?.getAttribute("aria-current")).toBe("true");
  });

  test("a task done again is one card with its rounds and what they cost; a running one says it waits for you", async () => {
    const rounds = [
      {id: "a", status: "completed", prompt: "Fix the login", started_at: "2026-12-28T09:00:00Z", review: review("redo", "The test too"), usd: 0.25},
      {id: "b", status: "running", prompt: "The test too", started_at: "2026-12-28T09:10:00Z", usd: 0.5},
    ] as TaskSummary["rounds"];
    const last = task("b", {status: "running", ended_at: undefined, prompt: "The test too", redo_of: "a", rounds});
    routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [last]}),
      "GET /hub/api/tasks/b": () => json(whole(last)),
      "GET /hub/api/tasks/a": () => json(whole(task("a", {prompt: "Fix the login", rounds, review: review("redo", "The test too")}))),
    });
    const asks = new Map([["dev-a:3284", {id: "dev-a:3284", connection: "connected", state: "needs-you", summary: {task: {id: 7}}} as unknown as HubInstance]]);
    view = await mount(page({tasks: 0}, true, asks));
    await settle();
    const text = view.container.textContent!;
    expect(document.querySelector("[data-task-open]")?.textContent).toContain("Fix the login");
    expect(document.querySelector("[data-task-redo]")?.textContent).toBe("Then: The test too");
    expect(text).toContain("Round 2 of 2");
    expect(text).toContain("$0.75 in all");
    expect(text).toContain("Waits for your answer");
    await open("b");
    const list = panel()!.querySelectorAll<HTMLButtonElement>('section[aria-label="Rounds"] button');
    expect(list).toHaveLength(2);
    expect(list[0].textContent).toContain("Needs redo");
    await click(list[0]);
    await settle();
    expect(panel()?.querySelector('section[aria-label="What was asked"]')?.textContent).toContain("Fix the login");
  });

  test("an agent's earlier tasks are under its newest, and open in place", async () => {
    const earlier = {count: 12, failed: 1, to_review: 2};
    const other = task("z", {instance: "dev-b:3284", instance_name: "docs", machine: "dev-b"});
    const under = Array.from({length: 12}, (_, i) => task(`e${i}`, i === 0 ? {review: review("accepted", "ship it")} : {}));
    const calls = routeFetch({
      "/hub/api/tasks": ({url}) =>
        new URL(url, "http://x").searchParams.has("instance")
          ? json({enabled: true, has_more: false, tasks: [task("q", {status: "queued"}), task("r", {status: "running", ended_at: undefined}), ...under]})
          : json({enabled: true, has_more: false, tasks: [task("q", {status: "queued", earlier}), other, task("r", {status: "running", ended_at: undefined})]}),
      "GET /hub/api/tasks/e0": () => json(whole(under[0])),
      "POST /hub/api/tasks/e0/review": () => json(whole(task("e0", {review: review("redo", "ship it")}))),
    });
    view = await mount(page());
    await settle();
    const ids = () => [...view!.container.querySelectorAll("[data-task-open]")].map((card) => card.getAttribute("data-task-open"));
    // The running one stays in sight, with its agent's.
    expect(ids()).toEqual(["q", "r", "z"]);
    expect(view.container.querySelectorAll("[data-earlier]")).toHaveLength(1);
    const fold = view.container.querySelector<HTMLButtonElement>("[data-earlier] button")!;
    expect(fold.textContent).toBe("12 earlier· 2 to review· 1 failed");
    expect(fold.getAttribute("aria-expanded")).toBe("false");
    await click(fold);
    await settle();
    expect(queries(calls).at(-1)).toEqual({limit: "12", offset: "0", latest: "true", instance: "dev-a:3284"});
    expect(ids()).toEqual(["q", "r", ...under.slice(0, 10).map(({id}) => id), "z"]);
    await click(button(view.container, "Show 2 more"));
    await settle();
    expect(ids()).toHaveLength(15);
    // One of them opens as any card, and keeps its note with another verdict.
    await open("e0");
    expect(panel()?.textContent).toContain("Ask e0");
    expect(panel()!.querySelector<HTMLInputElement>("form input")!.value).toBe("ship it");
    await click(button(panel()!, "Needs redo"));
    await settle();
    expect(JSON.parse(String(calls.find(({init}) => init.method === "POST")?.init.body))).toEqual({verdict: "redo", note: "ship it"});
    // A filter shows each on its own.
    await click(button(view.container, "Completed"));
    await settle();
    expect(view.container.querySelectorAll("[data-earlier]")).toHaveLength(0);
  });

  test("the overview says what runs, waits and ended, and leads to those tasks", async () => {
    const day = (date: string, over = {}) => ({date, completed: 0, failed: 0, limited: 0, seconds: 0, usd: 0, ...over});
    const calls = routeFetch({
      "/hub/api/tasks": () => json({enabled: true, has_more: false, tasks: [task("a")]}),
      "/hub/api/tasks/overview": () => json({running: 2, to_review: 3, days: [day("2026-12-27", {completed: 4, usd: 1}), day("2026-12-28", {completed: 5, failed: 1, limited: 1, seconds: 5400, usd: 2.5})]}),
    });
    view = await mount(page());
    await settle();
    const card = () => view!.container.querySelector("[data-tasks-overview]");
    expect(card()!.textContent).toContain("Done today5");
    expect(card()!.textContent).toContain("Failed today2");
    expect(card()!.textContent).toContain("1.5h");
    expect(card()!.textContent).toContain("$2.50");
    expect(card()!.querySelectorAll("li")[1].title).toBe("Mon, Dec 28, 2026: 7 tasks, 2 failed or stopped at a limit, $2.50");
    await click(card()!.querySelector('button[aria-label="3 to review: show them"]'));
    await settle();
    expect(queries(calls).at(-1)).toEqual({limit: "50", offset: "0", latest: "true", handed: "open"});
    expect(card()).toBeNull();
  });

  test("off, empty, and a hub that fails say so", async () => {
    let fail = false;
    routeFetch({"/hub/api/tasks": () => (fail ? json({error: "disk full"}, 500) : json({enabled: false, has_more: false, tasks: []}))});
    view = await mount(page({tasks: 0}, false));
    await settle();
    expect(view.container.textContent).toContain("The hub keeps no new tasks");
    expect(view.container.textContent).toContain("No tasks yet");
    fail = true;
    await view.rerender(page({tasks: 1}, false));
    await settle();
    expect(view.container.querySelector('[role="alert"]')?.textContent).toContain("disk full");
  });
});

test("the settings' switch puts the change to the hub", async () => {
  const calls = routeFetch({"GET /hub/api/tasks": () => json({enabled: true, tasks: [], has_more: false}), "PUT /hub/api/tasks/settings": () => json({enabled: false, time: "2026-12-28T00:00:00Z"})});
  const changed: boolean[] = [];
  view = await mount(<TasksSettings root="/hub" enabled={true} onChanged={(enabled) => changed.push(enabled)} />);
  expect(view.container.textContent).toContain("up to 64 KiB");
  await click(view.container.querySelector('[role="switch"]'));
  await settle();
  expect(JSON.parse(String(calls.at(-1)!.init.body))).toEqual({enabled: false});
  expect(changed).toEqual([false]);
});

test("letting agents look tasks up shows how to add it to them", async () => {
  let agents = false;
  const calls = routeFetch({
    "GET /hub/api/tasks": () => json({enabled: true, agents, tasks: [], has_more: false}),
    "PUT /hub/api/tasks/settings": () => json({enabled: true, agents: (agents = true), time: "2026-12-28T00:00:00Z"}),
  });
  view = await mount(<TasksSettings root="/hub" enabled={true} />);
  await settle();
  expect(view.container.textContent).not.toContain("agentapi mcp");
  await click(view.container.querySelector('[role="switch"][aria-label="Let agents look tasks up"]'));
  await settle();
  expect(JSON.parse(String(calls.at(-1)!.init.body))).toEqual({agents: true});
  expect(view.container.textContent).toContain("claude mcp add --scope user tendyard -- agentapi mcp");
});
