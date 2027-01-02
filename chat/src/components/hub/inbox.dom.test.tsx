import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch, type Call} from "@/test/fetch";
import {button, click, mount, settle, type Mounted} from "@/test/render";
import {hubInstance, summary} from "@/lib/hub-fixtures";
import type {HubInstance} from "@/lib/hub";
import {recordInsights} from "./insights-recorder";
import {Assign} from "./assign";
import {Inbox} from "./inbox";
import {HubNav} from "./page-frame";

withDOM();

let view: Mounted | undefined;
let recording: ReturnType<typeof recordInsights> | undefined;
afterEach(async () => {
  await view?.unmount();
  view = undefined;
  recording?.stop();
  recording = undefined;
  restoreFetch();
  localStorage.clear();
});

const approval = {
  id: "r1",
  kind: "approval",
  status: "pending",
  title: "Run the migration",
  tool_name: "Bash",
  input: {command: "make migrate"},
  options: [
    {id: "yes", label: "Allow", kind: "allow"},
    {id: "no", label: "Deny", kind: "deny"},
  ],
  response_capability: "respond",
  created_at: "2026-12-28T09:00:00Z",
};
const waiting = (over: Partial<HubInstance> = {}) =>
  hubInstance("dev:1", {
    name: "shop",
    hostname: "dev",
    agent_type: "claude",
    state: "needs-you",
    summary: summary({attention: "request", pending_requests: 1, request: {id: "r1", kind: "approval", title: "Run the migration", created_at: approval.created_at} as never}),
    ...over,
  });
const finished = hubInstance("dev:2", {
  name: "blog",
  agent_type: "codex",
  state: "unread",
  summary: summary({unread: true, title: "Fix it", task: {id: 3, status: "completed", prompt: "Fix the feed", started_at: "2026-12-28T09:00:00Z", ended_at: "2026-12-28T09:05:00Z"} as never}),
});
const card = {id: "c1", scope: "personal", instance: "dev:2", message_id: 3, status: "completed", started_at: "2026-12-28T09:00:00Z", prompt: "Fix the feed", excerpt: "The feed works again."};
const at = (id: string, path: string) => `/i/${encodeURIComponent(id)}${path}`;
const sent = (calls: Call[]) => calls.filter(({init}) => init.method === "POST" || init.method === "DELETE").map(({url, init}) => [init.method, decodeURIComponent(new URL(url, "http://hub.test").pathname), init.body ? JSON.parse(String(init.body)) : undefined]);
const type = (field: HTMLTextAreaElement, value: string) =>
  act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(field, value);
    field.dispatchEvent(new Event("input", {bubbles: true}));
  });
const inbox = (instances: HubInstance[], tasks: boolean | undefined = true) => <Inbox root="" instances={instances} hubVersion="6.7.0" tasks={tasks} onOpen={() => {}} />;

