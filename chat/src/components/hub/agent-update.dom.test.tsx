import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import {renderToStaticMarkup} from "react-dom/server";
import {Dialog} from "@/components/ui/dialog";
import * as DropdownMenuPrimitive from "@radix-ui/react-dropdown-menu";
import type {AgentCLI, AgentCLIUpdate} from "@/lib/agent-cli";
import type {HubInstance, Summary} from "@/lib/hub";
import {hubInstance, summary, update} from "@/lib/hub-fixtures";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {button, click, mount, settle} from "@/test/render";
import {AgentUpdateDialogBody, AgentUpdateMenuItems, AgentVersions} from "./agent-update";
import {InstanceRow} from "./instance-row";
import {HubListContext} from "./list-context";
import {VersionsCard} from "./overview-cards";

withDOM();

let unmount: (() => Promise<void>) | undefined;
afterEach(async () => {
  await unmount?.();
  unmount = undefined;
  restoreFetch();
});

const cliUpdate = (overrides: Partial<AgentCLIUpdate> = {}): AgentCLIUpdate => ({state: "updating", when: "idle", from: "2.1.300", to: "", at: "2026-12-05T10:00:00Z", ...overrides});

// agent is an instance the hub follows whose summary reports its CLI;
// allowed is the machine's opt-in.
function agent(id: string, type: string, cli: Partial<AgentCLI> | null, allowed = true, overrides: Partial<HubInstance> = {}): HubInstance {
  return hubInstance(id, {
    name: `app-${id.replace(":", "-")}`,
    agent_type: type,
    hostname: id.split(":")[0],
    agentapi_version: "5.13.0",
    summary: {
      ...summary({instance: {id, server_id: "", agent_type: type, transport: "native", agentapi_version: "5.13.0"}, update: update({allowed})}),
      ...(cli ? {agent_cli: {version: "2.1.300", updatable: true, ...cli} as Summary["agent_cli"]} : {}),
    },
    ...overrides,
  });
}

// with is instance with its summary's agent_cli changed.
const withCLI = (instance: HubInstance, cli: Partial<AgentCLI>): HubInstance => ({
  ...instance,
  summary: {...instance.summary!, agent_cli: {...(instance.summary as unknown as {agent_cli: AgentCLI}).agent_cli, ...cli}} as HubInstance["summary"],
});

const text = (html: string) =>
  html
    .replace(/<span data-hub-host(="[^"]*")?>([^<]*)<\/span>/g, "$2")
    .replace(/<[^>]+>/g, " ")
    .replaceAll("&#x27;", "'")
    .replaceAll("&quot;", '"')
    .replaceAll("&amp;", "&")
    .replace(/\s+/g, " ");

const dialog = (target: HubInstance, error = "") =>
  text(
    renderToStaticMarkup(
      <Dialog open>
        <AgentUpdateDialogBody instance={target} error={error} onUpdate={() => {}} onCancel={() => {}} />
      </Dialog>,
    ),
  );

const LIST = {hubVersion: "5.13.0", root: "", groups: [], prefix: "", jobs: new Map(), actions: {select() {}, forget() {}, group() {}, newGroup() {}, mute() {}, pin() {}, move() {}, openIssue() {}}};

describe("the row", () => {
  test("shows the agent's CLI version, and its update under way in a chip", () => {
    const html = renderToStaticMarkup(
      <HubListContext.Provider value={LIST}>
        <InstanceRow instance={agent("dev-1:3284", "claude", {version: "2.1.300", update: cliUpdate({state: "waiting", to: "2.1.302"})})} order="groups" selected={false} />
      </HubListContext.Provider>,
    );
    expect(html).toContain('data-agent-version="true">2.1.300</span>');
    expect(html).toContain('data-agent-update-state="waiting"');
    expect(html).toContain("Claude Code update waits for the task");
    expect(html).toMatch(/aria-label="[^"]*\. Claude Code 2\.1\.302 is installed; the agent restarts into it once it is idle/);
  });

  test("no chip once the update is done", () => {
    const html = renderToStaticMarkup(
      <HubListContext.Provider value={LIST}>
        <InstanceRow instance={agent("dev-1:3284", "claude", {version: "2.1.302", update: cliUpdate({state: "done", to: "2.1.302"})})} order="groups" selected={false} />
      </HubListContext.Provider>,
    );
    expect(html).not.toContain("data-agent-update-state");
  });
});

