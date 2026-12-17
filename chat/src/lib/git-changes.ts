// The Explorer's Changes tab: the uncommitted changes in the agent's
// working directory (GET /git/changes) and the commit message or pull
// request description the agent's CLI drafts from them (POST /git/draft).
// Tendyard never commits or pushes: the draft goes to the agent as a
// normal message.
import type {components} from "./api-schema";

type Schemas = components["schemas"];
type Body<T> = Omit<T, "$schema">;

export type GitChanges = Body<Schemas["GitChangesResponseBody"]>;
export type GitChangedFile = Schemas["GitChangedFile"];
export type GitChangeArea = Schemas["GitChangeArea"];
export type GitChangeKind = Schemas["GitChangeKind"];
export type GitDraftKind = Schemas["GitDraftKind"];
export type GitDraft = Body<Schemas["GitDraftResponseBody"]>;

// The groups the tab shows, in order, with their headings.
export const AREAS: {area: GitChangeArea; label: string}[] = [
  {area: "conflicted", label: "Conflicted"},
  {area: "staged", label: "Staged"},
  {area: "unstaged", label: "Unstaged"},
  {area: "untracked", label: "Untracked"},
];

export interface ChangeGroup {
  area: GitChangeArea;
  label: string;
  files: GitChangedFile[];
}

// groupChanges returns the files by area, in AREAS' order, without the
// empty groups, each sorted by path.
export function groupChanges(files: readonly GitChangedFile[]): ChangeGroup[] {
  return AREAS.flatMap(({area, label}) => {
    const inArea = files.filter((file) => file.area === area).sort((a, b) => a.path.localeCompare(b.path));
    return inArea.length > 0 ? [{area, label, files: inArea}] : [];
  });
}

// The letter each change shows with, as git status has it.
export const CHANGE_LETTER: Record<GitChangeKind, string> = {
  modified: "M",
  added: "A",
  deleted: "D",
  type_changed: "T",
  untracked: "U",
  conflicted: "!",
};

// filePath is the path the file viewer opens for a changed file: absolute,
// under the repository's top directory (the viewer refuses one outside the
// working directory).
export function filePath(root: string, path: string): string {
  return `${root.replace(/\/+$/, "")}/${path}`;
}

// The message the agent gets for "Ask the agent to commit with it".
export function commitInstruction(message: string, stagedOnly: boolean): string {
  const what = stagedOnly ? "the staged changes" : "the changes in the working directory";
  return [
    `Please commit ${what} with this commit message. Don't push, and don't change the message unless it is wrong about the changes.`,
    "",
    "```text",
    message.trim(),
    "```",
  ].join("\n");
}

// The message the agent gets for "Ask the agent to open the PR with it".
export function prInstruction(title: string, body: string, base?: string): string {
  const onto = base ? ` against \`${base.replace(/^origin\//, "")}\`` : "";
  return [
    `Please open a pull request${onto} with this title and description. Commit anything uncommitted that belongs in it first, then push the branch.`,
    "",
    "Title:",
    "```text",
    title.trim(),
    "```",
    "",
    "Description:",
    "````markdown",
    body.trim(),
    "````",
  ].join("\n");
}

// The text a draft gives the textarea: the commit message, or the pull
// request's title on the first line and its body after a blank line.
export function draftText(draft: GitDraft): string {
  if (draft.kind === "pr") return `${draft.title ?? ""}\n\n${draft.body ?? ""}`.trim();
  return (draft.text ?? "").trim();
}

// splitPR reads the edited textarea of a pull request draft back: the
// first line is the title, the rest the body.
export function splitPR(text: string): {title: string; body: string} {
  const trimmed = text.trim();
  const newline = trimmed.indexOf("\n");
  if (newline < 0) return {title: trimmed.replace(/^#+\s*/, ""), body: ""};
  return {title: trimmed.slice(0, newline).trim().replace(/^#+\s*/, ""), body: trimmed.slice(newline + 1).trim()};
}

// draftRefusal is what the tab says of a draft that failed, by its status.
export function draftRefusal(status: number, message: string): string {
  switch (status) {
    case 409:
      return "Another draft is being written; try again when it is done.";
    case 501:
      return "This agent can't draft here; Claude Code and Codex can.";
    case 504:
      return "The agent didn't finish the draft in 90 seconds.";
    default:
      return message;
  }
}

// summary is the line under the tab's heading: the branch, its upstream
// and how far it is ahead of the base.
export function summary(changes: GitChanges): string {
  const parts = [changes.branch ? `On ${changes.branch}` : changes.head ? `Detached at ${changes.head.slice(0, 7)}` : "No commits yet"];
  if (changes.base) parts.push(`${changes.ahead} ${changes.ahead === 1 ? "commit" : "commits"} ahead of ${changes.base}`);
  const count = changes.files?.length ?? 0;
  parts.push(count === 0 ? "no changes" : `${changes.truncated ? "over " : ""}${count} ${count === 1 ? "change" : "changes"}`);
  return parts.join(" · ");
}
