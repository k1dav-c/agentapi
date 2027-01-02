"use client";

import {useEffect, useMemo, useRef, useState} from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import {Plus, RefreshCw, Search, Settings2, TriangleAlert, X} from "lucide-react";
import {Button} from "@/components/ui/button";
import {getErrorMessage} from "@/lib/error-utils";
import type {HubInstance} from "@/lib/hub";
import {projectsOf} from "@/lib/hub-assign";
import {handText, type Issue} from "@/lib/hub-issues";
import {track} from "@/lib/insights";
import {useMediaQuery} from "@/lib/use-media-query";
import {useStableCallback} from "@/lib/use-stable-callback";
import {cn} from "@/lib/utils";
import {useDraft} from "../dispatch";
import {Creature} from "../creature";
import {cardGrid, PageFrame} from "../page-frame";
import {ReadError} from "../read-error";
import {IssueCard} from "./issue-card";
import {IssueDetail} from "./issue-detail";
import {NewIssueDialog} from "./new-issue-dialog";
import {ScopeMenu} from "./scope-menu";
import {ConnectGitHub, InstallApp} from "./setup";
import {recentRepos, useIssues} from "./use-issues";

function Skeleton() {
  return (
    <ul className={cardGrid} aria-hidden="true">
      {Array.from({length: 6}, (_, i) => (
        <li key={i} className="space-y-3 rounded-2xl border bg-card px-4 py-4">
          <span className="block h-2.5 w-24 animate-pulse rounded bg-muted" />
          <span className="block h-4 w-3/4 animate-pulse rounded bg-muted" />
          <span className="block h-3 w-1/3 animate-pulse rounded bg-muted" />
        </li>
      ))}
    </ul>
  );
}

