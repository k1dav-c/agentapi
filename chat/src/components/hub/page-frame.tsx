"use client";

import {CircleDot, Gauge, Inbox, ListTodo, Users, type LucideIcon} from "lucide-react";
import type {HubPage} from "@/lib/hub-route";
import {cn} from "@/lib/utils";

// The hub's own pages, the Inbox (its home) as "inbox".
export type NavPage = HubPage | "inbox";

interface NavItem {
  page: NavPage;
  label: string;
  Icon: LucideIcon;
  key?: string;
}

const inbox: NavItem = {page: "inbox", label: "Inbox", Icon: Inbox};
const tasks: NavItem = {page: "tasks", label: "Tasks", Icon: ListTodo, key: "t"};
const issues: NavItem = {page: "issues", label: "Issues", Icon: CircleDot, key: "i"};
const usage: NavItem = {page: "usage", label: "Usage", Icon: Gauge, key: "u"};
// A phone has no room for the list of agents beside the pages: it is one of
// them there, and the Inbox links to Usage.
const agents: NavItem = {page: "agents", label: "Agents", Icon: Users};
const items = {top: [inbox, tasks, issues, usage], bottom: [inbox, tasks, issues, agents]};

// Every page's column: the same place and width, whatever it shows.
const column = "mx-auto w-full max-w-[112rem] px-4 md:px-10";

// cardGrid is how a page lays its cards out: in as many columns as it has
// room for.
export const cardGrid = "grid grid-cols-1 items-start gap-2.5 @3xl:grid-cols-2 @7xl:grid-cols-3";

// HubNav is the way between the hub's pages, by name: a row over the page
// (top), or on a phone a bar below it (bottom). needYou counts what waits
// for the user on a page.
export function HubNav({place, page, needYou, onOpen}: {place: "top" | "bottom"; page: NavPage; needYou: Partial<Record<NavPage, number>>; onOpen: (page: NavPage) => void}) {
  const top = place === "top";
  // The list of agents is always beside the pages on a wide screen; what
  // shows beside it is the Inbox. A phone reaches Usage from the Inbox.
  const shown = top && page === "agents" ? "inbox" : !top && page === "usage" ? "inbox" : page;
  return (
    <nav aria-label="Hub" className={cn("shrink-0 bg-background", top ? "hidden border-b md:block" : "border-t pb-[env(safe-area-inset-bottom)] md:hidden")}>
      <ul className={top ? cn(column, "flex gap-6") : "grid grid-cols-4"}>
        {items[place].map(({page: to, label, Icon, key}) => {
          const count = needYou[to] ?? 0;
          const current = shown === to;
          return (
            <li key={to} className="min-w-0">
              <button
                type="button"
                aria-current={current ? "page" : undefined}
                aria-label={count > 0 ? `${label}, ${count} ${count === 1 ? "needs" : "need"} you` : label}
                title={top && key ? `${label} (${key})` : undefined}
                onClick={() => onOpen(to)}
                className={cn(
                  "flex w-full items-center justify-center outline-none transition-colors focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset",
                  top ? "h-12 gap-2 border-b-2 border-transparent text-sm" : "h-14 flex-col gap-0.5 text-[11px]",
                  current ? "font-medium text-foreground" : "text-muted-foreground hover:text-foreground",
                  top && current && "border-foreground",
                )}
              >
                <span className="relative">
                  <Icon className={top ? "size-4" : "size-5"} aria-hidden="true" />
                  {!top && count > 0 && <Count n={count} className="absolute -top-1.5 left-3" />}
                </span>
                {label}
                {top && count > 0 && <Count n={count} />}
              </button>
            </li>
          );
        })}
      </ul>
    </nav>
  );
}

function Count({n, className}: {n: number; className?: string}) {
  return (
    <span aria-hidden="true" className={cn("inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-state-needs px-1 text-[10px] font-semibold text-background tabular-nums", className)}>
      {n}
    </span>
  );
}

// PageFrame is what every page of the hub is laid out in: its title with a
// line on where things stand and the page's own actions, a bar to find and
// filter that stays while the rest scrolls, and its cards (cardGrid), over the
// whole width.
export function PageFrame({
  title,
  note,
  actions,
  bar,
  children,
  heading,
  scroller,
}: {
  title: string;
  note?: React.ReactNode;
  actions?: React.ReactNode;
  bar?: React.ReactNode;
  children: React.ReactNode;
  heading?: React.Ref<HTMLHeadingElement>;
  scroller?: React.Ref<HTMLDivElement>;
}) {
  return (
    <div ref={scroller} className="h-full min-w-0 flex-1 overflow-y-auto overscroll-contain">
      <header className={cn(column, "pt-[max(1.25rem,env(safe-area-inset-top))] md:pt-8")}>
        <div className="flex min-h-9 items-center gap-2">
          <h2 ref={heading} tabIndex={-1} className="min-w-0 flex-1 truncate text-2xl font-semibold tracking-tight outline-none md:text-3xl">
            {title}
          </h2>
          {actions}
        </div>
        {note && <div className="mt-1 text-sm text-muted-foreground">{note}</div>}
      </header>
      {bar && (
        <div className="sticky top-0 z-20 mt-2 bg-[color-mix(in_oklch,var(--muted)_45%,var(--background))]/85 py-2 backdrop-blur-md">
          <div className={column}>{bar}</div>
        </div>
      )}
      <div className={cn(column, "pt-4 pb-16")}>
        <div className="@container">{children}</div>
      </div>
    </div>
  );
}
