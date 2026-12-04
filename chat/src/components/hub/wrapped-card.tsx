// The year in review's card: a dark portrait card of colored blocks with
// the year's figures, drawn the same in either theme, at a fixed size so
// its PNG is the same on every screen (the dialog scales it to fit).

import {useMemo} from "react";
import {
  agentShares,
  breakdownNote,
  formatCount,
  formatSpend,
  hasDispatch,
  monthBars,
  monthName,
  partialSince,
  POWER_LEVELS,
  powerLevel,
  subline,
  tokensLine,
  topProjects,
  WRAPPED_COLORS as C,
  weekdayName,
  weekdayShort,
  workFigure,
  wrappedGrid,
  wrappedSummary,
  type Wrapped,
} from "@/lib/hub-wrapped";
import {formatWork} from "@/lib/hub-work";
import {cn} from "@/lib/utils";

// The card's size in CSS pixels: 9:16. A year with more to say than fits
// makes it taller rather than cut.
export const WRAPPED_WIDTH = 400;
export const WRAPPED_HEIGHT = 711;

// The heatmap's shades of green, none to most, as GitHub's dark theme;
// a day the card doesn't count is darker still.
const HEAT = ["#1d1d1d", "#0e4429", "#006d32", "#26a641", "#39d353"] as const;
const HEAT_OUTSIDE = "#141414";

// fitSize is a font size at most max that fits text in width, for the
// black face, about 0.7 em a character.
function fitSize(text: string, width: number, max: number): number {
  return Math.max(12, Math.min(max, Math.floor(width / (Math.max(1, text.length) * 0.7))));
}

// Label is a block's name: small monospace capitals.
function Label({children, className}: {children: React.ReactNode; className?: string}) {
  return <p className={cn("font-mono text-[10px] leading-none font-semibold tracking-[0.14em] uppercase", className)}>{children}</p>;
}

// Block is one of the card's rounded colored blocks.
function Block({color, className, children}: {color: string; className?: string; children: React.ReactNode}) {
  return (
    <div className={cn("relative flex min-w-0 shrink-0 flex-col overflow-hidden rounded-[20px] p-3.5", className)} style={{backgroundColor: color}}>
      {children}
    </div>
  );
}

// WrappedMark is the hub's mark in the card's own colors, which don't
// follow the page's theme.
function WrappedMark({className}: {className?: string}) {
  return (
    <svg viewBox="0 0 32 32" aria-hidden="true" className={cn("shrink-0", className)}>
      <rect width="32" height="32" rx="9" fill="#f4f4f0" />
      <circle cx="16" cy="16" r="9.5" fill="none" stroke="#0b0b0b" strokeOpacity="0.25" strokeWidth="1.2" />
      <path d="M16 16 L9.3 9.3 M16 16 L24.6 11.2 M16 16 L13.4 25" stroke="#0b0b0b" strokeOpacity="0.45" strokeWidth="1.4" strokeLinecap="round" />
      <circle cx="9.3" cy="9.3" r="2.2" fill={C.pink} />
      <circle cx="24.6" cy="11.2" r="2.2" fill={C.orange} />
      <circle cx="13.4" cy="25" r="2.2" fill="#26a641" />
      <circle cx="16" cy="16" r="3.4" fill="#0b0b0b" />
    </svg>
  );
}

// WrappedCard draws wrapped; host is the hub's name in the footer. ref is
// the card's element, which the PNG is drawn from.
export function WrappedCard({wrapped, host, ref}: {wrapped: Wrapped; host: string; ref?: React.Ref<HTMLDivElement>}) {
  const since = partialSince(wrapped);
  const empty = !(wrapped.work_seconds > 0);
  return (
    <div
      ref={ref}
      role="img"
      aria-label={wrappedSummary(wrapped)}
      data-wrapped-card=""
      className="flex flex-col gap-2 overflow-hidden rounded-[28px] p-[18px] font-sans text-white antialiased"
      style={{width: WRAPPED_WIDTH, minHeight: WRAPPED_HEIGHT, backgroundColor: C.ground}}
    >
      <header className="flex items-start justify-between gap-3 px-1 pb-1">
        <div className="min-w-0">
          <h3 className="text-[36px] leading-[0.95] font-black tracking-[-0.03em]">My {wrapped.year}</h3>
          <p className="mt-1 truncate font-mono text-[10px] tracking-[0.12em] text-white/60 uppercase">{subline(wrapped) || "Tendyard hub"}</p>
        </div>
        <div className="flex shrink-0 flex-col items-end gap-1.5">
          <WrappedMark className="size-8" />
          {since && (
            <span className="rounded-full border px-2 py-0.5 font-mono text-[9px] font-semibold tracking-[0.1em] uppercase" style={{borderColor: C.lime, color: C.lime}}>
              Since {since}
            </span>
          )}
        </div>
      </header>
      {empty ? <EmptyBlocks wrapped={wrapped} /> : <Blocks wrapped={wrapped} />}
      <Power seconds={wrapped.work_seconds} />
      <Heatmap wrapped={wrapped} />
      <footer className="flex items-center justify-between gap-3 px-1 pt-0.5">
        <span className="flex items-center gap-1.5 text-[13px] font-extrabold tracking-[-0.01em]">
          <WrappedMark className="size-4" />
          Tendyard
        </span>
        <span className="truncate font-mono text-[10px] text-white/50">{host}</span>
      </footer>
    </div>
  );
}

