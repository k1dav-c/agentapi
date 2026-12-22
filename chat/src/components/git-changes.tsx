"use client";

import {useCallback, useEffect, useState} from "react";
import {Copy, FileDiff, GitCommitHorizontal, GitPullRequest, LoaderCircle, RefreshCw, Send} from "lucide-react";
import {toast} from "sonner";
import {copyText} from "@/lib/clipboard";
import {getErrorMessage} from "@/lib/error-utils";
import {
  CHANGE_LETTER,
  commitInstruction,
  draftRefusal,
  draftText,
  filePath,
  groupChanges,
  prInstruction,
  splitPR,
  summary,
  type GitChangedFile,
  type GitChanges,
  type GitDraft,
  type GitDraftKind,
} from "@/lib/git-changes";
import type {SendResult} from "@/lib/chat-api";
import {ApiError} from "@/lib/http";
import {cn} from "@/lib/utils";
import {errorCode, statusOf, track} from "@/lib/insights";
import {useChatActions} from "./chat-provider";
import {useFileViewer} from "./file-viewer-context";
import {useChatSuspended} from "./use-chat-activity";
import {Empty} from "./explorer-empty";
import {Button} from "./ui/button";

// The calls the tab makes (lib/chat-api.ts).
export interface GitChangesCalls {
  getGitChanges: () => Promise<GitChanges>;
  draftGit: (kind: GitDraftKind, stagedOnly?: boolean) => Promise<GitDraft>;
  sendMessage: (message: string) => Promise<SendResult>;
}

// A draft in the textarea, as the user edits it.
interface Draft {
  kind: GitDraftKind;
  text: string;
  stagedOnly: boolean;
  base?: string;
  files: number;
  truncated: boolean;
}

interface GitChangesPanelProps {
  // Whether the tab shows: it reads the changes each time it opens.
  active: boolean;
  calls: GitChangesCalls;
  // Opens a changed file's diff; undefined without a file viewer.
  onOpenFile?: (path: string) => void;
  // The draft went to the agent (the Explorer closes).
  onSent?: () => void;
}

