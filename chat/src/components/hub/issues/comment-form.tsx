"use client";

import {useId, useMemo, useState, type FormEvent} from "react";
import {MessageSquarePlus} from "lucide-react";
import TextareaAutosize from "react-textarea-autosize";
import {toast} from "sonner";
import {Button} from "@/components/ui/button";
import {getErrorMessage} from "@/lib/error-utils";
import {noteToastError} from "@/lib/hub-insights";
import {createGitHubAPI, issueKey, MAX_BODY, type GitHubComment, type IssueRef} from "@/lib/hub-issues";
import {errorCode, statusOf, track} from "@/lib/insights";
import {isImeComposing} from "@/lib/keys";
import {cn} from "@/lib/utils";

// What is typed on an issue and not sent, kept while another is open.
const drafts = new Map<string, string>();

// CommentForm writes a comment on a GitHub issue, as the hub's app: from
// the issue, or from a task about it (from), whose reply it starts with
// (initial). What was typed stays when it fails.
export function CommentForm({
  root,
  issue,
  from,
  initial = "",
  autoFocus = false,
  onCommented,
  onCancel,
  className,
}: {
  root: string;
  issue: IssueRef;
  from: "issue" | "task";
  initial?: string;
  autoFocus?: boolean;
  onCommented: (comment: GitHubComment) => void;
  onCancel?: () => void;
  className?: string;
}) {
  const api = useMemo(() => createGitHubAPI(root), [root]);
  const [busy, setBusy] = useState(false);
  const label = useId();
  const key = issueKey(issue);
  const [text, setTextState] = useState(() => (from === "issue" && drafts.get(key)) || initial);
  const setText = (next: string) => {
    setTextState(next);
    if (from === "issue") drafts.set(key, next);
  };
  const long = [...text.trim()].length > MAX_BODY;
  const send = async (event: FormEvent | React.KeyboardEvent) => {
    event.preventDefault();
    const body = text.trim();
    if (!body || long || busy) return;
    setBusy(true);
    try {
      const comment = await api.comment(issue, body);
      track("hub.issue_comment", {variant: from, result: "done"});
      toast.success(`Commented on ${key}`, comment.html_url ? {action: {label: "Open", onClick: () => window.open(comment.html_url, "_blank", "noreferrer")}} : undefined);
      setText("");
      onCommented(comment);
    } catch (error) {
      track("hub.issue_comment", {variant: from, result: "error", error: errorCode(statusOf(error))});
      noteToastError(toast.error(`Couldn't comment on ${key}`, {description: getErrorMessage(error)}), error);
    } finally {
      setBusy(false);
    }
  };
  return (
    <form onSubmit={(event) => void send(event)} className={cn("grid gap-2", className)} data-comment-form>
      <label htmlFor={label} className="sr-only">
        Comment on {key}
      </label>
      <TextareaAutosize
        id={label}
        autoFocus={autoFocus}
        minRows={2}
        maxRows={12}
        value={text}
        disabled={busy}
        aria-invalid={long || undefined}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Enter" && (event.metaKey || event.ctrlKey) && !isImeComposing(event)) void send(event);
          if (event.key === "Escape" && onCancel) {
            event.stopPropagation();
            onCancel();
          }
        }}
        placeholder="Write a comment"
        className="w-full resize-none rounded-lg border bg-background px-2.5 py-2 text-base leading-6 outline-none focus:border-ring focus:ring-2 focus:ring-ring/20 aria-invalid:border-destructive sm:text-sm sm:leading-5"
      />
      <div className="flex flex-wrap items-center justify-end gap-2">
        <p className={cn("min-w-0 flex-1 text-xs", long ? "text-state-fault" : "text-muted-foreground")}>{long ? "Too long for GitHub: 65,536 characters at most." : "Everyone who sees the issue reads it, from the hub's app."}</p>
        {onCancel && (
          <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={onCancel}>
            Cancel
          </Button>
        )}
        <Button type="submit" size="sm" disabled={busy || long || !text.trim()}>
          <MessageSquarePlus className="size-3.5" aria-hidden="true" />
          {busy ? "Sending…" : "Comment"}
        </Button>
      </div>
    </form>
  );
}
