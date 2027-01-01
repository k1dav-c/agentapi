"use client";

import {useState, type ReactNode} from "react";
import {cn} from "@/lib/utils";

// What a creature is up to.
export type Mood =
  | "surprised"
  | "busy"
  | "proud"
  | "happy"
  | "asleep"
  | "hushed"
  | "waking"
  | "lost"
  | "stopped"
  | "puzzled"
  | "seed"
  | "branching"
  | "hurt"
  | "tired"
  | "done";

const INK = "#2b2a26";
const LEAF = "#5f9e53";

const line = (d: string, width = 1.3, stroke = INK) => <path d={d} fill="none" stroke={stroke} strokeWidth={width} strokeLinecap="round" strokeLinejoin="round" />;
const body = (fill: string) => <path d="M12 4.2c5 0 8.3 3.1 8.3 8.2 0 5-3 7.8-8.3 7.8s-8.3-2.8-8.3-7.8c0-5.1 3.3-8.2 8.3-8.2z" fill={fill} />;
const sprout = (
  <path d="M12 4.4V2.6M12 2.8c-.4-1.7-2-2.2-3.4-1.9.2 1.5 1.6 2.3 3.4 1.9zM12 2.8c.3-1.4 1.7-2 3-1.7-.1 1.4-1.4 2.1-3 1.7z" fill={LEAF} stroke={LEAF} strokeWidth=".8" strokeLinejoin="round" />
);
// A leaf that hangs: no one is there.
const wilted = line("M12 4.4c.1-1.8 1.3-2.5 2.7-1.7.8.5.9 1.3.7 2", 1.3, "#98958a");
const eyes = (y = 12) => (
  <g fill={INK}>
    <circle cx="9" cy={y} r="1.25" />
    <circle cx="15" cy={y} r="1.25" />
  </g>
);
const cheeks = (
  <g fill="#f08a7a" opacity=".55">
    <circle cx="6.9" cy="14.2" r="1.2" />
    <circle cx="17.1" cy="14.2" r="1.2" />
  </g>
);
const smiling = line("M7.6 12.2c.5-1.3 2.1-1.3 2.6 0M13.8 12.2c.5-1.3 2.1-1.3 2.6 0");
const shut = line("M7.6 12c.6.8 2 .8 2.6 0M13.8 12c.6.8 2 .8 2.6 0");
const crossed = line("M8 10.8l2 2M10 10.8l-2 2M14 10.8l2 2M16 10.8l-2 2");
const grin = line("M9.8 14.8c1 1.5 3.4 1.5 4.4 0");
const frown = line("M10.4 16c.8-.9 2.4-.9 3.2 0");
// The badge says what the face does, for who can't make out the face.
const badge = (fill: string, mark: ReactNode) => (
  <>
    <circle cx="20" cy="5" r="3.6" fill={fill} />
    {mark}
  </>
);
const check = line("M18.4 5.1l1.2 1.2 2.1-2.4", 1.2, "#fff");