describe("the ⋯ menu's items", () => {
  // The items, in a menu rendered in place (Radix's menu opens in a portal,
  // which the browser checks).
  function items(target: HubInstance, separate = false) {
    const html = renderToStaticMarkup(
      <DropdownMenuPrimitive.Root open modal={false}>
        <DropdownMenuPrimitive.Trigger />
        <DropdownMenuPrimitive.Content forceMount>
          <AgentUpdateMenuItems instance={target} separate={separate} onOpen={() => {}} onCancel={() => {}} />
        </DropdownMenuPrimitive.Content>
      </DropdownMenuPrimitive.Root>,
    );
    return {html, items: [...html.matchAll(/role="menuitem"[^>]*>([\s\S]*?)<\/div>(?=\s*(?:<div|$))/g)].map((match) => text(match[1]).trim())};
  }

  test("Update <agent>…, after a separator where Tendyard's update has none", () => {
    const shown = items(agent("dev-1:3284", "codex", {version: "0.172.0"}), true);
    expect(shown.items).toEqual(["Update Codex… 0.172.0"]);
    expect(shown.html).toContain('role="separator"');
  });

  test("Cancel while it waits, a disabled item while it installs, none when Tendyard can't update it", () => {
    expect(items(agent("a:1", "claude", {update: cliUpdate({state: "waiting"})})).items).toEqual(["Cancel the Claude Code update It waits for the task to finish"]);
    const busy = items(agent("a:1", "claude", {update: cliUpdate()}));
    expect(busy.items).toEqual(["Updating Claude Code… Updating Claude Code"]);
    expect(busy.html).toContain('aria-disabled="true"');
    expect(items(agent("a:1", "claude", {updatable: false})).html).not.toContain("menuitem");
    expect(items(agent("a:1", "pi", {}, false)).items).toEqual(["Update Pi… Off on this machine"]);
  });
});

describe("the dialog", () => {
  test("confirms: when idle or now", () => {
    const shown = dialog(agent("dev-1:3284", "claude", {version: "2.1.300"}));
    expect(shown).toContain("Update Claude Code on app-dev-1-3284?");
    expect(shown).toContain("It installs the latest Claude Code release on dev-1 and restarts the agent into it on the same session. It runs 2.1.300.");
    expect(shown).toContain("Update now");
    expect(shown).toContain("Update when idle");
  });

  test("says the last failure, and a refusal", () => {
    const shown = dialog(agent("a:1", "codex", {update: cliUpdate({state: "failed", error: "npm ERR! 429"})}), "It answered 500.");
    expect(shown).toContain("The last attempt failed: npm ERR! 429");
    expect(shown).toContain("It answered 500.");
  });

  test("off: the line that allows updates", () => {
    const shown = dialog(agent("dev-2:3284", "claude", {}, false));
    expect(shown).toContain("Updates from the hub are off on dev-2");
    expect(shown).toContain("allow-update: true");
  });

  test("under way: its state, Cancel while it waits", () => {
    expect(dialog(agent("a:1", "claude", {update: cliUpdate({state: "waiting", to: "2.1.302"})}))).toContain("Cancel the update");
    expect(dialog(agent("a:1", "claude", {update: cliUpdate({state: "restarting", to: "2.1.302"})}))).not.toContain("Cancel the update");
  });
});

