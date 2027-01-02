"use client";

import {useEffect, useState} from "react";
import {Dialog, DialogContent, DialogTitle} from "@/components/ui/dialog";
import {displayName, stateLabel, type HubInstance} from "@/lib/hub";
import type {NavPage} from "./page-frame";

export function Commands({instances, onPage, onAgent}: {instances: HubInstance[]; onPage: (page: NavPage) => void; onAgent: (id: string) => void}) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(0);
  useEffect(() => {
    const key = (event: KeyboardEvent) => {
      if (!(event.metaKey || event.ctrlKey) || event.altKey || event.shiftKey || event.key.toLowerCase() !== "k" || event.isComposing) return;
      if (document.querySelector('[role="dialog"],[role="alertdialog"],[role="menu"]')) return;
      event.preventDefault();
      setOpen(true);
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, []);
  const pages = ["inbox", "tasks", "issues", "usage"] as const;
  const items = [
    ...pages.map((page) => ({id: page, name: page[0].toUpperCase() + page.slice(1), detail: "Page", run: () => onPage(page)})),
    ...instances.map((agent) => ({
      id: "agent-" + agent.id, name: displayName(agent),
      detail: [stateLabel(agent), agent.agent_type, agent.hostname, agent.cwd].filter(Boolean).join(" · "),
      run: () => onAgent(agent.id),
    })),
  ].filter(({name, detail, id}) => [name, detail, id].join(" ").toLowerCase().includes(query.toLowerCase().trim()));
  const active = Math.min(index, items.length - 1);
  const change = (next: boolean) => {
    setOpen(next);
    setQuery("");
    setIndex(0);
  };
  const choose = (at: number) => {
    if (!items[at]) return;
    change(false);
    items[at].run();
  };
  return (
    <Dialog open={open} onOpenChange={change}>
      <button className="hidden items-center justify-between border-t px-4 py-2 text-xs text-muted-foreground hover:bg-muted md:flex" onClick={() => change(true)}>
        Quick switch <kbd>Ctrl / ⌘ K</kbd>
      </button>
      <DialogContent aria-describedby={undefined} className="gap-3">
        <DialogTitle>Quick switch</DialogTitle>
        <input aria-label="Search pages and agents" placeholder="Page, agent, machine or directory" className="min-w-0 rounded-md border bg-background px-3 py-2 text-sm"
          value={query} onChange={(e) => {setQuery(e.target.value); setIndex(0);}}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing) return;
            if (e.key === "Enter") choose(active);
            if ((e.key === "ArrowDown" || e.key === "ArrowUp") && items.length) {
              e.preventDefault();
              const next = (active + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length;
              setIndex(next);
              document.getElementById("quick-" + next)?.scrollIntoView({block: "nearest"});
            }
          }} />
        <div className="max-h-[50vh] min-w-0 overflow-auto">
          {!items.length && <p role="status">No matches</p>}
          {items.map(({id, name, detail}, i) => (
            <button key={id} id={"quick-" + i} aria-current={active === i} onClick={() => choose(i)}
              className="flex w-full items-center gap-3 rounded-md px-3 py-2 text-left text-sm hover:bg-muted aria-current:bg-accent">
              <span className="max-w-1/2 shrink-0 truncate font-medium">{name}</span>
              <span className="truncate text-xs text-muted-foreground">{detail}</span>
            </button>
          ))}
        </div>
      </DialogContent>
    </Dialog>
  );
}