const moods: Record<Mood, ReactNode> = {
  surprised: (
    <>
      {body("#f7b64a")}
      {sprout}
      {eyes(11.6)}
      <ellipse cx="12" cy="15" rx="1.5" ry="1.8" fill={INK} />
      {cheeks}
      {badge("#d9480f", <>{line("M20 3.2v2.2", 1.3, "#fff")}<circle cx="20" cy="6.9" r=".75" fill="#fff" /></>)}
    </>
  ),
  busy: (
    <>
      {body("#8fb8f5")}
      {sprout}
      {eyes()}
      {line("M7.9 9.3c.6-.5 1.4-.6 2.1-.4M16.1 9.3c-.6-.5-1.4-.6-2.1-.4", 1.1)}
      {line("M10.2 15c.9 1 2.7 1 3.6 0")}
      {cheeks}
      <path d="M3.2 4.2l.6 1.5 1.5.6-1.5.6-.6 1.5-.6-1.5-1.5-.6 1.5-.6z" fill="#3b6fd4" />
    </>
  ),
  proud: <>{body("#8fd6a6")}{sprout}{smiling}{grin}{cheeks}{badge("#1f7f55", check)}</>,
  happy: <>{body("#bfe3c8")}{sprout}{smiling}{grin}{cheeks}</>,
  asleep: <>{body("#ddd8c6")}{sprout}{shut}{line("M11.2 15.2h1.6")}{line("M19 3h2.6L19 6.2h2.6", 1.1, "#8d8875")}</>,
  hushed: <>{body("#ddd8c6")}{sprout}{shut}{line("M11.2 15.2h1.6")}{badge("#7d796b", line("M18.3 6.7l3.4-3.4", 1.3, "#fff"))}</>,
  waking: (
    <>
      <path d="M12 4.2c5 0 8.3 3.1 8.3 8.2 0 5-3 7.8-8.3 7.8s-8.3-2.8-8.3-7.8c0-5.1 3.3-8.2 8.3-8.2z" fill="#e4e1d8" stroke="#8d8875" strokeWidth="1.1" strokeDasharray="2.2 2" />
      {sprout}
      {eyes()}
      {line("M9.6 15.5h.01M12 15.5h.01M14.4 15.5h.01", 1.3)}
    </>
  ),
  lost: <>{body("#cfcdc6")}{wilted}{crossed}{frown}{badge("#c4362c", line("M18.7 3.7l2.6 2.6M21.3 3.7l-2.6 2.6", 1.2, "#fff"))}</>,
  stopped: <>{body("#cfcdc6")}{wilted}{crossed}{line("M10.6 15.5h2.8")}{badge("#7d796b", <rect x="18.6" y="3.6" width="2.8" height="2.8" rx=".5" fill="#fff" />)}</>,
  puzzled: (
    <>
      {body("#cfcdc6")}
      {sprout}
      {eyes()}
      {line("M10.8 15.6l2.4-.6")}
      {badge("#7d796b", <>{line("M19 4.1c.1-1.3 2-1.2 2 0 0 .8-1 .8-1 1.5", 1, "#fff")}<circle cx="20" cy="7.1" r=".6" fill="#fff" /></>)}
    </>
  ),
  seed: (
    <>
      <path d="M3.5 20.2c.8-4 4.2-6 8.5-6s7.7 2 8.5 6z" fill="#b39a7c" />
      <path d="M12 14.4V9.8M12 10.2c-.6-2.8-3.1-3.6-5.3-3.1.3 2.5 2.5 3.7 5.3 3.1zM12 10.2c.5-2.3 2.7-3.2 4.7-2.7-.2 2.2-2.2 3.3-4.7 2.7z" fill={LEAF} stroke={LEAF} strokeWidth="1" strokeLinejoin="round" />
    </>
  ),
  branching: (
    <>
      {body("#8fd6a6")}
      {sprout}
      {smiling}
      {grin}
      {cheeks}
      {badge("#1f7f55", <>{line("M18.9 3.3v3.4M21.2 3.5v.6c0 .9-2.3.7-2.3 1.8", 0.9, "#fff")}</>)}
    </>
  ),
  hurt: <>{body("#f0a79c")}{wilted}{crossed}{frown}{badge("#c4362c", <>{line("M20 3.2v2.2", 1.3, "#fff")}<circle cx="20" cy="6.9" r=".75" fill="#fff" /></>)}</>,
  tired: <>{body("#f3d79a")}{sprout}{shut}{frown}{badge("#a8690f", line("M20 3.1v2.1l1.4.9", 1.2, "#fff"))}</>,
  done: <>{body("#ddd8c6")}{sprout}{smiling}{line("M10.8 15.2c.6.5 1.8.5 2.4 0")}{badge("#7d796b", check)}</>,
};

// HappyCreature is the happy one in a color of its own, as shapes for a
// 24 by 24 box in someone else's drawing: the year in review's agents.
export function HappyCreature({fill}: {fill: string}) {
  return (
    <>
      {body(fill)}
      {sprout}
      {smiling}
      {grin}
      {cheeks}
    </>
  );
}

// Creature is a sprout in one of its moods, which stands for a state. It is
// still, and hops once when its mood changes. It says nothing to a screen
// reader: what it stands for is written beside it.
export function Creature({mood, className, ...props}: {mood: Mood; className?: string} & Omit<React.ComponentProps<"svg">, "children">) {
  const [seen, setSeen] = useState({mood, changes: 0});
  if (seen.mood !== mood) setSeen({mood, changes: seen.changes + 1});
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" {...props} className={cn("creature shrink-0 overflow-visible", className)} data-mood={mood}>
      <g key={seen.changes} className={seen.changes > 0 ? "creature-hop" : undefined}>
        {moods[mood]}
      </g>
    </svg>
  );
}

// Crew is three of them on the top edge of the box it is in, which has to
// be positioned.
export function Crew({className}: {className?: string}) {
  return (
    <div aria-hidden="true" className={cn("pointer-events-none absolute -top-[1.8rem] right-[.4rem] flex sm:-top-[2.62rem] sm:right-9 sm:gap-0.5", className)}>
      {(["asleep", "happy", "busy"] as const).map((mood) => (
        <Creature key={mood} mood={mood} className="size-[2.05rem] sm:size-12" />
      ))}
    </div>
  );
}