// IssuesView is the hub's Issues page: the open issues of the GitHub App's
// repositories. One opens whole, with its comments, a panel beside the
// list on a wide screen and a sheet over it on a narrow one; and one goes
// to an agent through the Inbox's box (onHand), which says to whom before
// anything is sent.
export function IssuesView({
  root,
  instances,
  hidden = false,
  onHand,
  onClose,
  onGitHubSettings,
}: {
  root: string;
  instances: ReadonlyMap<string, HubInstance>;
  // An agent opened over the page: the issue's sheet goes, and is back
  // with the page.
  hidden?: boolean;
  // Opens the Inbox, whose box has the issue.
  onHand: () => void;
  onClose: () => void;
  // Opens the hub settings at GitHub.
  onGitHubSettings?: () => void;
}) {
  const [query, setQuery] = useState("");
  const d = useIssues(root, query);
  const status = d.github.state === "ready" ? d.github.data : undefined;
  const connected = !!status?.connected;
  const installed = connected && (status.installations ?? []).length > 0;
  const noAgents = useMemo(() => (projectsOf(instances.values()).length === 0 ? "No agent can take a task now" : undefined), [instances]);
  const [selectedKey, setSelectedKey] = useState<string | null>(null);
  // The one open stays while a search or another repository hides its card.
  const [opened, setOpened] = useState<Issue>();
  const selected = selectedKey === null ? undefined : (d.issues.find(({key}) => key === selectedKey) ?? (opened?.key === selectedKey ? opened : undefined));
  const [newIssue, setNewIssue] = useState(false);
  const wide = useMediaQuery("(min-width: 1280px)");
  const list = useRef<HTMLDivElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  // The keys work from the moment it opens.
  useEffect(() => title.current?.focus({preventScroll: true}), []);

  const select = useStableCallback((key: string) => {
    // The card open already closes.
    setOpened(d.issues.find((issue) => issue.key === key));
    setSelectedKey((open) => (open === key ? null : key));
  });
  const draft = useDraft();
  const hand = useStableCallback((issue: Issue) => {
    draft.handOver(handText(issue));
    track("hub.issue_hand");
    onHand();
  });
  const closeDetail = () => {
    const key = selectedKey;
    setSelectedKey(null);
    // Back to the card it opened from.
    if (key) requestAnimationFrame(() => document.querySelector<HTMLElement>(`[data-issue-key="${CSS.escape(key)}"]`)?.focus());
  };

  const onKeyDown = (event: React.KeyboardEvent) => {
    const target = event.target as HTMLElement;
    if (event.key === "Escape") {
      if (target.closest("[role=menu], [role=dialog], [role=alertdialog]")) return;
      event.stopPropagation();
      if (target.closest("input") && query) setQuery("");
      else if (selectedKey) closeDetail();
      else onClose();
      return;
    }
    if (event.metaKey || event.ctrlKey || event.altKey || target.closest("input, textarea, select, [contenteditable=true], [role=menu], [role=dialog]")) return;
    switch (event.key) {
      case "j":
      case "ArrowDown":
      case "k":
      case "ArrowUp": {
        const titles = [...(list.current?.querySelectorAll<HTMLElement>("[data-card-title]") ?? [])];
        if (titles.length === 0) return;
        event.preventDefault();
        const at = titles.indexOf(target);
        const step = event.key === "j" || event.key === "ArrowDown" ? 1 : -1;
        const next = titles[at === -1 ? (step > 0 ? 0 : titles.length - 1) : Math.min(titles.length - 1, Math.max(0, at + step))];
        next.focus();
        next.scrollIntoView({block: "nearest"});
        return;
      }
      case "n":
        if (installed) {
          event.preventDefault();
          setNewIssue(true);
        }
        return;
      case "r":
        void d.refresh();
        return;
    }
  };

  const loading = d.github.state === "loading";
  const waiting = d.listing || (d.reading && d.total === 0);
  const searching = query.trim() !== "";
  const where = d.scope || (d.repos.length > recentRepos ? `the ${recentRepos} most recent repositories` : "your repositories");

  const detail = selected && (
    <IssueDetail
      key={selected.key}
      root={root}
      issue={selected}
      noAgents={noAgents}
      onHand={hand}
      onCommented={() => d.commented(selected.repo, selected.number)}
      onClose={closeDetail}
      sheet={!wide}
    />
  );

  return (
    <div className="flex h-full min-h-0" onKeyDown={onKeyDown} data-issues-view>
      <PageFrame
        scroller={list}
        heading={title}
        title="Issues"
        note={
          loading || waiting
            ? "Reading the issues…"
            : !connected
              ? "Read your repositories' open issues here, and hand one to an agent."
              : `${d.total} open in ${where}.`
        }
        actions={
          connected && (
            <>
              {onGitHubSettings && (
                <Button variant="ghost" size="icon" className="size-9 shrink-0 rounded-full text-muted-foreground" onClick={onGitHubSettings} aria-label="GitHub settings" title="GitHub settings">
                  <Settings2 className="size-4" />
                </Button>
              )}
              <Button variant="ghost" size="icon" className="size-9 shrink-0 rounded-full text-muted-foreground" onClick={() => void d.refresh()} aria-label="Read the issues again" title="Read again (r)">
                <RefreshCw className={cn("size-4", d.reading && "animate-spin")} />
              </Button>
              {installed && (
                <Button size="sm" className="h-9 shrink-0 rounded-full px-3.5" onClick={() => setNewIssue(true)} title="New issue (n)">
                  <Plus className="size-4" /> <span className="max-sm:sr-only">New issue</span>
                </Button>
              )}
            </>
          )
        }
        bar={
          installed && (
            <div className="flex flex-wrap gap-2">
              <ScopeMenu repos={d.repos} recent={recentRepos} scope={d.scope} onScope={d.setScope} onGitHubSettings={onGitHubSettings} />
              <div className="relative min-w-48 flex-1">
                <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
                <input
                  type="search"
                  value={query}
                  maxLength={200}
                  onChange={(event) => setQuery(event.target.value)}
                  placeholder="Find by title, number, label or author"
                  aria-label="Find an issue"
                  className="h-9 w-full rounded-full border bg-card pr-9 pl-9 text-sm outline-none placeholder:text-muted-foreground/80 focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/40 [&::-webkit-search-cancel-button]:hidden"
                />
                {query && (
                  <button
                    type="button"
                    onClick={() => setQuery("")}
                    aria-label="Clear the search"
                    className="absolute top-1/2 right-1 flex size-7 -translate-y-1/2 items-center justify-center rounded-full text-muted-foreground hover:text-foreground"
                  >
                    <X className="size-4" />
                  </button>
                )}
              </div>
            </div>
          )
        }
      >
        {d.github.state === "error" && <ReadError what="Couldn't read the hub's GitHub setup" error={getErrorMessage(d.github.error)} onRetry={() => void d.retryGitHub()} className="mb-4" />}
        {d.reposError && <ReadError what="Couldn't list the app's repositories" error={d.reposError} onRetry={() => void d.retryGitHub()} className="mb-4" />}
        {d.failed.length > 0 && (
          <p role="alert" className="mb-4 flex items-center gap-2 text-sm text-state-fault">
            <TriangleAlert className="size-4 shrink-0" aria-hidden="true" />
            <span className="min-w-0 flex-1 truncate" title={d.failed.map(({repo, error}) => `${repo}: ${error}`).join("\n")}>
              Couldn&apos;t read the issues of {d.failed.map(({repo}) => repo).join(", ")}
            </span>
            <button type="button" className="shrink-0 font-medium underline underline-offset-4" onClick={() => void d.refresh()}>
              Try again
            </button>
          </p>
        )}
        <p className="sr-only" aria-live="polite">
          {searching && !waiting ? `${d.issues.length} ${d.issues.length === 1 ? "issue" : "issues"} found` : ""}
        </p>
        {loading || (connected && waiting) ? (
          <Skeleton />
        ) : status && !connected ? (
          <ConnectGitHub root={root} />
        ) : status && !installed ? (
          <InstallApp status={status} />
        ) : d.issues.length > 0 ? (
          <>
            <ul className={cardGrid} aria-label="Open issues">
              {d.issues.map((issue) => (
                <IssueCard key={issue.key} issue={issue} selected={issue.key === selectedKey} noAgents={noAgents} onSelect={select} onHand={hand} />
              ))}
            </ul>
            <p className="mt-10 hidden text-[11px] text-muted-foreground md:block" aria-hidden="true">
              <kbd className="font-mono">j</kbd> <kbd className="font-mono">k</kbd> move · <kbd className="font-mono">↵</kbd> open · <kbd className="font-mono">n</kbd> new issue · <kbd className="font-mono">r</kbd> read again ·{" "}
              <kbd className="font-mono">esc</kbd> back
            </p>
          </>
        ) : (
          installed &&
          d.failed.length === 0 &&
          !d.reposError && (
            <div className="mt-16 flex flex-col items-center text-center">
              <Creature mood={searching ? "puzzled" : "happy"} className="size-16" />
              <p className="mt-4 text-base font-medium">{searching ? "No issue matches" : `No open issues in ${where}`}</p>
              <p className="mt-1 max-w-sm text-sm text-muted-foreground">{searching ? "Every word must be in its title, number, labels or author." : "Write one here, or on GitHub."}</p>
            </div>
          )
        )}
      </PageFrame>

      {wide ? (
        selected && (
          <aside aria-label={`#${selected.number} ${selected.title}`} className="issue-panel w-[460px] shrink-0 border-l bg-background 2xl:w-[540px]">
            {detail}
          </aside>
        )
      ) : (
        <DialogPrimitive.Root open={!!selected && !hidden} onOpenChange={(open) => !open && closeDetail()}>
          <DialogPrimitive.Portal>
            <DialogPrimitive.Overlay className="fixed inset-0 z-40 hidden bg-black/30 md:block" />
            <DialogPrimitive.Content aria-describedby={undefined} className="app-frame z-50 bg-background shadow-2xl outline-none md:left-auto md:w-[480px] md:border-l">
              <DialogPrimitive.Title className="sr-only">{selected ? `#${selected.number} ${selected.title}` : "Issue"}</DialogPrimitive.Title>
              {detail}
            </DialogPrimitive.Content>
          </DialogPrimitive.Portal>
        </DialogPrimitive.Root>
      )}

      {installed && <NewIssueDialog open={newIssue} onOpenChange={setNewIssue} repos={d.repos} initialRepo={d.scope} busy={d.creating} onCreate={d.create} />}
    </div>
  );
}
