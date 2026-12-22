import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import type {GitChanges, GitDraft, GitDraftKind} from "@/lib/git-changes";
import {ApiError} from "@/lib/http";
import {withDOM} from "@/test/dom";
import {button, click, mount, settle} from "@/test/render";
import {GitChangesPanel, type GitChangesCalls} from "./git-changes";
import {recordInsights} from "@/test/insights";

withDOM();

let unmount: (() => Promise<void>) | undefined;
afterEach(async () => {
  await unmount?.();
  unmount = undefined;
});

const repo = (overrides: Partial<GitChanges> = {}): GitChanges => ({
  repo: true,
  root: "/w",
  branch: "feat/x",
  base: "origin/main",
  ahead: 1,
  files: [
    {path: "a.go", area: "staged", change: "modified"},
    {path: "b.go", area: "unstaged", change: "deleted"},
  ],
  truncated: false,
  can_draft: true,
  drafting: false,
  ...overrides,
});

async function show(changes: GitChanges, draft: (kind: GitDraftKind, stagedOnly?: boolean) => Promise<GitDraft> = async (kind) => ({kind, text: "Fix it", files: 1, truncated: false})) {
  const log: string[] = [];
  const opened: string[] = [];
  const sent: string[] = [];
  const calls: GitChangesCalls = {
    getGitChanges: async () => (log.push("changes"), changes),
    draftGit: (kind, stagedOnly) => (log.push(`draft ${kind} ${stagedOnly === true}`), draft(kind, stagedOnly)),
    sendMessage: async (message) => (sent.push(message), {ok: true, queued: false, steered: false}),
  };
  const view = await mount(<GitChangesPanel active calls={calls} onOpenFile={(path) => opened.push(path)} onSent={() => log.push("sent")} />);
  unmount = view.unmount;
  await settle();
  return {container: view.container, log, opened, sent};
}

describe("GitChangesPanel", () => {
  test("lists the changes by area; a file opens its diff", async () => {
    const {container, opened} = await show(repo());
    expect(container.querySelector("[data-git-summary]")?.textContent).toBe("On feat/x · 1 commit ahead of origin/main · 2 changes");
    expect([...container.querySelectorAll("section h3")].map((h) => h.textContent)).toEqual(["Staged 1", "Unstaged 1", "Draft with the agent"]);
    await click(button(container, "Show the changes of b.go"));
    expect(opened).toEqual(["/w/b.go"]);
  });

  test("not a repository, and no changes", async () => {
    let view = await show(repo({repo: false, files: []}));
    expect(view.container.textContent).toContain("isn't in a git repository");
    await unmount?.();
    view = await show(repo({files: [], ahead: 0}));
    expect(view.container.textContent).toContain("No uncommitted changes.");
    expect(button(view.container, "Draft commit message")?.disabled).toBe(true);
    expect(button(view.container, "Draft PR description")?.disabled).toBe(true);
  });

  test("an agent that can't draft has no buttons", async () => {
    const {container} = await show(repo({can_draft: false}));
    expect(button(container, "Draft commit message")).toBeUndefined();
  });

  test("drafts a commit message for the staged changes, edits it and sends it", async () => {
    const {container, log, sent} = await show(repo());
    const checkbox = container.querySelector<HTMLInputElement>("input[type=checkbox]")!;
    expect(checkbox.checked).toBe(true);
    await click(button(container, "Draft commit message"));
    await settle();
    expect(log).toContain("draft commit true");
    const area = container.querySelector("textarea")!;
    expect(area.value).toBe("Fix it");
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(area, "Fix it properly");
      area.dispatchEvent(new Event("input", {bubbles: true}));
    });
    await click(button(container, "Ask the agent to commit with it"));
    await settle();
    expect(sent).toHaveLength(1);
    expect(sent[0]).toStartWith("Please commit the staged changes");
    expect(sent[0]).toContain("```text\nFix it properly\n```");
    expect(log.at(-1)).toBe("sent");
  });

  test("a pull request draft sends its title and body", async () => {
    const {container, sent} = await show(repo(), async () => ({kind: "pr", title: "Add x", body: "Adds x.", base: "origin/main", files: 2, truncated: true}));
    await click(button(container, "Draft PR description"));
    await settle();
    expect(container.querySelector("textarea")!.value).toBe("Add x\n\nAdds x.");
    expect(container.textContent).toContain("The agent saw only part of the changes");
    await click(button(container, "Ask the agent to open the PR with it"));
    await settle();
    expect(sent[0]).toStartWith("Please open a pull request against `main`");
    expect(sent[0]).toContain("Title:\n```text\nAdd x\n```");
  });

  test("a failed draft says why", async () => {
    const {container} = await show(repo(), async () => {
      throw new ApiError("claude: exit status 1: Please run /login", 502);
    });
    await click(button(container, "Draft commit message"));
    await settle();
    expect(container.querySelector("[role=alert]")?.textContent).toBe("claude: exit status 1: Please run /login");
  });

  test("Refresh reads the changes again", async () => {
    const {container, log} = await show(repo());
    await click(button(container, "Refresh the changes"));
    await settle();
    expect(log.filter((entry) => entry === "changes")).toHaveLength(2);
  });
});

describe("the Changes tab's insights", () => {
  test("a draft counts by its kind and result; asking the agent counts by the draft's kind", async () => {
    const insights = recordInsights();
    let fail = true;
    const {container} = await show(repo(), async (kind) => {
      if (fail) throw new ApiError("no", 502);
      return {kind, text: "Fix it", files: 1, truncated: false};
    });
    await click(button(container, "Draft commit message"));
    await settle();
    fail = false;
    await click(button(container, "Draft commit message"));
    await settle();
    await click(button(container, "Ask the agent to commit with it"));
    await settle();
    expect(await insights.events()).toEqual([
      {name: "changes.draft", variant: "commit", result: "error", error: "server"},
      {name: "changes.draft", variant: "commit", result: "done"},
      {name: "changes.commit", variant: "commit"},
    ]);
    insights.stop();
  });
});
