import {afterEach, describe, expect, test} from "bun:test";
import {act, createRef} from "react";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {button, click, mount, settle} from "@/test/render";
import {AccountsSettings} from "./accounts-settings";
import {FixedHubClock} from "./clock";
import {LoginWarning} from "./login-warning";

withDOM();
afterEach(() => {
  restoreFetch();
  document.body.innerHTML = "";
});

const machines = {
  shared_secret: "accepted",
  machines: [
    {name: "dev-a", state: "own_key"},
    {name: "dev-b", state: "own_key"},
    {name: "old", state: "shared_secret"},
    {name: "gone", state: "revoked"},
  ],
};
const team = {id: "1", name: "Team", agent: "claude", machines: [{name: "dev-a", taken_at: "2026-12-29T00:00:00Z"}], updated_at: "2026-12-29T00:00:00Z"};

const type = (input: HTMLInputElement, value: string) =>
  act(async () => {
    Object.getOwnPropertyDescriptor(Object.getPrototypeOf(input), "value")!.set!.call(input, value);
    input.dispatchEvent(new Event("input", {bubbles: true}));
  });
const boxes = (within: Element) => [...within.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')];

describe("the settings' Accounts section", () => {
  test("a new token goes to no machine unless picked, and is sent once", async () => {
    let list: unknown[] = [];
    const calls = routeFetch({
      "GET /hub/api/logins": () => json({logins: list}),
      "GET /hub/api/machines": () => json(machines),
      "POST /hub/api/logins": () => {
        list = [team];
        return json(team, 201);
      },
    });
    const section = await mount(<AccountsSettings root="/hub" editor={createRef<never>()} />);
    await settle();
    await click(button(section.container, "Add a login token"));
    // The revoked machine isn't offered, and the shared secret's can't be picked.
    expect(boxes(section.container).map((box) => [box.checked, box.disabled])).toEqual([
      [false, false],
      [false, false],
      [false, true],
    ]);
    expect(section.container.textContent).toContain("claude setup-token");
    const [name, expires, token] = [...section.container.querySelectorAll<HTMLInputElement>("input:not([type=checkbox])")];
    expect(expires.value).not.toBe("");
    expect(token.type).toBe("password");
    await type(name, "Team");
    expect(button(section.container, "Add, for no machine yet")?.disabled).toBe(true);
    await type(token, "sk-ant-oat01-x");
    await click(boxes(section.container)[0]);
    await click(button(section.container, "Add, for 1 machine"));
    await settle();
    const post = calls.find((call) => call.init.method === "POST")!;
    expect(JSON.parse(String(post.init.body))).toEqual({agent: "claude", name: "Team", machines: ["dev-a"], expires_on: expires.value, token: "sk-ant-oat01-x"});
    expect(section.container.querySelector('[data-login="1"]')?.textContent).toContain("1 machine, taken");
    await section.unmount();
  });

  test("a machine with another token of the agent can't be picked, for the other agent it can", async () => {
    routeFetch({"GET /hub/api/logins": () => json({logins: [team]}), "GET /hub/api/machines": () => json(machines)});
    const section = await mount(<AccountsSettings root="/hub" editor={createRef<never>()} />);
    await settle();
    await click(button(section.container, "Add"));
    expect(boxes(section.container).map((box) => box.disabled)).toEqual([true, false, true]);
    expect(section.container.textContent).toContain("gets Team");
    await click([...section.container.querySelectorAll('[role="radio"]')][1]);
    expect(boxes(section.container).map((box) => box.disabled)).toEqual([false, false, true]);
    expect(section.container.querySelector<HTMLInputElement>('input[type="date"]')?.value).toBe("");
    expect(section.container.querySelector("ol")?.textContent).toContain("copy the token at once");
    expect([...section.container.querySelectorAll("a")].map((a) => a.href)).toEqual(["https://chatgpt.com/admin/access-tokens", "https://chatgpt.com/admin/permissions"]);
    await section.unmount();
  });

  test("an edit keeps the token, and deleting asks first", async () => {
    const calls = routeFetch({
      "GET /hub/api/logins": () => json({logins: [team]}),
      "GET /hub/api/machines": () => json(machines),
      "PUT /hub/api/logins/1": () => json(team),
      "DELETE /hub/api/logins/1": () => new Response(null, {status: 204}),
    });
    const section = await mount(<AccountsSettings root="/hub" editor={createRef<never>()} />);
    await settle();
    await click(button(section.container, "Edit Team"));
    await click(boxes(section.container)[1]);
    await click(button(section.container, "Save"));
    await settle();
    expect(JSON.parse(String(calls.find((call) => call.init.method === "PUT")!.init.body))).toEqual({agent: "claude", name: "Team", machines: ["dev-a", "dev-b"]});
    await click(button(section.container, "Delete Team"));
    expect(calls.some((call) => call.init.method === "DELETE")).toBe(false);
    expect(section.container.textContent).toContain("keep it until they restart");
    await click(button(section.container, "Delete"));
    await settle();
    expect(calls.some((call) => call.init.method === "DELETE")).toBe(true);
    await section.unmount();
  });
});

test("the Inbox reminds of a token before it expires", async () => {
  let opened = 0;
  const show = (now: string) => (
    <FixedHubClock key={now} now={Date.parse(now)}>
      <LoginWarning logins={[{id: "1", name: "Team", agent: "claude", expires_on: "2027-01-10"}]} onOpen={() => opened++} />
    </FixedHubClock>
  );
  const page = await mount(show("2027-01-04T12:00:00Z"));
  expect(page.container.textContent).toBe("");
  await page.rerender(show("2027-01-05T12:00:00Z"));
  expect(page.container.textContent).toContain("The login token Team expires in 5 days.");
  await page.rerender(show("2027-01-11T12:00:00Z"));
  expect(page.container.textContent).toContain("has expired");
  await click(page.container.querySelector("[data-login-warning]"));
  expect(opened).toBe(1);
  await page.unmount();
});
