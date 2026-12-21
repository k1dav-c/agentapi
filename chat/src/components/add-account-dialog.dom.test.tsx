import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import type {CreatedAccount} from "@/lib/chat-api";
import {ApiError} from "@/lib/http";
import {withDOM} from "@/test/dom";
import {button, click, mount, settle} from "@/test/render";
import {AddAccountDialog, AddAccountForm} from "./add-account-dialog";
import {useDialogFunnel} from "@/lib/insights-dialog";
import {recordInsights} from "@/test/insights";
import {Dialog} from "./ui/dialog";

withDOM();

let unmount: (() => Promise<void>) | undefined;
afterEach(async () => {
  await unmount?.();
  unmount = undefined;
});

const made = (name: string): CreatedAccount => ({
  account: {name, signed_in: false},
  dir: `/home/me/.agentapi/accounts/claude/${name}`,
  shared: ["projects", "settings.json"],
  kept: [],
  login_command: `CLAUDE_CONFIG_DIR=/home/me/.agentapi/accounts/claude/${name} claude auth login`,
});

// The dialog's frame is Radix's, which these tests don't draw (see
// @/test/dom): its body is checked inside its root.
async function form({busy = false, create = async (name: string) => made(name), switchTo = (name: string): Promise<void> => Promise.resolve(void name)} = {}) {
  const log = {created: [] as string[], switched: [] as string[], closed: 0};
  const view = await mount(
    <Dialog open>
      <FunneledForm
        agentName="Claude Code"
        existing={["default", "work"]}
        busy={busy}
        onCreate={(name) => {
          log.created.push(name);
          return create(name);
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

// The form with the dialog's funnel, as AddAccountDialog gives it.
function FunneledForm(props: Omit<Parameters<typeof AddAccountForm>[0], "funnel">) {
  const funnel = useDialogFunnel("add_account", true);
  return <AddAccountForm {...props} funnel={funnel} />;
}

// type sets the field as typing into it does.
async function type(container: HTMLElement, text: string) {
  const field = container.querySelector("input");
  if (!field) throw new Error("no field");
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(field, text);
    field.dispatchEvent(new Event("input", {bubbles: true}));
  });
}

const submit = (container: HTMLElement) =>
  act(async () => {
    container.querySelector("form")!.dispatchEvent(new Event("submit", {bubbles: true, cancelable: true}));
  });

const hint = (container: HTMLElement) => container.querySelector("[data-name-hint]")?.textContent;

describe("AddAccountForm", () => {
  test("says what an account is, and creates one by its name", async () => {
    const {container, log} = await form();
    expect(container.textContent).toContain("keeps its own login");
    expect(container.textContent).toContain("shares the session logs");
    expect(button(container, "Create account")?.disabled).toBe(true);
    await type(container, "personal");
    expect(container.querySelector("input")?.getAttribute("aria-invalid")).toBeNull();
    await click(button(container, "Create account"));
    await settle();
    expect(log.created).toEqual(["personal"]);
    expect(container.textContent).toContain("Account personal created");
    expect(container.textContent).toContain("CLAUDE_CONFIG_DIR=/home/me/.agentapi/accounts/claude/personal claude auth login");
    expect(log.switched).toEqual([]);
  });

  test("a name the server would refuse shows why inline and isn't sent", async () => {
    const {container, log} = await form();
    await type(container, "work");
    expect(hint(container)).toBe("There is an account named work already.");
    expect(container.querySelector("input")?.getAttribute("aria-invalid")).toBe("true");
    expect(button(container, "Create account")?.disabled).toBe(true);
    await type(container, "../x");
    expect(hint(container)).toBe("Start with a letter or a digit.");
    await submit(container);
    await type(container, "my work");
    expect(hint(container)).toBe("Use letters, digits, '.', '_' and '-' only.");
    // Enter in the field submits the form: not with an invalid name.
    await submit(container);
    expect(log.created).toEqual([]);
  });

  test("the server's refusal shows and the name can be changed", async () => {
    const {container} = await form({create: () => Promise.reject(new ApiError(`the account "x" exists`, 409))});
    await type(container, "x");
    await submit(container);
    await settle();
    expect(container.querySelector("[role=alert]")?.textContent).toBe(`the account "x" exists`);
    expect(container.querySelector("input")).not.toBeNull();
  });

  test("Switch and sign in switches, then closes for the login card", async () => {
    const {container, log} = await form();
    await type(container, "personal");
    await submit(container);
    await settle();
    await click(button(container, "Switch and sign in"));
    await settle();
    expect(log.switched).toEqual(["personal"]);
    expect(log.closed).toBe(1);
  });

  test("during a turn it only creates, and says to switch once the turn ends", async () => {
    const {container, log} = await form({busy: true});
    await type(container, "personal");
    await submit(container);
    await settle();
    expect(log.created).toEqual(["personal"]);
    expect(button(container, "Switch and sign in")).toBeUndefined();
    expect(container.querySelector("[data-switch-waits]")?.textContent).toContain("once it ends");
    await click(button(container, "Done"));
    expect(log.closed).toBe(1);
  });

  test("a switch the server refuses for a turn that started says the same", async () => {
    const {container, log} = await form({switchTo: () => Promise.reject(new ApiError("the agent is working on a turn", 409))});
    await type(container, "personal");
    await submit(container);
    await settle();
    await click(button(container, "Switch and sign in"));
    await settle();
    expect(log.switched).toEqual(["personal"]);
    expect(log.closed).toBe(0);
    expect(container.querySelector("[data-switch-waits]")).not.toBeNull();
    expect(button(container, "Switch and sign in")).toBeUndefined();
  });

  test("another failure of the switch shows as an alert, and it can be tried again", async () => {
    const {container} = await form({switchTo: () => Promise.reject(new ApiError("the agent isn't running", 400))});
    await type(container, "personal");
    await submit(container);
    await settle();
    await click(button(container, "Switch and sign in"));
    await settle();
    expect(container.querySelector("[role=alert]")?.textContent).toBe("the agent isn't running");
    expect(button(container, "Switch and sign in")?.disabled).toBe(false);
  });
});

describe("the Add account dialog's funnel", () => {
  const opened = {name: "dialog.open", variant: "add_account"};

  test("done once the account is made", async () => {
    const insights = recordInsights();
    const {container} = await form();
    await type(container, "personal");
    await submit(container);
    await settle();
    expect(await insights.events()).toEqual([opened, {name: "dialog.end", variant: "add_account", result: "done"}]);
    insights.stop();
  });

  test("an error with its code when the server refuses the name", async () => {
    const insights = recordInsights();
    const {container} = await form({create: () => Promise.reject(new ApiError("exists", 409))});
    await type(container, "x");
    await submit(container);
    await settle();
    expect(await insights.events()).toEqual([opened, {name: "dialog.end", variant: "add_account", result: "error", error: "conflict"}]);
    insights.stop();
  });

  test("cancelled when the dialog closes without an account", async () => {
    const insights = recordInsights();
    const dialog = (open: boolean) => (
      <AddAccountDialog open={open} onOpenChange={() => {}} agentName="Claude Code" existing={["default"]} busy={false} onCreate={async (name) => made(name)} onSwitch={async () => {}} />
    );
    const view = await mount(dialog(true));
    unmount = view.unmount;
    await view.rerender(dialog(false));
    expect(await insights.events()).toEqual([opened, {name: "dialog.end", variant: "add_account", result: "cancel"}]);
    insights.stop();
  });
});
