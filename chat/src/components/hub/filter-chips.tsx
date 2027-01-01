"use client";

import {useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode} from "react";
import {ChevronLeft, ChevronRight} from "lucide-react";
import {AgentMark} from "@/components/agent-mark";
import {knownAgentName} from "@/lib/agents";
import {toggleAgent, type HubAgent, type HubFilter} from "@/lib/hub-filter";
import {track} from "@/lib/insights";
import {cn} from "@/lib/utils";

const filters: {id: HubFilter; label: string}[] = [
  {id: "all", label: "All"},
  {id: "needs-you", label: "Need you"},
  {id: "working", label: "Working"},
  {id: "unread", label: "Unseen"},
  {id: "offline", label: "Offline"},
];

// A row of chips that scrolls sideways when the list is narrower than it.
// A mouse has only a wheel that goes up and down, so the wheel scrolls it
// too, and an arrow shows at each end with more; fingers swipe it.
function ChipRow({label, children}: {label: string; children: ReactNode}) {
  const row = useRef<HTMLDivElement>(null);
  const [more, setMore] = useState({left: false, right: false});
  const measure = useCallback(() => {
    const e = row.current;
    if (!e) return;
    const left = e.scrollLeft > 1;
    const right = e.scrollLeft + e.clientWidth < e.scrollWidth - 1;
    setMore((was) => (was.left === left && was.right === right ? was : {left, right}));
  }, []);
  // After every render: the counts change the chips' widths.
  useLayoutEffect(measure);
  useEffect(() => {
    const e = row.current;
    if (!e) return;
    const observer = new ResizeObserver(measure);
    observer.observe(e);
    // Not React's onWheel, which can't keep the page from scrolling.
    const onWheel = (event: WheelEvent) => {
      if (event.ctrlKey || Math.abs(event.deltaX) >= Math.abs(event.deltaY) || e.scrollWidth <= e.clientWidth) return;
      event.preventDefault();
      // Firefox counts a mouse's wheel in lines.
      e.scrollLeft += event.deltaY * (event.deltaMode === WheelEvent.DOM_DELTA_LINE ? 16 : 1);
    };
    e.addEventListener("wheel", onWheel, {passive: false});
    return () => {
      observer.disconnect();
      e.removeEventListener("wheel", onWheel);
    };
  }, [measure]);
  const step = (way: 1 | -1) => row.current?.scrollBy({left: way * row.current.clientWidth * 0.6, behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth"});
  return (
    <div className="relative -mx-4">
      <div
        ref={row}
        role="group"
        aria-label={label}
        onScroll={measure}
        className={cn(
          "flex scroll-px-12 gap-1.5 overflow-x-auto px-4 pt-px pb-1 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden",
          more.left && more.right
            ? "[mask-image:linear-gradient(to_right,transparent,black_52px,black_calc(100%-52px),transparent)]"
            : more.right
              ? "[mask-image:linear-gradient(to_right,black_calc(100%-52px),transparent)]"
              : more.left && "[mask-image:linear-gradient(to_right,transparent,black_52px)]",
        )}
      >
        {children}
      </div>
      {more.left && <MoreChips way="left" onClick={() => step(-1)} />}
      {more.right && <MoreChips way="right" onClick={() => step(1)} />}
    </div>
  );
}

// MoreChips is the arrow at an end of the row, for a mouse. The keyboard
// doesn't need it: a chip that gets the focus scrolls into view.
function MoreChips({way, onClick}: {way: "left" | "right"; onClick: () => void}) {
  const Icon = way === "left" ? ChevronLeft : ChevronRight;
  return (
    <button
      type="button"
      tabIndex={-1}
      aria-hidden="true"
      title="More filters"
      data-more-chips={way}
      onClick={onClick}
      className={cn(
        "absolute top-0.5 flex size-7 items-center justify-center rounded-full border bg-card text-muted-foreground hover:text-foreground pointer-coarse:hidden",
        way === "left" ? "left-1.5" : "right-1.5",
      )}
    >
      <Icon className="size-4" />
    </button>
  );
}

function Chip({active, count, attention, onClick, children}: {active: boolean; count: number; attention?: boolean; onClick: () => void; children: ReactNode}) {
  return (
    <button
      type="button"
      aria-pressed={active}
      onClick={onClick}
      className={cn(
        "flex h-8 shrink-0 items-center gap-1.5 rounded-full border px-3 text-xs font-medium outline-none transition-colors focus-visible:ring-[3px] focus-visible:ring-ring/50",
        active ? "border-primary bg-primary text-primary-foreground" : "bg-background text-muted-foreground hover:text-foreground",
        !active && attention && "border-state-needs/40 text-state-needs",
      )}
    >
      {children}
      <span className={cn("tabular-nums", active ? "text-primary-foreground/80" : "text-muted-foreground/70")}>{count}</span>
    </button>
  );
}

// StatusChips filter the list by state; picking the chip on again shows all.
// counts are of the agents picked.
export function StatusChips({filter, counts, onChange}: {filter: HubFilter; counts: Record<HubFilter, number>; onChange: (filter: HubFilter) => void}) {
  return (
    <ChipRow label="Filter the agents">
      {filters.map((f) => {
        const active = filter === f.id;
        return (
          <Chip
            key={f.id}
            active={active}
            count={counts[f.id]}
            attention={f.id === "needs-you" && counts[f.id] > 0}
            onClick={() => {
              const next = active && f.id !== "all" ? "all" : f.id;
              track("hub.filter", {variant: next});
              onChange(next);
            }}
          >
            {f.label}
          </Chip>
        );
      })}
    </ChipRow>
  );
}

// AgentChips filter the list by agent, any number at once: Any agent picks
// none, which is all of them; picking a chip again takes it out. agents are
// the ones the instances run; counts are of the state filtered.
export function AgentChips({
  agents,
  picked,
  counts,
  onChange,
}: {
  agents: readonly HubAgent[];
  picked: ReadonlySet<HubAgent>;
  counts: Record<HubAgent, number>;
  onChange: (picked: Set<HubAgent>) => void;
}) {
  const any = agents.reduce((sum, agent) => sum + counts[agent], 0);
  return (
    <ChipRow label="Filter by agent">
      <Chip
        active={picked.size === 0}
        count={any}
        onClick={() => {
          track("hub.filter", {variant: "agent"});
          onChange(new Set());
        }}
      >
        Any agent
      </Chip>
      {agents.map((agent) => {
        const active = picked.has(agent);
        return (
          <Chip
            key={agent}
            active={active}
            count={counts[agent]}
            onClick={() => {
              track("hub.filter", {variant: "agent"});
              onChange(toggleAgent(picked, agent));
            }}
          >
            {/* On a disc of the page's color, so the mark shows on a picked chip too. */}
            <span className="-ml-1 flex size-5 items-center justify-center rounded-full bg-background">
              <AgentMark agentType={agent === "other" ? "" : agent} className="size-3" />
            </span>
            {knownAgentName(agent) ?? "Other"}
          </Chip>
        );
      })}
    </ChipRow>
  );
}