describe("the Versions card's agents", () => {
  const fleet = () => [
    agent("dev-1:3284", "claude", {version: "2.1.302"}),
    agent("dev-1:3285", "claude", {version: "2.1.300"}),
    agent("dev-2:3284", "claude", {version: "2.1.299"}),
    agent("dev-2:3285", "claude", {version: "2.1.300"}, false),
    agent("dev-3:3284", "codex", {version: "0.172.0"}),
    agent("dev-3:3285", "codex", {version: "0.170.0", updatable: false}),
  ];

  test("in the Versions card: each type's versions with counts, the older marked", async () => {
    const view = await mount(<VersionsCard root="" instances={fleet()} hubVersion="5.13.0" />);
    unmount = view.unmount;
    const rows = [...view.container.querySelectorAll("[data-agent-versions] tbody tr")].map((row) => [...row.querySelectorAll("td")].map((cell) => cell.textContent));
    expect(rows).toEqual([
      ["Claude Code", "2.1.302newest", "dev-1", "1"],
      ["", "2.1.300older", "dev-1, dev-2", "2"],
      ["", "2.1.299older", "dev-2", "1"],
      ["Codex", "0.172.0newest", "dev-3", "1"],
      ["", "0.170.0older", "dev-3", "1"],
    ]);
    const note = view.container.querySelector("[data-agent-versions]")?.textContent ?? "";
    expect(note).toContain("2 can update from here, one at a time");
    expect(note).toContain("Can't update from here: 1 has updates from the hub off (dev-2); 1 runs a CLI Tendyard can't update (dev-3).");
  });

  test("updates the older ones one at a time: the next after the one before installed, then what failed", async () => {
    let instances = fleet();
    const asked: string[] = [];
    routeFetch({
      "POST /i/dev-1%3A3285/agent/update": () => (asked.push("dev-1:3285"), json({version: "2.1.300", updatable: true, update: cliUpdate()}, 202)),
      "POST /i/dev-2%3A3284/agent/update": () => (asked.push("dev-2:3284"), json({version: "2.1.299", updatable: true, update: cliUpdate({from: "2.1.299"})}, 202)),
    });
    const timing = {gapMs: 5, pollMs: 5};
    const view = await mount(<AgentVersions root="" instances={instances} timing={timing} />);
    unmount = view.unmount;
    const show = (next: HubInstance[]) => view.rerender(<AgentVersions root="" instances={(instances = next)} timing={timing} />);
    const wait = (ms: number) => act(() => new Promise((resolve) => setTimeout(resolve, ms)));

    await click(button(view.container, "Update the older agents"));
    expect(view.container.textContent).toContain("Update the CLI of 2 agents, one at a time?");
    await click(button(view.container, "Update 2"));
    await settle();
    expect(asked).toEqual(["dev-1:3285"]);
    expect(view.container.querySelector("[role=status]")?.textContent).toContain("Updating 1 of 2: app-dev-1-3285 (Claude Code), one at a time");

    // Still installing: the next waits.
    await wait(30);
    expect(asked).toEqual(["dev-1:3285"]);
    // Installed; it waits for its task now.
    await show(instances.map((each) => (each.id === "dev-1:3285" ? withCLI(each, {update: cliUpdate({state: "waiting", to: "2.1.302", at: "2026-12-05T10:01:00Z"})}) : each)));
    await wait(40);
    expect(asked).toEqual(["dev-1:3285", "dev-2:3284"]);
    await show(instances.map((each) => (each.id === "dev-2:3284" ? withCLI(each, {update: cliUpdate({state: "failed", from: "2.1.299", error: "EACCES: permission denied", at: "2026-12-05T10:02:00Z"})}) : each)));
    await wait(40);
    const status = view.container.querySelector("[role=status]")?.textContent;
    expect(status).toContain("Updated 1 agent; each restarts into it once its task ends. 1 failed.");
    expect(status).toContain("app-dev-2-3284: EACCES: permission denied");
  });

  test("a refusal fails that one and the queue goes on", async () => {
    const asked: string[] = [];
    routeFetch({
      "POST /i/dev-1%3A3285/agent/update": () => (asked.push("dev-1:3285"), json({detail: "updates are off"}, 403)),
      "POST /i/dev-2%3A3284/agent/update": () => (asked.push("dev-2:3284"), json({version: "2.1.299", updatable: true, update: cliUpdate({state: "done", from: "2.1.299", to: "2.1.299"})}, 202)),
    });
    const view = await mount(<AgentVersions root="" instances={fleet()} timing={{gapMs: 5, pollMs: 5}} />);
    unmount = view.unmount;
    await click(button(view.container, "Update the older agents"));
    await click(button(view.container, "Update 2"));
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(asked).toEqual(["dev-1:3285", "dev-2:3284"]);
    const status = view.container.querySelector("[role=status]")?.textContent;
    expect(status).toContain("1 runs the latest release already. 1 failed.");
    expect(status).toContain("--allow-update");
  });
});
