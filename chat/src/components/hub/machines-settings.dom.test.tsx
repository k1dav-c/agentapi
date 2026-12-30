import {afterEach, describe, expect, test} from "bun:test";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {button, click, mount, settle} from "@/test/render";
import {MachinesSettings} from "./machines-settings";

withDOM();
afterEach(() => {
  restoreFetch();
  document.body.innerHTML = "";
});

const shared = (name: string, more: object = {can_get_key: true}) => ({name, state: "shared_secret", ...more});

describe("giving machines their own key", () => {
  test("all that can get one, one after another, past one that can't", async () => {
    let machines: object[] = [shared("dev-a"), shared("dev-b"), shared("dev-c"), shared("old", {own_key_blocked: "old:3284 must run 6.11.0 or later: update it first"})];
    const given: string[] = [];
    const give = (name: string, ok = true) => () => {
      given.push(name);
      if (!ok) return json({code: "own_key_blocked", message: "it can't"}, 409);
      machines = machines.map((m) => ((m as {name: string}).name === name ? {name, state: "own_key"} : m));
      return json({machine: name, fingerprint: "0011"});
    };
    routeFetch({
      "GET /hub/api/machines": () => json({shared_secret: "accepted", machines}),
      "POST /hub/api/machines/dev-a/own-key": give("dev-a"),
      "POST /hub/api/machines/dev-b/own-key": give("dev-b", false),
      "POST /hub/api/machines/dev-c/own-key": give("dev-c"),
    });
    const section = await mount(<MachinesSettings root="/hub" />);
    await settle();
    expect(section.container.textContent).toContain("Can't get its own key from here: old:3284 must run 6.11.0 or later");
    expect([...section.container.querySelectorAll("button")].filter((b) => b.textContent === "Give own key")).toHaveLength(3);
    await click(button(section.container, "Give 3 machines their own key"));
    await settle();
    expect(given).toEqual(["dev-a", "dev-b", "dev-c"]);
    // dev-b alone is left, with its own button and no batch.
    expect(section.container.textContent).not.toContain("machines their own key");
    expect([...section.container.querySelectorAll("button")].filter((b) => b.textContent === "Give own key")).toHaveLength(1);
  });
});