// GitChangesPanel is the Explorer's Changes tab: the uncommitted changes,
// grouped, and the commit message or pull request description the agent's
// CLI drafts from them, which the user edits, copies or sends to the agent
// as a message. Tendyard itself never commits or pushes.
export function GitChangesPanel({active, calls, onOpenFile, onSent}: GitChangesPanelProps) {
  const {getGitChanges, draftGit, sendMessage} = calls;
  const [changes, setChanges] = useState<GitChanges>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [drafting, setDrafting] = useState<GitDraftKind | null>(null);
  const [draftError, setDraftError] = useState("");
  const [draft, setDraft] = useState<Draft | null>(null);
  const [stagedOnly, setStagedOnly] = useState<boolean | null>(null);
  const [sending, setSending] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setChanges(await getGitChanges());
      setError("");
    } catch (failure) {
      setError(getErrorMessage(failure));
    } finally {
      setLoading(false);
    }
  }, [getGitChanges]);
  useEffect(() => {
    if (active) void load();
  }, [active, load]);

  const files = changes?.files ?? [];
  const hasStaged = files.some((file) => file.area === "staged");
  const hasOthers = files.some((file) => file.area !== "staged");
  // Staged only by default when something is staged.
  const onlyStaged = hasStaged && (stagedOnly ?? true);

  const runDraft = async (kind: GitDraftKind) => {
    const staged = kind === "commit" && onlyStaged;
    setDrafting(kind);
    setDraftError("");
    try {
      const answer = await draftGit(kind, staged);
      setDraft({kind, text: draftText(answer), stagedOnly: staged, base: answer.base, files: answer.files, truncated: answer.truncated});
      track("changes.draft", {variant: kind, result: "done"});
    } catch (failure) {
      track("changes.draft", {variant: kind, result: "error", error: errorCode(statusOf(failure))});
      setDraftError(failure instanceof ApiError ? draftRefusal(failure.status, failure.message) : getErrorMessage(failure));
    } finally {
      setDrafting(null);
    }
  };

  const copy = async () => {
    if (!draft) return;
    try {
      await copyText(draft.text);
      toast.success("Copied");
    } catch (failure) {
      toast.error(getErrorMessage(failure));
    }
  };

  const send = async () => {
    if (!draft || !draft.text.trim()) return;
    const message = draft.kind === "pr"
      ? prInstruction(splitPR(draft.text).title, splitPR(draft.text).body, draft.base)
      : commitInstruction(draft.text, draft.stagedOnly);
    setSending(true);
    track("changes.commit", {variant: draft.kind});
    try {
      await sendMessage(message);
      toast.success("Sent to the agent");
      setDraft(null);
      onSent?.();
    } catch (failure) {
      toast.error(getErrorMessage(failure));
    } finally {
      setSending(false);
    }
  };

  if (!changes) {
    return (
      <div className="space-y-3">
        {error ? <p className="text-sm text-destructive" role="alert">{error}</p> : <Empty text="Reading the changes…" />}
        {error && <RefreshButton loading={loading} onClick={() => void load()} />}
      </div>
    );
  }
  if (!changes.repo) {
    return (
      <div className="space-y-3">
        <Empty text="The agent's working directory isn't in a git repository." />
        <RefreshButton loading={loading} onClick={() => void load()} />
      </div>
    );
  }

  const groups = groupChanges(files);
  const busy = drafting !== null || changes.drafting;
  return (
    <div className="space-y-5">
      <div className="flex items-start gap-2">
        <div className="min-w-0 flex-1">
          <p className="break-words text-sm text-muted-foreground" data-git-summary>{summary(changes)}</p>
          {error && <p className="mt-1 text-sm text-destructive" role="alert">{error}</p>}
        </div>
        <RefreshButton loading={loading} onClick={() => void load()} />
      </div>

      {groups.length === 0 && <Empty text="No uncommitted changes." />}
      {groups.map((group) => (
        <section key={group.area} aria-label={group.label}>
          <h3 className="mb-1 text-[11px] font-semibold uppercase text-muted-foreground">
            {group.label} <span className="font-normal">{group.files.length}</span>
          </h3>
          <ul className="divide-y">
            {group.files.map((file) => (
              <li key={`${file.area}-${file.path}`}>
                <ChangedFile file={file} onOpen={onOpenFile ? () => onOpenFile(filePath(changes.root ?? "", file.path)) : undefined} />
              </li>
            ))}
          </ul>
        </section>
      ))}
      {changes.truncated && <p className="text-xs text-muted-foreground">Only the first 1,000 changes are listed.</p>}

      {changes.can_draft && (
        <section className="space-y-3 border-t pt-4" aria-label="Drafts">
          <h3 className="text-sm font-semibold">Draft with the agent</h3>
          <p className="text-sm text-muted-foreground">
            The agent&apos;s CLI runs once on the changes, outside this conversation. Nothing is committed or pushed.
          </p>
          {hasStaged && hasOthers && (
            <label className="flex items-center gap-2 text-sm">
              <input type="checkbox" checked={onlyStaged} onChange={(event) => setStagedOnly(event.target.checked)} />
              Commit message for the staged changes only
            </label>
          )}
          <div className="flex flex-wrap gap-2">
            <Button type="button" variant="outline" disabled={busy || files.length === 0} onClick={() => void runDraft("commit")}>
              {drafting === "commit" ? <LoaderCircle className="animate-spin" /> : <GitCommitHorizontal />}
              Draft commit message
            </Button>
            <Button type="button" variant="outline" disabled={busy || !changes.base || (files.length === 0 && changes.ahead === 0)} onClick={() => void runDraft("pr")}>
              {drafting === "pr" ? <LoaderCircle className="animate-spin" /> : <GitPullRequest />}
              Draft PR description
            </Button>
          </div>
          {busy && (
            <p className="text-sm text-muted-foreground" role="status">
              {drafting ? "Drafting… the agent can take up to a minute." : "A draft is being written."}
            </p>
          )}
          {!changes.base && <p className="text-xs text-muted-foreground">No base branch found for a pull request (origin/main, main, …).</p>}
          {draftError && <p className="whitespace-pre-wrap break-words text-sm text-destructive" role="alert">{draftError}</p>}
          {draft && (
            <div className="space-y-2">
              <label className="block text-sm font-medium" htmlFor="git-draft">
                {draft.kind === "pr" ? "Pull request (first line: title)" : "Commit message"}
              </label>
              <textarea
                id="git-draft"
                value={draft.text}
                onChange={(event) => setDraft({...draft, text: event.target.value})}
                rows={draft.kind === "pr" ? 14 : 6}
                className="w-full resize-y rounded-md border bg-card px-2.5 py-2 font-mono text-xs leading-5 outline-none focus:ring-2 focus:ring-ring"
              />
              {draft.truncated && (
                <p className="text-xs text-muted-foreground">The agent saw only part of the changes: they were too large.</p>
              )}
              <div className="flex flex-wrap gap-2">
                <Button type="button" variant="outline" onClick={() => void copy()}>
                  <Copy />
                  Copy
                </Button>
                <Button type="button" disabled={sending || !draft.text.trim()} onClick={() => void send()}>
                  {sending ? <LoaderCircle className="animate-spin" /> : <Send />}
                  {draft.kind === "pr" ? "Ask the agent to open the PR with it" : "Ask the agent to commit with it"}
                </Button>
              </div>
            </div>
          )}
        </section>
      )}
    </div>
  );
}

