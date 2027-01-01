"use client";

import {useState} from "react";
import {MessageSquarePlus} from "lucide-react";
import {Button} from "@/components/ui/button";
import {issueKey, MAX_BODY, type IssueRef} from "@/lib/hub-issues";
import {useHubGitHub} from "../use-hub-github";
import {sectionClass} from "../styles";
import {CommentForm} from "./comment-form";

// TaskComment writes on the issue a task is about: a comment that starts
// with the task's reply, to edit before it goes. Nothing while the hub's
// app doesn't reach the issue's repository.
export function TaskComment({root, issue, reply}: {root: string; issue: IssueRef; reply: string}) {
  const {repos} = useHubGitHub(root);
  const [writing, setWriting] = useState(false);
  const reached = repos.state === "ready" && repos.data.some((repo) => repo.full_name.toLowerCase() === issue.repo.toLowerCase());
  if (!reached) return null;
  return (
    <section aria-label="The issue">
      <h3 className={sectionClass}>Issue</h3>
      <div className="mt-2 flex flex-wrap items-center gap-2">
        <a href={`https://github.com/${issue.repo}/issues/${issue.number}`} target="_blank" rel="noreferrer" className="min-w-0 flex-1 truncate font-mono text-xs underline underline-offset-4">
          {issueKey(issue)}
        </a>
        {!writing && (
          <Button type="button" variant="outline" size="sm" onClick={() => setWriting(true)}>
            <MessageSquarePlus className="size-3.5" aria-hidden="true" /> {reply ? "Comment with the reply…" : "Comment…"}
          </Button>
        )}
      </div>
      {writing && (
        <CommentForm
          root={root}
          issue={issue}
          from="task"
          initial={[...reply.trim()].slice(0, MAX_BODY).join("")}
          autoFocus
          className="mt-2.5"
          onCommented={() => setWriting(false)}
          onCancel={() => setWriting(false)}
        />
      )}
    </section>
  );
}