// Blocks are the year's figures.
function Blocks({wrapped}: {wrapped: Wrapped}) {
  const work = workFigure(wrapped.work_seconds);
  const bars = monthBars(wrapped.months);
  const month = wrapped.best_month ? monthName(wrapped.best_month.month) : "—";
  const weekday = wrapped.best_weekday ? weekdayShort(wrapped.best_weekday.weekday) : "—";
  const spend = formatSpend(wrapped.usd);
  const streak = wrapped.longest_streak.days;
  return (
    <>
      <Block color={C.lime} className="h-[106px] text-black">
        <Label>Work</Label>
        <div className="mt-auto flex items-end justify-between gap-3">
          <p className="flex min-w-0 items-baseline gap-1.5">
            <span className="leading-[0.85] font-black tracking-[-0.04em] tabular-nums" style={{fontSize: fitSize(work.value, 190, 56)}}>
              {work.value}
            </span>
            <span className="text-[14px] font-bold">{work.unit}</span>
          </p>
          <div aria-hidden="true" className="flex shrink-0 flex-col gap-1">
            <div className="flex h-[46px] items-end gap-[3px]">
              {bars.map((height, i) => (
                <span key={i} className="w-[7px] rounded-[2px]" style={{height: `${Math.max(height * 100, 4)}%`, backgroundColor: height > 0 ? "#0b0b0b" : "rgba(0,0,0,0.15)"}} />
              ))}
            </div>
            <div className="flex gap-[3px] font-mono text-[7px] leading-none font-semibold">
              {"JFMAMJJASOND".split("").map((letter, i) => (
                <span key={i} className="w-[7px] text-center">
                  {letter}
                </span>
              ))}
            </div>
          </div>
        </div>
      </Block>
      <div className="grid grid-cols-2 gap-2">
        <Block color={C.pink} className="h-[86px] text-black">
          <Label>Streak</Label>
          <p className="mt-auto flex items-baseline gap-1.5">
            <span className="text-[36px] leading-[0.85] font-black tracking-[-0.04em] tabular-nums">{formatCount(streak)}</span>
            <span className="text-[12px] leading-tight font-bold">{streak === 1 ? "day" : "days in a row"}</span>
          </p>
          <div aria-hidden="true" className="mt-2 flex gap-[5px]">
            {Array.from({length: 7}, (_, i) => (
              <span key={i} className="size-[7px] rounded-full" style={{backgroundColor: i < streak ? "#0b0b0b" : "rgba(0,0,0,0.18)"}} />
            ))}
          </div>
        </Block>
        <Block color={C.lavender} className="h-[86px] text-black">
          <Label>Best month</Label>
          <p className="mt-auto leading-[0.9] font-black tracking-[-0.03em]" style={{fontSize: fitSize(month, 150, 34)}}>
            {month}
          </p>
          <p className="mt-1.5 font-mono text-[10px] font-semibold">{wrapped.best_month ? `${formatWork(wrapped.best_month.work_seconds)} of work` : ""}</p>
        </Block>
        <Block color={C.orange} className="h-[86px] text-black">
          <Label>Best day</Label>
          <p className="mt-auto text-[36px] leading-[0.85] font-black tracking-[-0.04em]">{weekday}</p>
          <p className="mt-1.5 font-mono text-[10px] font-semibold">{wrapped.best_weekday ? `${weekdayName(wrapped.best_weekday.weekday)}s` : ""}</p>
        </Block>
        <Block color={C.blue} className="h-[86px] text-white">
          <Label>Spend</Label>
          <p className="mt-auto leading-[0.85] font-black tracking-[-0.04em] tabular-nums" style={{fontSize: fitSize(spend, 150, 36)}}>
            {spend}
          </p>
          <p className="mt-1.5 font-mono text-[10px] font-semibold text-white/75">{tokensLine(wrapped.tokens.total)}</p>
        </Block>
      </div>
      <Agents wrapped={wrapped} />
      <ProjectsAndIssues wrapped={wrapped} />
    </>
  );
}

// EmptyBlocks stand in for the figures on a hub without work in the year.
function EmptyBlocks({wrapped}: {wrapped: Wrapped}) {
  return (
    <Block color={C.lime} className="flex-1 text-black">
      <Label>Work</Label>
      <p className="mt-auto flex items-baseline gap-1.5">
        <span className="text-[60px] leading-[0.85] font-black tracking-[-0.04em]">0</span>
        <span className="text-[14px] font-bold">hours</span>
      </p>
      <p className="mt-3 max-w-[260px] text-[13px] leading-snug font-semibold">
        Nothing counted yet. The hub counts its agents&apos; work from {partialSince(wrapped) ?? `January 1`}; come back once they&apos;ve worked.
      </p>
    </Block>
  );
}

