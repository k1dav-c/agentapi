import {afterEach, describe, expect, test} from "bun:test";
import type {CreatedAccount} from "@/lib/chat-api";
import {ApiError} from "@/lib/http";
import {withDOM} from "@/test/dom";
import {button, click, mount, settle} from "@/test/render";
import {AddAccountForm} from "./add-account-dialog";
import {Dialog} from "./ui/dialog";

withDOM();

let unmount: (() => Promise<void>) | undefined;
afterEach(async () => {
  await unmount?.();
  unmount = undefined;
});

const made = (name: string): CreatedAccount => ({
  account: {name, title: name, signed_in: false},
  dir: `/home/me/.agentapi/accounts/claude/${name}`,
  shared: ["projects", "settings.json"],
  kept: [],
  login_command: `CLAUDE_CONFIG_DIR=/home/me/.agentapi/accounts/claude/${name} claude auth login`,
});

// The dialog's frame is Radix's, which these tests don't draw (see
// @/test/dom): its body is checked inside its root.
async function form({busy = false, create = async () => made("account-2"), switchTo = (name: string): Promise<void> => Promise.resolve(void name)} = {}) {
  const log = {created: 0, switched: [] as string[], closed: 0};
  const view = await mount(
    <Dialog open>
      <AddAccountForm
        agentName="Claude Code"
        busy={busy}
        onCreate={() => {
          log.created++;
          return create();
        }}
        onSwitch={(name) => {
          log.switched.push(name);
          return switchTo(name);
        }}
        onClose={() => void log.closed++}
      />
    </Dialog>,
  );
  unmount = view.unmount;
  return {container: view.container, log};
}

describe("AddAccountForm", () => {
  test("creates the account and switches to it at once, without asking for a name", async () => {
    const {container, log} = await form();
    expect(container.textContent).toContain("keeps its own login");
    expect(container.querySelector("[data-private-window]")).not.toBeNull();
    expect(container.querySelector("input")).toBeNull();
    await click(button(container, "Add and sign in"));
    await settle();
    expect(log).toEqual({created: 1, switched: ["account-2"], closed: 1});
  });

  test("the server's refusal shows, and it can be tried again", async () => {
    const {container, log} = await form({create: () => Promise.reject(new ApiError("no space left", 500))});
    await click(button(container, "Add and sign in"));
    await settle();
    expect(container.querySelector("[role=alert]")?.textContent).toBe("no space left");
    expect(button(container, "Add and sign in")?.disabled).toBe(false);
    expect(log.switched).toEqual([]);
  });

  test("during a turn it only creates, and says to switch once the turn ends", async () => {
    const {container, log} = await form({busy: true});
    await click(button(container, "Create account"));
    await settle();
    expect(log.created).toBe(1);
    expect(log.switched).toEqual([]);
    expect(button(container, "Switch and sign in")).toBeUndefined();
    expect(container.querySelector("[data-switch-waits]")?.textContent).toContain("Once it ends");
    expect(container.textContent).toContain("CLAUDE_CONFIG_DIR=/home/me/.agentapi/accounts/claude/account-2 claude auth login");
    await click(button(container, "Done"));
    expect(log.closed).toBe(1);
  });

  test("a switch the server refuses for a turn that started says the same", async () => {
    const {container, log} = await form({switchTo: () => Promise.reject(new ApiError("the agent is working on a turn", 409))});
    await click(button(container, "Add and sign in"));
    await settle();
    expect(log.closed).toBe(0);
    expect(container.querySelector("[data-switch-waits]")).not.toBeNull();
    expect(button(container, "Switch and sign in")).toBeUndefined();
  });

  test("another failure of the switch shows, and trying again makes no second account", async () => {
    const {container, log} = await form({switchTo: () => Promise.reject(new ApiError("the agent isn't running", 400))});
    await click(button(container, "Add and sign in"));
    await settle();
    expect(container.querySelector("[role=alert]")?.textContent).toBe("the agent isn't running");
    await click(button(container, "Switch and sign in"));
    await settle();
    expect(log.created).toBe(1);
    expect(log.switched).toEqual(["account-2", "account-2"]);
  });
});
