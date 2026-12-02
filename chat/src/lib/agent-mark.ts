// The small mark that stands for the agent in the header and the tab icon:
// its logo from the agents' table, or a tinted square.

import {DEFAULT_TINT, agentInfo, type MarkPath, type Tint} from "./agents";

// squareTint is the color of the agent's square.
export function squareTint(agentType: string): Tint {
  return agentInfo(agentType)?.tint ?? DEFAULT_TINT;
}

// fillOf is a path's color on the page (css) or in the tab icon (literal).
export function fillOf(path: MarkPath, on: keyof Tint): string {
  return typeof path.fill === "string" ? path.fill : path.fill[on];
}

// SVG markup for the agent mark inside the square (x, y, size), for the
// tab icon.
export function agentMarkSvg(agentType: string, x: number, y: number, size: number): string {
  const mark = agentInfo(agentType)?.mark;
  if (!mark) return `<rect x="${x}" y="${y}" width="${size}" height="${size}" rx="${size / 4}" fill="${squareTint(agentType).literal}"/>`;
  const paths = mark.paths.map((path) => `<path fill="${fillOf(path, "literal")}" d="${path.d}"/>`).join("");
  return `<svg x="${x}" y="${y}" width="${size}" height="${size}" viewBox="${mark.viewBox}">${paths}</svg>`;
}
