// The year in review's story: a page for each thing the year has to say
// (storyPages), all in one yard, from dawn to dusk; the card comes last
// (wrapped-card.tsx).

import {agentShares, breakdownNote, formatCount, monthName, partialSince, shortDate, topProjects, workFigure, type StoryPage, type Wrapped} from "@/lib/hub-wrapped";
import {formatWork} from "@/lib/hub-work";
import {creatureSize, WRAPPED_HEIGHT, WRAPPED_WIDTH} from "./wrapped-card";
import {Bush, CreatureAt, Ground, Shoot, Tree} from "./yard-art";

const SKIES: Record<Exclude<StoryPage, "card">, string> = {total: "dawn", month: "noon", streak: "sun", agents: "pm", projects: "dusk"};

// StoryScene is a page of wrapped.
export function StoryScene({page, wrapped}: {page: Exclude<StoryPage, "card">; wrapped: Wrapped}) {
  const {lead, title, rest, note, scene} = pageOf(page, wrapped);
  return (
    <div
      data-story-page={page}
      data-sky={SKIES[page]}
      className="yard relative overflow-hidden rounded-[28px] bg-linear-to-b from-(--sky) to-(--sky-2) font-sans text-(--sky-ink) antialiased"
      style={{width: WRAPPED_WIDTH, height: WRAPPED_HEIGHT}}
    >
      <svg width={WRAPPED_WIDTH} height={SCENE_HEIGHT} viewBox={`0 0 300 ${(SCENE_HEIGHT * 3) / 4}`} aria-hidden="true" className="absolute bottom-0 left-0">
        {scene}
      </svg>
      <div className="relative px-8 pt-16">
        <p className="yard-rise text-[19px] leading-snug font-bold opacity-80">{lead}</p>
        <p className="yard-rise my-2 line-clamp-3 leading-[1.04] font-black tracking-[-0.03em] break-words" style={{fontSize: titleSize(title), animationDelay: "0.1s"}}>
          {title}
        </p>
        <p className="yard-rise text-[19px] leading-snug font-bold opacity-80" style={{animationDelay: "0.2s"}}>
          {rest}
        </p>
        {note && <p className="mt-2 text-[13px] font-semibold opacity-70">{note}</p>}
      </div>
    </div>
  );
}

// The scene's height in the page; it is drawn 300 wide.
const SCENE_HEIGHT = 440;

// titleSize fits a title in the page's width, its longest word on a line.
function titleSize(title: string): number {
  const longest = Math.max(...title.split(" ").map((word) => word.length));
  return Math.max(26, Math.min(title.length > 12 ? 56 : 78, Math.floor(336 / (longest * 0.62))));
}

interface Page {
  lead: string;
  title: string;
  rest: string;
  note?: string;
  scene: React.ReactNode;
}

