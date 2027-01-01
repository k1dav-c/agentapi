// The year in review's card, the last page of its story and the picture to
// share: the year as a yard of twelve beds, with its work, agents, fullest
// month, longest streak and projects. It is drawn at a fixed size, so its
// PNG is the same on every screen (the dialog scales it to fit), in the
// page's theme.

import {useMemo} from "react";
import {
  agentShares,
  breakdownNote,
  formatSpend,
  monthBeds,
  monthName,
  partialSince,
  POWER_LEVELS,
  powerLevel,
  subline,
  tokensLine,
  topProjects,
  workFigure,
  wrappedSummary,
  type AgentShare,
  type Wrapped,
} from "@/lib/hub-wrapped";
import {formatWork} from "@/lib/hub-work";
import {HappyCreature} from "./creature";
import {Yard} from "./yard-art";

// The card's size in CSS pixels: 9:16. A year with more to say than fits
// makes it taller rather than cut.
export const WRAPPED_WIDTH = 400;
export const WRAPPED_HEIGHT = 711;

// creatureSize is how wide an agent's creature is for its percent of the
// work, up to most.
export const creatureSize = (percent: number, most: number) => Math.round(most * (0.45 + 0.55 * Math.sqrt(Math.min(1, percent / 50))));

// WrappedCard draws wrapped; host is the hub's name in the footer. ref is
// the card's element, which the PNG is drawn from.
export function WrappedCard({wrapped, host, ref}: {wrapped: Wrapped; host: string; ref?: React.Ref<HTMLDivElement>}) {
  const since = partialSince(wrapped);
  const work = workFigure(wrapped.work_seconds);
  const level = powerLevel(wrapped.work_seconds);
  const beds = useMemo(() => monthBeds(wrapped), [wrapped]);
  const shares = useMemo(() => agentShares(wrapped.agents), [wrapped.agents]);
  const empty = !(wrapped.work_seconds > 0);
  return (
    <div
      ref={ref}
      role="img"
      aria-label={wrappedSummary(wrapped)}
      data-wrapped-card=""
      className="yard flex flex-col overflow-hidden rounded-[28px] bg-(--yard-paper) p-6 font-sans text-(--yard-ink) antialiased"
      style={{width: WRAPPED_WIDTH, minHeight: WRAPPED_HEIGHT}}
    >
      <header className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h3 className="text-[32px] leading-none font-black tracking-[-0.02em]">My {wrapped.year}</h3>
          <p className="mt-1.5 truncate text-[12px] text-(--yard-muted)">{[subline(wrapped), since && `since ${since}`].filter(Boolean).join(" · ") || "Tendyard hub"}</p>
        </div>
        <div className="flex shrink-0 flex-col items-end gap-1.5 pt-1">
          <span className="text-[13px] leading-none font-bold">{level.title}</span>
          <span className="flex gap-1">
            {POWER_LEVELS.map((rung) => (
              <span key={rung.level} className="size-[7px] rounded-full" style={{backgroundColor: rung.level <= level.level ? "var(--yard-accent)" : "var(--yard-line)"}} />
            ))}
          </span>
        </div>
      </header>
      <p className="mt-3 flex items-baseline gap-2">
        <span className="text-[68px] leading-[0.95] font-black tracking-[-0.04em] text-(--yard-accent) tabular-nums">{work.value}</span>
        <span className="text-[18px] font-extrabold">{work.unit} in the yard</span>
      </p>
      <div className="mt-1">
        <Yard beds={beds} />
      </div>
      {empty ? (
        <p className="mt-6 text-[14px] leading-relaxed">
          Nothing counted yet. The hub counts its agents&apos; work from {since ?? "January 1"}; come back once they&apos;ve worked.
        </p>
      ) : (
        <>
          <Agents shares={shares} note={breakdownNote(wrapped)} />
          <div className="mt-3.5 grid grid-cols-2 gap-2.5">
            {wrapped.best_month && <Panel label="Fullest month" value={monthName(wrapped.best_month.month)} note={formatWork(wrapped.best_month.work_seconds)} />}
            {wrapped.longest_streak.days > 0 && <Panel label="Longest streak" value={wrapped.longest_streak.days === 1 ? "1 day" : `${wrapped.longest_streak.days} days`} />}
          </div>
          <Projects wrapped={wrapped} />
        </>
      )}
      <footer className="mt-auto flex items-baseline justify-between gap-3 pt-3 text-[12px] text-(--yard-muted)">
        <span>
          {formatSpend(wrapped.usd)} · {tokensLine(wrapped.tokens.total)}
        </span>
        <span className="min-w-0 truncate">
          <span className="font-extrabold text-(--yard-ink)">Tendyard</span> {host}
        </span>
      </footer>
    </div>
  );
}

// Panel is one of the card's figures: note is smaller, after the value.
function Panel({label, value, note}: {label: string; value: string; note?: string}) {
  return (
    <div className="min-w-0 rounded-2xl bg-(--yard-panel) px-3.5 py-2">
      <p className="text-[11.5px] text-(--yard-muted)">{label}</p>
      <p className="truncate text-[18px] leading-tight font-extrabold">
        {value} {note && <span className="text-[12px] font-normal text-(--yard-muted)">{note}</span>}
      </p>
    </div>
  );
}

// Agents are the agents that worked, each as large as its share.
function Agents({shares, note}: {shares: AgentShare[]; note?: string}) {
  if (shares.length === 0) return null;
  return (
    <div>
      <ul className="flex items-end justify-between gap-2">
        {shares.map((share) => (
          <li key={share.agent} className="flex min-w-0 flex-col items-center text-[11.5px] leading-4">
            <svg viewBox="0 0 24 24" aria-hidden="true" className="overflow-visible" style={{width: creatureSize(share.percent, 56), height: creatureSize(share.percent, 56)}}>
              <HappyCreature fill={share.color} />
            </svg>
            <span className="whitespace-nowrap">
              <span className="font-bold">{share.name}</span> <span className="text-(--yard-muted) tabular-nums">{share.percent}%</span>
            </span>
          </li>
        ))}
      </ul>
      {note && <p className="mt-1 text-[10.5px] text-(--yard-muted)">{note}</p>}
    </div>
  );
}

// Projects are the top projects.
function Projects({wrapped}: {wrapped: Wrapped}) {
  const projects = topProjects(wrapped.projects);
  if (projects.length === 0) return null;
  return (
    <ol className="mt-2.5 text-[13px]">
      {projects.map((project) => (
        <li key={project.name} className="flex items-baseline gap-2 border-t border-(--yard-line) px-0.5 py-1 first:border-t-0">
          <span className="min-w-0 flex-1 truncate font-bold">{project.name}</span>
          <span className="shrink-0 text-(--yard-muted) tabular-nums">{formatWork(project.work_seconds)}</span>
        </li>
      ))}
    </ol>
  );
}
