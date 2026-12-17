import {describe, expect, test} from "bun:test";
import {
  commitInstruction,
  draftRefusal,
  draftText,
  filePath,
  groupChanges,
  prInstruction,
  splitPR,
  summary,
  type GitChanges,
} from "./git-changes";

const changes = (overrides: Partial<GitChanges> = {}): GitChanges => ({
  repo: true,
  root: "/w",
  branch: "feat/x",
  ahead: 2,
  base: "origin/main",
  files: [],
  truncated: false,
  can_draft: true,
  drafting: false,
  ...overrides,
});

describe("groupChanges", () => {
  test("groups by area in order, sorted, without empty groups", () => {
    const groups = groupChanges([
      {path: "z.go", area: "untracked", change: "untracked"},
      {path: "b.go", area: "staged", change: "modified"},
      {path: "a.go", area: "staged", change: "added"},
      {path: "c.go", area: "conflicted", change: "conflicted"},
    ]);
    expect(groups.map((g) => [g.label, g.files.map((f) => f.path)])).toEqual([
      ["Conflicted", ["c.go"]],
      ["Staged", ["a.go", "b.go"]],
      ["Untracked", ["z.go"]],
    ]);
  });
});

test("filePath joins the repository's root", () => {
  expect(filePath("/home/me/app/", "src/a.go")).toBe("/home/me/app/src/a.go");
  expect(filePath("/home/me/app", "a.go")).toBe("/home/me/app/a.go");
});

describe("instructions", () => {
  test("commit: the message in a block, nothing pushed", () => {
    const text = commitInstruction("Fix login\n\nWhy.\n", true);
    expect(text).toStartWith("Please commit the staged changes with this commit message. Don't push");
    expect(text).toEndWith("```text\nFix login\n\nWhy.\n```");
    expect(commitInstruction("x", false)).toContain("the changes in the working directory");
  });

  test("pull request: title and body, against the base without its remote", () => {
    const text = prInstruction("Add login", "## Summary\n\n```go\nx\n```", "origin/main");
    expect(text).toStartWith("Please open a pull request against `main` with this title and description.");
    expect(text).toContain("Title:\n```text\nAdd login\n```");
    // A longer fence, so the body's own code blocks stay inside it.
    expect(text).toEndWith("````markdown\n## Summary\n\n```go\nx\n```\n````");
    expect(prInstruction("T", "B")).toStartWith("Please open a pull request with");
  });
});

test("draftText and splitPR round-trip a pull request", () => {
  const text = draftText({kind: "pr", title: "Add login", body: "It adds it.", files: 1, truncated: false});
  expect(text).toBe("Add login\n\nIt adds it.");
  expect(splitPR(text)).toEqual({title: "Add login", body: "It adds it."});
  expect(splitPR("# Only a title")).toEqual({title: "Only a title", body: ""});
  expect(draftText({kind: "commit", text: " Fix it \n", files: 1, truncated: false})).toBe("Fix it");
});

test("draftRefusal words the statuses the tab knows", () => {
  expect(draftRefusal(409, "x")).toContain("Another draft");
  expect(draftRefusal(501, "x")).toContain("Claude Code and Codex");
  expect(draftRefusal(504, "x")).toContain("90 seconds");
  expect(draftRefusal(502, "claude: exit status 1: Please run /login")).toBe("claude: exit status 1: Please run /login");
});

test("summary", () => {
  expect(summary(changes({files: [{path: "a", area: "staged", change: "added"}]}))).toBe("On feat/x · 2 commits ahead of origin/main · 1 change");
  expect(summary(changes({branch: undefined, head: "abcdef123", base: undefined}))).toBe("Detached at abcdef1 · no changes");
  expect(summary(changes({branch: undefined, ahead: 0, base: undefined, truncated: true, files: Array(1000).fill({path: "a", area: "untracked", change: "untracked"})}))).toBe("No commits yet · over 1000 changes");
});
