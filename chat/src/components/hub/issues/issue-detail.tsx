"use client";

import {useEffect, useMemo, useRef} from "react";
import {ArrowLeft, Github, Send, X} from "lucide-react";
import {Button} from "@/components/ui/button";
import {getErrorMessage} from "@/lib/error-utils";
import {createGitHubAPI, issueText, type GitHubComment, type Issue} from "@/lib/hub-issues";
import {useLoaded} from "@/lib/use-loaded";
import {ReadError} from "../read-error";
import {sectionClass} from "../styles";
import {CommentForm} from "./comment-form";
import {Labels, useAge} from "./issue-card";
import {IssueText} from "./issue-text";

// IssueDetail is one issue whole: what it says, its comments and a new one,
// and the way to hand it to an agent. As a panel beside the list, or a
// sheet over it on a narrow screen (back instead of close).
export function IssueDetail({
  root,
  issue,
  noAgents,
  onHand,
  onCommented,
  onClose,
  sheet,
}: {
  root: string;
  issue: Issue;
  noAgents?: string;
  onHand: (issue: Issue) => void;
  onCommented: () => void;
  onClose: () => void;
  sheet: boolean;
}) {
  const {repo, number} = issue;
  const api = useMemo(() => createGitHubAPI(root), [root]);
  const read = useMemo(() => () => api.comments({repo, number}), [api, repo, number]);
  const [comments, load, set] = useLoaded<GitHubComment[]>(read);
  useEffect(load, [load]);
  const title = useRef<HTMLHeadingElement>(null);
  // A new issue's detail reads from its title.
  useEffect(() => title.current?.focus({preventScroll: true}), [issue.key]);
  const age = useAge(issue.created_at);
  const list = comments?.data ?? [];
  return (
    <div className="flex h-full min-h-0 flex-col" data-issue-detail>
      <header className="flex items-center gap-2 border-b px-5 pt-[max(0.75rem,env(safe-area-inset-top))] pb-3">
        <Button variant="ghost" size="icon" className="-ml-2 size-9 shrink-0 rounded-full text-muted-foreground" onClick={onClose} aria-label={sheet ? "Back to the issues" : "Close the issue"}>
          {sheet ? <ArrowLeft className="size-4" /> : <X className="size-4" />}
        </Button>
        <p className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground">{issue.key}</p>
        <Button variant="ghost" size="sm" asChild className="shrink-0 text-muted-foreground">
          <a href={issue.html_url} target="_blank" rel="noreferrer" aria-label="Open the issue on GitHub">
            <Github className="size-4" /> <span className="max-sm:sr-only">GitHub</span>
          </a>
        </Button>
        <Button size="sm" className="shrink-0 rounded-full" disabled={!!noAgents} title={noAgents} onClick={() => onHand(issue)}>
          <Send className="size-3.5" aria-hidden="true" /> Hand to an agent
        </Button>
      </header>
      <div className="min-h-0 flex-1 space-y-6 overflow-y-auto overscroll-contain px-5 py-5 pb-[max(1.25rem,env(safe-area-inset-bottom))]">
        <section aria-label="The issue">
          <h2 ref={title} tabIndex={-1} className="text-[22px] leading-tight font-semibold tracking-tight text-balance outline-none [overflow-wrap:anywhere]">
            {issue.title}
          </h2>
          <p className="mt-1.5 text-xs text-muted-foreground">{[issue.user?.login, age && `opened ${age}`].filter(Boolean).join(" · ")}</p>
          <Labels labels={issue.labels} className="mt-2.5" />
          <div className="mt-4">{issueText(issue.body ?? "") ? <IssueText body={issue.body} /> : <p className="text-sm text-muted-foreground">It has no description.</p>}</div>
        </section>
        <section aria-label="Comments" aria-busy={comments?.state === "loading"}>
          <h3 className={sectionClass}>
            Comments{list.length > 0 && <span className="tabular-nums opacity-60"> {list.length}</span>}
          </h3>
          {comments?.state === "error" ? (
            <ReadError what="Couldn't read the comments" error={getErrorMessage(comments.error)} onRetry={load} className="mt-2.5" />
          ) : !comments?.data ? (
            issue.comments > 0 && <div className="mt-2.5 h-16 animate-pulse rounded-xl bg-muted" aria-hidden="true" />
          ) : (
            list.length > 0 && (
              <ol className="mt-2.5 space-y-2.5">
                {list.map((comment) => (
                  <Comment key={comment.id} comment={comment} />
                ))}
              </ol>
            )
          )}
          <CommentForm
            root={root}
            issue={issue}
            from="issue"
            className="mt-3"
            onCommented={(comment) => {
              if (comments?.data) set([...comments.data, comment]);
              else load();
              onCommented();
            }}
          />
        </section>
      </div>
    </div>
  );
}

function Comment({comment}: {comment: GitHubComment}) {
  const age = useAge(comment.created_at);
  return (
    <li className="rounded-xl border bg-card px-3.5 py-3">
      <p className="mb-1.5 flex items-baseline gap-2 text-xs text-muted-foreground">
        <span className="min-w-0 truncate font-medium text-foreground">{comment.user?.login}</span>
        <a href={comment.html_url} target="_blank" rel="noreferrer" className="ml-auto shrink-0 underline-offset-4 hover:underline">
          {age || "on GitHub"}
        </a>
      </p>
      <IssueText body={comment.body} />
    </li>
  );
}
