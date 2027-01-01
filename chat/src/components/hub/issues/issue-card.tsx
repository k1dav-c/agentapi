"use client";

import {memo} from "react";
import {MessageSquare, Send} from "lucide-react";
import {Button} from "@/components/ui/button";
import {formatAge} from "@/lib/format";
import type {Issue} from "@/lib/hub-issues";
import {cn} from "@/lib/utils";
import {useHubTime} from "../clock";

// How many labels a card names before "+N".
const named = 3;

// Labels are an issue's labels, the first few when most is given.
export function Labels({labels, most = labels.length, className}: {labels: readonly string[]; most?: number; className?: string}) {
  if (labels.length === 0) return null;
  return (
    <ul aria-label="Labels" className={cn("flex min-w-0 flex-wrap gap-1", className)}>
      {labels.slice(0, most).map((label) => (
        <li key={label} className="max-w-48 truncate rounded-full border px-2 text-[11px] leading-5 text-muted-foreground">
          {label}
        </li>
      ))}
      {labels.length > most && (
        <li title={labels.slice(most).join(", ")} className="text-[11px] leading-5 text-muted-foreground">
          +{labels.length - most}
        </li>
      )}
    </ul>
  );
}

// useAge is how long ago at was, in words.
export function useAge(at: string | undefined): string {
  const age = useHubTime((now) => formatAge(at, now));
  return !age ? "" : age === "now" ? "just now" : `${age} ago`;
}

// IssueCard is an open issue: its title, which opens it whole (the card
// stretches its target), whose it is, and the way to hand it to an agent.
// noAgents says why none can take it.
export const IssueCard = memo(function IssueCard({
  issue,
  selected,
  noAgents,
  onSelect,
  onHand,
}: {
  issue: Issue;
  selected: boolean;
  noAgents?: string;
  onSelect: (key: string) => void;
  onHand: (issue: Issue) => void;
}) {
  const age = useAge(issue.created_at);
  return (
    <li
      data-selected={selected || undefined}
      className={cn(
        "relative flex flex-col rounded-2xl border bg-card px-4 py-3.5 shadow-xs transition-[border-color,box-shadow,background-color] duration-200",
        "hover:border-foreground/15 hover:shadow-md has-[[data-card-title]:focus-visible]:ring-[3px] has-[[data-card-title]:focus-visible]:ring-ring/50",
        selected && "border-foreground/25 bg-accent/50 shadow-md dark:border-foreground/30",
      )}
    >
      <p className="flex items-baseline gap-2 text-xs text-muted-foreground">
        <span className="min-w-0 truncate font-mono">{issue.key}</span>
        <span className="ml-auto shrink-0 tabular-nums">{age}</span>
      </p>
      <button
        type="button"
        data-card-title
        data-issue-key={issue.key}
        onClick={() => onSelect(issue.key)}
        aria-current={selected || undefined}
        className="mt-1 line-clamp-2 text-left text-[15px] leading-snug font-medium text-pretty outline-none after:absolute after:inset-0 after:rounded-2xl after:content-[''] [overflow-wrap:anywhere]"
      >
        {issue.title}
      </button>
      <Labels labels={issue.labels} most={named} className="mt-2" />
      <div className="mt-3 flex items-center gap-3 text-xs text-muted-foreground">
        <span className="min-w-0 truncate">{issue.user?.login}</span>
        {issue.comments > 0 && (
          <span className="inline-flex shrink-0 items-center gap-1 tabular-nums">
            <MessageSquare className="size-3.5" aria-hidden="true" />
            {issue.comments}
            <span className="sr-only">{issue.comments === 1 ? "comment" : "comments"}</span>
          </span>
        )}
        <Button type="button" variant="outline" size="sm" className="relative z-10 ml-auto h-8 shrink-0" disabled={!!noAgents} title={noAgents} onClick={() => onHand(issue)}>
          <Send className="size-3.5" aria-hidden="true" /> Hand out
          <span className="sr-only">{issue.key}</span>
        </Button>
      </div>
    </li>
  );
});