function RefreshButton({loading, onClick}: {loading: boolean; onClick: () => void}) {
  return (
    <Button type="button" size="icon" variant="ghost" className="size-8 shrink-0" disabled={loading} onClick={onClick} title="Refresh" aria-label="Refresh the changes">
      <RefreshCw className={cn(loading && "animate-spin")} />
    </Button>
  );
}

// The colors of the change letters.
const LETTER_CLASS: Record<GitChangedFile["change"], string> = {
  modified: "text-amber-600 dark:text-amber-400",
  added: "text-emerald-600 dark:text-emerald-400",
  untracked: "text-emerald-600 dark:text-emerald-400",
  deleted: "text-red-600 dark:text-red-400",
  type_changed: "text-sky-600 dark:text-sky-400",
  conflicted: "text-red-600 dark:text-red-400",
};

function ChangedFile({file, onOpen}: {file: GitChangedFile; onOpen?: () => void}) {
  const content = (
    <>
      <span className={cn("w-3 shrink-0 font-mono text-xs font-semibold leading-5", LETTER_CLASS[file.change])} title={file.change.replace("_", " ")}>
        {CHANGE_LETTER[file.change]}
      </span>
      <span className="min-w-0 flex-1 break-all font-mono text-xs leading-5">{file.path}</span>
      {onOpen && <FileDiff className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />}
    </>
  );
  if (!onOpen) return <div className="flex items-start gap-2 px-1 py-2">{content}</div>;
  return (
    <button
      type="button"
      aria-haspopup="dialog"
      aria-label={`Show the changes of ${file.path}`}
      className="flex min-h-10 w-full items-start gap-2 rounded-sm px-1 py-2 text-left outline-none hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring"
      onClick={onOpen}
    >
      {content}
    </button>
  );
}

// GitChangesTab is GitChangesPanel with the chat's calls and file viewer;
// a suspended chat (lib/chat-activity.ts) reads nothing.
export function GitChangesTab({active, onSent}: {active: boolean; onSent?: () => void}) {
  const {getGitChanges, draftGit, sendMessage} = useChatActions();
  const fileViewer = useFileViewer();
  const suspended = useChatSuspended();
  return (
    <GitChangesPanel
      active={active && !suspended}
      calls={{getGitChanges, draftGit, sendMessage: (message) => sendMessage(message)}}
      onOpenFile={fileViewer ? (path) => fileViewer.open({path, tab: "diff"}) : undefined}
      onSent={onSent}
    />
  );
}