describe("Inbox", () => {
  test("an approval is read whole and answered in place", async () => {
    recording = recordInsights();
    const calls = routeFetch({
      [`GET ${at("dev:1", "/requests")}`]: () => json({requests: [approval]}),
      [`POST ${at("dev:1", "/requests/r1/respond")}`]: () => json({...approval, status: "resolved", response: {option_id: "yes"}}),
    });
    view = await mount(inbox([waiting()]));
    await settle();
    expect(view.container.textContent).toContain("make migrate");
    // The number keys are the docked card's: several cards share this page.
    expect(view.container.querySelector("kbd")).toBeNull();
    await click(button(view.container, "Allow"));
    await settle();
    expect(sent(calls)).toEqual([["POST", "/i/dev:1/requests/r1/respond", {option_id: "yes"}]]);
    expect(view.container.textContent).toContain("Answered");
    expect(button(view.container, "Allow")).toBeUndefined();
  });

  test("an ongoing permission needs a second explicit action", async () => {
    const calls = routeFetch({
      [at("dev:1", "/requests")]: () => json({requests: [{...approval, options: [...approval.options, {id: "always", kind: "allow_always", label: "Always allow"}]}]}),
      [at("dev:1", "/requests/r1/respond")]: () => json({...approval, status: "resolved"}),
    });
    view = await mount(inbox([waiting()]));
    await settle();
    await click(button(view.container, "Always allow"));
    expect(sent(calls)).toEqual([]);
    await click(button(view.container, "Confirm permission"));
    expect(sent(calls)).toEqual([["POST", "/i/dev:1/requests/r1/respond", {option_id: "always"}]]);
  });

  test("one answered elsewhere says so and reads what waits now", async () => {
    let reads = 0;
    routeFetch({
      [`GET ${at("dev:1", "/requests")}`]: () => json({requests: [reads++ === 0 ? approval : {...approval, id: "r2", title: "Push it", input: {command: "git push"}}]}),
      [`POST ${at("dev:1", "/requests/r1/respond")}`]: () => json({detail: "request is resolved, not pending"}, 409),
    });
    view = await mount(inbox([waiting()]));
    await settle();
    await click(button(view.container, "Allow"));
    await settle();
    expect(view.container.textContent).toContain("Push it");
  });

  test("a request that can't be read shows its title, why, and tries again", async () => {
    let down = true;
    routeFetch({[`GET ${at("dev:1", "/requests")}`]: () => (down ? json({error: "the instance is unreachable"}, 502) : json({requests: [approval]}))});
    view = await mount(inbox([waiting()]));
    await settle();
    expect(view.container.textContent).toContain("Run the migration");
    expect(view.container.textContent).toContain("the instance is unreachable");
    down = false;
    await click(button(view.container, "Try again"));
    await settle();
    expect(button(view.container, "Allow")).toBeDefined();
  });

  test("a login only says what it waits for", async () => {
    view = await mount(inbox([waiting({summary: summary({attention: "login", login_required: {message: "Sign in to Claude"} as never})})]));
    expect(view.container.textContent).toContain("Sign in to Claude");
    expect(button(view.container, "Open shop")).toBeDefined();
  });

  test("compact review reads the workspace only when opened and shows the selected diff", async () => {
    const calls = routeFetch({
      [at("dev:2", "/git/changes")]: () => json({repo: true, root: "/work", branch: "fix", files: [{area: "unstaged", change: "modified", path: "feed.ts"}]}),
      [at("dev:2", "/files/diff")]: () => json({diff: "+new feed", relative: "feed.ts"}),
    });
    view = await mount(<Inbox compact root="" instances={[finished]} hubVersion="9" onOpen={() => {}} />);
    expect(calls).toHaveLength(0);
    await click(view.container.querySelector("summary")!);
    await click(button(view.container, "Review changes"));
    await settle();
    expect(view.container.querySelector('[aria-label="Copy branch: fix"]')).not.toBeNull();
    await click(button(view.container, "feed.ts"));
    await settle();
    expect(view.container.textContent).toContain("+new feed");
  });

  test("retrying a review and then seen never repeats the message", async () => {
    let reviews = 0, seen = 0;
    const calls = routeFetch({
      "GET /api/tasks": () => json({enabled: true, tasks: [card]}),
      "POST /api/tasks/c1/review": () => ++reviews === 1 ? json({}, 500) : json(card),
      "POST /api/tasks": () => json({...card, id: "q1"}, 201),
      [at("dev:2", "/message")]: () => json({ok: true}),
      [at("dev:2", "/tasks/seen")]: () => json({}, ++seen === 1 ? 500 : 200),
    });
    view = await mount(inbox([finished]));
    await settle();
    await click(button(view.container, "Needs redo"));
    await type(view.container.querySelector("textarea")!, "Try again");
    for (const label of ["Send back", "Retry saving review", "Retry marking seen"]) {
      await click(button(view.container, label));
      await settle();
    }
    expect(calls.filter(({url}) => url.endsWith("/message"))).toHaveLength(1);
    expect([reviews, seen]).toEqual([2, 2]);
  });

  test("a finished task has its reply; Accept reviews the card and marks it seen", async () => {
    const calls = routeFetch({
      "GET /api/tasks": () => json({enabled: true, tasks: [card], has_more: false}),
      "POST /api/tasks/c1/review": () => json({...card, events: []}),
      [`POST ${at("dev:2", "/tasks/seen")}`]: () => json({}),
    });
    view = await mount(inbox([finished]));
    await settle();
    expect(view.container.textContent).toContain("The feed works again.");
    await click(button(view.container, "Accept"));
    await settle();
    expect(sent(calls)).toEqual([
      ["POST", "/api/tasks/c1/review", {verdict: "accepted", note: ""}],
      ["POST", "/i/dev:2/tasks/seen", undefined],
    ]);
  });

  test("Needs redo tells the agent what to change, then reviews the card", async () => {
    const calls = routeFetch({
      "GET /api/tasks": () => json({enabled: true, tasks: [card], has_more: false}),
      "POST /api/tasks/c1/review": () => json({...card, events: []}),
      "POST /api/tasks": () => json({...card, id: "q1", status: "queued", events: []}, 201),
      [`POST ${at("dev:2", "/message")}`]: () => json({ok: true, queued: false}),
      [`POST ${at("dev:2", "/tasks/seen")}`]: () => json({}),
    });
    view = await mount(inbox([finished]));
    await settle();
    await click(button(view.container, "Needs redo"));
    await type(view.container.querySelector("textarea")!, "Keep the dates");
    await click(button(view.container, "Send back"));
    await settle();
    expect(sent(calls)).toEqual([
      ["POST", "/api/tasks", {instance: "dev:2", prompt: "Keep the dates", redo_of: "c1"}],
      ["POST", "/i/dev:2/message", {content: "Keep the dates", type: "user"}],
      ["POST", "/api/tasks/c1/review", {verdict: "redo", note: "Keep the dates"}],
      ["POST", "/i/dev:2/tasks/seen", undefined],
    ]);
  });

  test("a message that doesn't get there reviews nothing and keeps the text", async () => {
    const calls = routeFetch({
      "GET /api/tasks": () => json({enabled: true, tasks: [card], has_more: false}),
      "POST /api/tasks": () => json({...card, id: "q1", status: "queued", events: []}, 201),
      "DELETE /api/tasks/q1": () => new Response(null, {status: 204}),
      [`POST ${at("dev:2", "/message")}`]: () => json({detail: "stopping"}, 503),
    });
    view = await mount(inbox([finished]));
    await settle();
    await click(button(view.container, "Needs redo"));
    await type(view.container.querySelector("textarea")!, "Keep the dates");
    await click(button(view.container, "Send back"));
    await settle();
    // Nor does its card stay.
    expect(sent(calls).map(([method, path]) => `${method} ${path}`)).toEqual(["POST /api/tasks", "POST /i/dev:2/message", "DELETE /api/tasks/q1"]);
    expect(view.container.querySelector("textarea")!.value).toBe("Keep the dates");
  });

  test("a hub without task cards still lets a task be marked seen", async () => {
    const calls = routeFetch({[`POST ${at("dev:2", "/tasks/seen")}`]: () => json({})});
    view = await mount(<Inbox root="" instances={[finished]} hubVersion="6.5.0" onOpen={() => {}} />);
    await settle();
    expect(button(view.container, "Accept")).toBeUndefined();
    await click(button(view.container, "Mark seen"));
    await settle();
    expect(sent(calls)).toEqual([["POST", "/i/dev:2/tasks/seen", undefined]]);
  });
});