function pageOf(page: Exclude<StoryPage, "card">, wrapped: Wrapped): Page {
  const note = breakdownNote(wrapped);
  switch (page) {
    case "total": {
      const work = workFigure(wrapped.work_seconds);
      const since = partialSince(wrapped);
      const agents = wrapped.agents.filter((agent) => agent.work_seconds > 0).length;
      return {
        lead: `In ${wrapped.year} your yard got`,
        title: `${work.value} ${work.unit}`,
        rest: `of work${agents > 0 ? ` from ${agents === 1 ? "one agent" : `${agents} agents`}` : ""}${since ? `, since ${since}` : ""}`,
        scene: (
          <>
            <Sun x={234} y={62} fill="#f7a35c" />
            <Hills y={140} />
            <Shoot x={58} y={205} size={2} delay={0.3} />
            <Shoot x={215} y={196} size={1.6} delay={0.45} />
            <Bush x={254} y={244} size={1.7} delay={0.6} />
            <Shoot x={40} y={282} size={1.5} delay={0.7} />
            <CreatureAt x={130} y={256} size={96} delay={0.2} fill="#bfe3c8" />
          </>
        ),
      };
    }
    case "month": {
      const best = wrapped.best_month!;
      const name = monthName(best.month);
      const [first, second] = agentShares(wrapped.agents);
      return {
        lead: "Nothing grew like",
        title: name,
        rest: `${formatWork(best.work_seconds)} of work, your fullest month`,
        scene: (
          <>
            <Ground x={150} y={194} w={256} depth={28} />
            <Tree x={92} y={190} size={2.1} fruit delay={0.25} />
            <Tree x={210} y={192} size={1.9} fruit delay={0.4} />
            <Tree x={150} y={222} size={2.5} fruit delay={0.55} />
            <text x={150} y={243} textAnchor="middle" fontSize="15" fontWeight="900" fill="var(--yard-on-grass)">
              {name}
            </text>
            {first && <CreatureAt x={44} y={304} size={48} delay={0.8} fill={first.color} />}
            {second && <CreatureAt x={254} y={306} size={38} delay={0.9} fill={second.color} />}
          </>
        ),
      };
    }
    case "streak": {
      const {days, from, to} = wrapped.longest_streak;
      const stones = path(days);
      const end = stones[stones.length - 1];
      return {
        lead: "You kept going for",
        title: `${formatCount(days)} days`,
        rest: `in a row, ${shortDate(from)} to ${shortDate(to)}`,
        scene: (
          <>
            <Hills y={130} />
            <Tree x={52} y={198} size={1.3} fruit />
            <Bush x={268} y={196} />
            {stones.map(({x, y, size}, i) => (
              <g key={i} className="yard-rise" style={{animationDelay: `${0.25 + i * 0.05}s`}}>
                <ellipse data-stone="" cx={x} cy={y} rx={13 * size} ry={7.5 * size} fill="var(--yard-stone)" stroke="var(--yard-stone-2)" strokeWidth="1.3" />
              </g>
            ))}
            <CreatureAt x={end.x} y={end.y + 2} size={52} delay={0.3 + stones.length * 0.05} fill="#8fd6a6" />
          </>
        ),
      };
    }
    case "agents": {
      const shares = agentShares(wrapped.agents);
      const sizes = shares.map((share) => creatureSize(share.percent, 104));
      const gap = (284 - sizes.reduce((sum, size) => sum + size, 0)) / (shares.length + 1);
      return {
        lead: "Your hardest worker was",
        title: shares[0].name,
        rest: shares[0].percent === 50 ? "with half of the hours" : `with ${shares[0].percent}% of the hours`,
        note,
        scene: (
          <>
            <Hills y={150} />
            {shares.map((share, i) => {
              const x = 8 + gap * (i + 1) + sizes.slice(0, i).reduce((sum, size) => sum + size, 0) + sizes[i] / 2;
              const y = 252 + i * 9;
              return (
                <g key={share.agent}>
                  <CreatureAt x={x} y={y} size={sizes[i]} delay={0.25 + i * 0.15} fill={share.color} />
                  <text x={x} y={y + 17} textAnchor="middle" fontSize="14" fontWeight="900" fill="var(--yard-on-grass)">
                    {share.percent}%
                  </text>
                  {i > 0 && (
                    <text x={x} y={y + 29} textAnchor="middle" fontSize="9" fontWeight="700" fill="var(--yard-on-grass)">
                      {share.name.split(" ")[0]}
                    </text>
                  )}
                </g>
              );
            })}
          </>
        ),
      };
    }
    case "projects": {
      const projects = topProjects(wrapped.projects);
      const spots = [
        {x: 70, y: 232, sign: 258},
        {x: 166, y: 210, sign: 226},
        {x: 248, y: 224, sign: 254},
      ];
      return {
        lead: "The most went into",
        title: projects[0].name,
        rest: `then ${projects
          .slice(1)
          .map((project) => project.name)
          .join(" and ")}`,
        note,
        scene: (
          <>
            <Sun x={52} y={62} fill="#ee8a63" />
            <Hills y={150} />
            {projects.map((project, i) => (
              <g key={project.name}>
                <Tree x={spots[i].x} y={spots[i].y} size={1.1 + 1.7 * (project.work_seconds / projects[0].work_seconds) ** 1.5} fruit delay={0.25 + i * 0.15} />
                <Sign x={Math.min(spots[i].x, 252)} y={spots[i].sign} name={project.name} note={formatWork(project.work_seconds)} />
              </g>
            ))}
          </>
        ),
      };
    }
  }
}

function Hills({y}: {y: number}) {
  return (
    <>
      <path d={`M0 ${y + 26}C70 ${y - 10} 190 ${y - 14} 300 ${y + 16}V340H0z`} fill="var(--yard-grass-2)" />
      <path d={`M0 ${y + 66}C100 ${y + 34} 210 ${y + 44} 300 ${y + 70}V340H0z`} fill="var(--yard-grass)" />
    </>
  );
}

function Sun({x, y, fill}: {x: number; y: number; fill: string}) {
  return (
    <>
      <circle cx={x} cy={y} r={40} fill={fill} opacity={0.25} />
      <circle cx={x} cy={y} r={25} fill={fill} />
    </>
  );
}

// Sign is a board on a post; a name too long for it is cut, and the page's
// text has it whole.
function Sign({x, y, name, note}: {x: number; y: number; name: string; note: string}) {
  const shown = name.length > 13 ? `${name.slice(0, 12)}…` : name;
  return (
    <g transform={`translate(${x} ${y})`}>
      <path d="M-2 0h4v26h-4z" fill="var(--yard-soil-2)" />
      <rect x={-42} y={-20} width={84} height={31} rx={7} fill="var(--yard-panel)" />
      <text textAnchor="middle" y={-7} fontSize="11" fontWeight="900" fill="var(--yard-ink)">
        {shown}
      </text>
      <text textAnchor="middle" y={5.5} fontSize="10" fontWeight="700" fill="var(--yard-muted)">
        {note}
      </text>
    </g>
  );
}

// MAX_STONES is how many stepping stones the path has room for.
export const MAX_STONES = 30;

// way is the winding way up the hill, sampled from its foot (0) to its top.
const way = Array.from({length: 201}, (_, i) => {
  const t = i / 200;
  return {x: 150 - 112 * Math.cos(2 * Math.PI * t) * (1 - 0.3 * t) + 70 * t * t, y: 302 - 110 * t, t};
});

// path is the streak's stepping stones, one a day up to MAX_STONES, evenly
// along the way, the further ones smaller.
function path(days: number): {x: number; y: number; size: number}[] {
  const count = Math.min(days, MAX_STONES);
  const crowd = Math.min(1, 12 / count + 0.25);
  const along = [0];
  for (let i = 1; i < way.length; i++) along.push(along[i - 1] + Math.hypot(way[i].x - way[i - 1].x, way[i].y - way[i - 1].y));
  return Array.from({length: count}, (_, i) => {
    const want = (along[along.length - 1] * i) / Math.max(1, count - 1);
    const {x, y, t} = way[along.findIndex((length) => length >= want - 1e-6)];
    return {x, y, size: (1 - 0.3 * t) * crowd};
  });
}