// Agents is the agents' shares of the work as one bar.
function Agents({wrapped}: {wrapped: Wrapped}) {
  const shares = useMemo(() => agentShares(wrapped.agents), [wrapped.agents]);
  if (shares.length === 0) return null;
  const note = breakdownNote(wrapped);
  return (
    <Block color={C.panel} className="gap-2 py-3 text-white">
      <div className="flex items-baseline justify-between gap-2">
        <Label className="text-white/60">Agents</Label>
        {note && <span className="font-mono text-[9px] tracking-[0.08em] text-white/45 uppercase">{note}</span>}
      </div>
      <div className="flex h-3 gap-[3px] overflow-hidden rounded-full">
        {shares.map((share) => (
          <span key={share.agent} className="h-full first:rounded-l-full last:rounded-r-full" style={{width: `${Math.max(share.percent, 1)}%`, backgroundColor: share.color}} />
        ))}
      </div>
      <ul className="flex flex-wrap gap-x-2.5 gap-y-1 text-[10px] leading-[14px] font-semibold">
        {shares.map((share) => (
          <li key={share.agent} className="flex items-center gap-1">
            <span className="size-[7px] rounded-full" style={{backgroundColor: share.color}} />
            {share.name}
            <span className="font-mono text-white/55 tabular-nums">{share.percent}%</span>
          </li>
        ))}
      </ul>
    </Block>
  );
}

// ProjectsAndIssues are the top projects beside the dispatch's issues and
// pull requests; either alone takes the row.
function ProjectsAndIssues({wrapped}: {wrapped: Wrapped}) {
  const projects = topProjects(wrapped.projects);
  const dispatch = hasDispatch(wrapped.dispatch) ? wrapped.dispatch : undefined;
  if (projects.length === 0 && !dispatch) return null;
  return (
    <div className={cn("grid gap-2", projects.length > 0 && dispatch && "grid-cols-[minmax(0,1fr)_132px]")}>
      {projects.length > 0 && (
        <Block color={C.panel} className="gap-1.5 py-2.5 text-white">
          <Label className="text-white/60">Top projects</Label>
          <ol className="space-y-0.5">
            {projects.map((project, i) => (
              <li key={project.name} className="flex items-baseline gap-2 text-[12px]">
                <span className="w-2.5 shrink-0 font-mono text-[10px]" style={{color: C.lime}}>
                  {i + 1}
                </span>
                <span className="min-w-0 flex-1 truncate font-semibold">{project.name}</span>
                <span className="shrink-0 font-mono text-[10px] text-white/55 tabular-nums">{formatWork(project.work_seconds)}</span>
              </li>
            ))}
          </ol>
        </Block>
      )}
      {dispatch && (
        <Block color={C.panel} className="gap-1.5 py-2.5 text-white">
          <Label className="text-white/60">Issues → PRs</Label>
          <p
            className="mt-auto flex items-baseline gap-1 leading-none font-black tracking-[-0.03em] tabular-nums"
            style={{fontSize: fitSize(`${formatCount(dispatch.issues)}${formatCount(dispatch.pull_requests)}xx`, 104, 24)}}
          >
            <span>{formatCount(dispatch.issues)}</span>
            <span className="text-[0.6em] text-white/40">→</span>
            <span style={{color: C.lime}}>{formatCount(dispatch.pull_requests)}</span>
          </p>
          <p className="font-mono text-[10px] text-white/55">{formatCount(dispatch.merged)} merged</p>
        </Block>
      )}
    </div>
  );
}

// Power is the year's power level: its title, and its rung of the ladder.
function Power({seconds}: {seconds: number}) {
  const level = powerLevel(seconds);
  return (
    <div className="mt-auto flex items-center justify-between gap-3 px-1">
      <Label className="text-white/60">Power level</Label>
      <span className="flex items-center gap-2">
        <span className="text-[13px] font-extrabold" style={{color: C.lime}}>
          {level.title}
        </span>
        <span aria-hidden="true" className="flex gap-[3px]">
          {POWER_LEVELS.map((rung) => (
            <span key={rung.level} className="h-2.5 w-[5px] rounded-[1.5px]" style={{backgroundColor: rung.level <= level.level ? C.lime : "rgba(255,255,255,0.15)"}} />
          ))}
        </span>
      </span>
    </div>
  );
}

// Heatmap is the year's days, a column a week, shaded by work.
function Heatmap({wrapped}: {wrapped: Wrapped}) {
  const weeks = useMemo(() => wrappedGrid(wrapped), [wrapped]);
  return (
    <div aria-hidden="true" className="grid grid-flow-col gap-[2px] px-0.5" style={{gridTemplateRows: "repeat(7, minmax(0, 1fr))", gridTemplateColumns: `repeat(${weeks.length}, minmax(0, 1fr))`}}>
      {weeks.flatMap((week, w) =>
        week.map((cell, d) => (
          <span
            key={`${w}-${d}`}
            data-level={cell ? (cell.outside ? "outside" : cell.level) : undefined}
            className="aspect-square rounded-[1.5px]"
            style={{backgroundColor: cell ? (cell.outside ? HEAT_OUTSIDE : HEAT[cell.level]) : "transparent"}}
          />
        )),
      )}
    </div>
  );
}