describe("HubNav", () => {
  test("names every page, counts what waits, and says which shows", async () => {
    const opened: string[] = [];
    view = await mount(<HubNav place="top" page="tasks" needYou={{inbox: 2, issues: 1}} onOpen={(page) => opened.push(page)} />);
    const items = [...view.container.querySelectorAll("button")];
    expect(items.map((item) => item.getAttribute("aria-label"))).toEqual(["Inbox, 2 need you", "Tasks", "Issues, 1 needs you", "Usage"]);
    expect(items.map((item) => item.getAttribute("aria-current"))).toEqual([null, "page", null, null]);
    await click(items[3]);
    expect(opened).toEqual(["usage"]);
  });

  test("a phone's bar has the agents; beside the list, the Inbox shows for them", async () => {
    view = await mount(<HubNav place="bottom" page="agents" needYou={{}} onOpen={() => {}} />);
    expect(view.container.querySelector("[aria-current=page]")!.textContent).toBe("Agents");
    await view.unmount();
    view = await mount(<HubNav place="top" page="agents" needYou={{}} onOpen={() => {}} />);
    expect(view.container.querySelector("[aria-current=page]")!.textContent).toBe("Inbox");
  });
});

describe("Assign", () => {
  const agents = [
    hubInstance("a", {name: "shop", hostname: "m1", group: "Shop", agent_type: "claude", changed_at: "2026-12-28T09:00:00Z"}),
    hubInstance("b", {name: "shop", hostname: "m1", group: "Shop", agent_type: "codex", state: "working"}),
    hubInstance("c", {name: "blog", hostname: "m2", group: "Blog", agent_type: "claude"}),
  ];
  const settings = (permission_mode: string) => () => json({settings: {permission_mode}, options: {}});
  const kept = () => json({id: "q1", status: "queued", events: []}, 201);
  const box = () => <Assign root="" instances={agents} onOpen={() => {}} />;

  test("a manual agent selection never falls back to a teammate", async () => {
    routeFetch({[at("a", "/settings")]: settings("ask"), [at("b", "/settings")]: settings("ask")});
    view = await mount(box());
    await type(view.container.querySelector("textarea")!, "Fix shop");
    const select = view.container.querySelector<HTMLSelectElement>('[aria-label="Agent"]')!;
    await act(async () => {
      select.value = "b";
      select.dispatchEvent(new Event("change", {bubbles: true}));
    });
    await view.rerender(<Assign root="" instances={[agents[0]]} onOpen={() => {}} />);
    await settle();
    expect(button(view.container, "Send")!.disabled).toBe(true);
    expect(select.value).toBe("");
    expect(view.container.textContent).toContain("selection is unavailable");
  });

  test("a task that names a project says who gets it and what it may do, then sends it there", async () => {
    const calls = routeFetch({"POST /api/tasks": kept, [`GET ${at("a", "/settings")}`]: settings("bypass"), [`POST ${at("a", "/message")}`]: () => json({ok: true, queued: false})});
    view = await mount(box());
    expect(button(view.container, "Send")!.disabled).toBe(true);
    await type(view.container.querySelector("textarea")!, "Fix the cart of shop");
    await settle();
    expect(view.container.querySelector("[data-assign-target]")!.textContent).toContain("Claude Code on m1 · Idle");
    expect(view.container.querySelector("[data-assign-target]")!.textContent).toContain("Bypass: Tools run without asking.");
    await click(button(view.container, "Send"));
    await settle();
    expect(sent(calls)).toEqual([
      ["POST", "/api/tasks", {instance: "a", prompt: "Fix the cart of shop"}],
      ["POST", "/i/a/message", {content: "Fix the cart of shop", type: "user"}],
    ]);
    expect(view.container.querySelector("textarea")!.value).toBe("");
  });

  test("nothing goes out before a project is known, nor before the agent's permission mode is", async () => {
    let answer: (response: Response) => void = () => {};
    routeFetch({[`GET ${at("c", "/settings")}`]: () => new Promise<Response>((resolve) => (answer = resolve))});
    view = await mount(box());
    await type(view.container.querySelector("textarea")!, "Fix it");
    expect(button(view.container, "Send")!.disabled).toBe(true);
    await type(view.container.querySelector("textarea")!, "Fix the blog");
    expect(button(view.container, "Send")!.disabled).toBe(true);
    await act(async () => answer(settings("ask")()));
    await settle();
    expect(button(view.container, "Send")!.disabled).toBe(false);
    await type(view.container.querySelector("textarea")!, "");
  });

  test("in a new conversation, the agent starts anew before the task goes", async () => {
    const calls = routeFetch({
      [`GET ${at("c", "/settings")}`]: settings("ask"),
      // A hub that keeps no cards doesn't keep the task from going.
      "POST /api/tasks": () => json({error: "the hub keeps no tasks"}, 409),
      [`DELETE ${at("c", "/messages")}`]: () => json({ok: true}),
      [`POST ${at("c", "/message")}`]: () => json({ok: true, queued: true}),
    });
    view = await mount(box());
    await type(view.container.querySelector("textarea")!, "Write about blog");
    await settle();
    await click(view.container.querySelector("input[type=checkbox]"));
    await click(button(view.container, "Send"));
    await settle();
    expect(sent(calls).map(([method, path]) => `${method} ${path}`)).toEqual(["DELETE /i/c/messages", "POST /api/tasks", "POST /i/c/message"]);
  });

  test("a repository named finds the agent that has it, and tells it where, unless told not to", async () => {
    const calls = routeFetch({
      "GET /api/repos": () => json({repos: [{name: "acme/feed", path: "/w/feed", instances: ["c"]}]}),
      [`GET ${at("c", "/settings")}`]: settings("ask"),
      "POST /api/tasks": kept,
      [`POST ${at("c", "/message")}`]: () => json({ok: true, queued: false}),
    });
    view = await mount(box());
    await settle();
    const post = async (untick: boolean) => {
      await type(view!.container.querySelector("textarea")!, "Speed up the feed");
      await settle();
      const told = view!.container.querySelector("[data-assign-clone]")!;
      expect(told.textContent).toBe("Tell it where acme/feed is: /w/feed");
      if (untick) await click(told.querySelector("input"));
      await click(button(view!.container, "Send"));
      await settle();
    };
    await post(false);
    await post(true);
    expect(sent(calls).filter(([, path]) => path === "/i/c/message").map(([, , body]) => (body as {content: string}).content)).toEqual(["Speed up the feed\n\nThe repository acme/feed is at /w/feed.", "Speed up the feed"]);
  });

  test("a task that names nothing goes to the agent that did something like it", async () => {
    routeFetch({
      "GET /api/repos": () => json({repos: []}),
      "GET /api/tasks/similar": () => json({tasks: [{id: "t1", instance: "c", prompt: "Fix the RSS dates", score: 0.6}]}),
      [`GET ${at("c", "/settings")}`]: settings("ask"),
    });
    view = await mount(box());
    await type(view.container.querySelector("textarea")!, "The RSS dates are off");
    expect(view.container.querySelector("[data-assign-target]")).toBeNull();
    await act(() => new Promise((resolve) => setTimeout(resolve, 600)));
    await settle();
    expect(view.container.querySelector("[data-assign-target]")!.textContent).toMatch(/^Claude Code on m2 · Idle.* · worked on “Fix the RSS dates”/);
    await type(view.container.querySelector("textarea")!, "");
  });
});
