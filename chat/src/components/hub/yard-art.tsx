// The year in review's drawings: what grows in the yard, its twelve beds
// seen from above at an angle, and the agents' creatures, as SVG in the
// .yard colors (globals.css).

import {HappyCreature} from "./creature";
import type {Bed, Growth} from "@/lib/hub-wrapped";

// Where a plant stands (the foot of its stem), how large, and when it
// grows, in seconds after the page shows; still without one.
interface Spot {
  x: number;
  y: number;
  size?: number;
  delay?: number;
}

// Grown places children at a spot and lets them grow from their foot.
function Grown({x, y, size = 1, delay, children}: Spot & {children: React.ReactNode}) {
  return (
    <g transform={`translate(${x} ${y}) scale(${size})`}>
      <g className={delay === undefined ? undefined : "yard-grow"} style={delay === undefined ? undefined : {animationDelay: `${delay}s`}}>
        {children}
      </g>
    </g>
  );
}

export function Shoot(spot: Spot) {
  return (
    <Grown {...spot}>
      <path
        d="M0 0V-7M0-6c-1-5-5-6-8-5 0 4 4 6 8 5zM0-6c1-4 4-5 7-4 0 3-3 5-7 4z"
        fill="var(--yard-leaf)"
        stroke="var(--yard-leaf)"
        strokeWidth="1.4"
        strokeLinejoin="round"
      />
    </Grown>
  );
}

export function Bush(spot: Spot) {
  return (
    <Grown {...spot}>
      <circle cx="-6" cy="-6" r="6" fill="var(--yard-leaf)" />
      <circle cx="6" cy="-6" r="6" fill="var(--yard-leaf)" />
      <circle cx="0" cy="-10" r="7.5" fill="var(--yard-leaf-2)" />
    </Grown>
  );
}

const FRUIT = [
  [-9, -19],
  [8, -22],
  [0, -31],
  [-4, -24],
  [5, -34],
];

export function Tree({fruit, ...spot}: Spot & {fruit?: boolean}) {
  return (
    <Grown {...spot}>
      <path d="M-2.5 0h5l-1-16h-3z" fill="var(--yard-soil-2)" />
      <circle cx="-9" cy="-20" r="10" fill="var(--yard-leaf)" />
      <circle cx="9" cy="-20" r="10" fill="var(--yard-leaf)" />
      <circle cx="0" cy="-29" r="13" fill="var(--yard-leaf-2)" />
      {fruit && FRUIT.map(([x, y]) => <circle key={`${x}${y}`} cx={x} cy={y} r="2.6" fill="#f2803f" />)}
    </Grown>
  );
}

// CreatureAt is an agent's creature, size wide, its feet at x and y; it
// hops in after delay.
export function CreatureAt({x, y, size = 24, delay, fill}: Spot & {fill: string}) {
  return (
    <g transform={`translate(${x - size / 2} ${y - size * 0.84}) scale(${size / 24})`}>
      <g className={delay === undefined ? undefined : "yard-grow"} style={delay === undefined ? undefined : {animationDelay: `${delay}s`}}>
        <HappyCreature fill={fill} />
      </g>
    </g>
  );
}

// Plants are what a bed of growth has, around its middle.
function Plants({growth}: {growth: Growth}) {
  switch (growth) {
    case 0:
      return null;
    case 1:
      return (
        <>
          <Shoot x={-8} y={2} />
          <Shoot x={11} y={-3} size={0.8} />
        </>
      );
    case 2:
      return (
        <>
          <Bush x={-5} y={2} />
          <Shoot x={15} y={-1} />
        </>
      );
    case 3:
      return (
        <>
          <Tree x={-5} y={0} size={0.95} />
          <Bush x={15} y={4} size={0.7} />
        </>
      );
    case 4:
      return (
        <>
          <Tree x={-9} y={-2} size={1.05} fruit />
          <Tree x={14} y={3} size={0.85} />
        </>
      );
    case 5:
      return (
        <>
          <Tree x={-15} y={-3} size={1.05} fruit />
          <Tree x={17} y={-2} size={0.95} fruit />
          <Tree x={1} y={7} size={1.15} fruit />
        </>
      );
  }
}

// Ground is a bed of grass on its soil, w wide, around x and y; slope is half
// its height to its width.
export function Ground({x, y, w, depth, slope = 0.28, even}: {x: number; y: number; w: number; depth: number; slope?: number; even?: boolean}) {
  const a = w / 2;
  const b = w * slope;
  return (
    <>
      <path d={`M${x - a} ${y}L${x} ${y + b}v${depth}L${x - a} ${y + depth}z`} fill="var(--yard-soil)" />
      <path d={`M${x + a} ${y}L${x} ${y + b}v${depth}L${x + a} ${y + depth}z`} fill="var(--yard-soil-2)" />
      <path d={`M${x} ${y - b}L${x + a} ${y}L${x} ${y + b}L${x - a} ${y}z`} fill={even ? "var(--yard-grass-2)" : "var(--yard-grass)"} />
    </>
  );
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
export const YARD_WIDTH = 352;
export const YARD_HEIGHT = 238;

// Yard is the year as twelve beds, four a row from the back, each with
// what grew in its month.
export function Yard({beds}: {beds: Bed[]}) {
  const w = 100;
  const h = 62;
  // Back to front, so what stands nearer covers what is behind it.
  const placed = beds
    .map((bed, i) => ({bed, row: Math.floor(i / 4), column: i % 4}))
    .sort((a, b) => a.row + a.column - (b.row + b.column))
    .map(({bed, row, column}) => ({bed, even: (row + column) % 2 === 0, x: YARD_WIDTH / 2 - w / 4 + ((column - row) * w) / 2, y: 38 + ((column + row) * h) / 2}));
  return (
    <svg width={YARD_WIDTH} height={YARD_HEIGHT} viewBox={`0 0 ${YARD_WIDTH} ${YARD_HEIGHT}`} aria-hidden="true" className="block overflow-visible">
      {placed.map(({bed, even, x, y}) => (
        <g key={bed.month} data-bed={bed.month} data-growth={bed.closed ? "closed" : bed.growth} opacity={bed.closed ? 0.4 : undefined}>
          <Ground x={x} y={y} w={w - 5} slope={0.31} depth={9} even={even} />
          <g transform={`translate(${x + 11} ${y}) scale(.76)`}>
            <Plants growth={bed.growth} />
          </g>
        </g>
      ))}
      {/* Over the trees in front, edged in their bed's green. */}
      {placed.map(({bed, even, x, y}) => (
        <text
          key={bed.month}
          x={x - 23}
          y={y + 4}
          textAnchor="middle"
          fontSize="10.5"
          fontWeight="800"
          fill="var(--yard-on-grass)"
          stroke={even ? "var(--yard-grass-2)" : "var(--yard-grass)"}
          strokeWidth="3"
          paintOrder="stroke"
          opacity={bed.closed ? 0.5 : undefined}
        >
          {MONTHS[bed.month - 1]}
        </text>
      ))}
    </svg>
  );
}
