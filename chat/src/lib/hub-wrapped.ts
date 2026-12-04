// The hub's year in review (GET /api/wrapped): the year's work, spend,
// streaks and best days across every agent the hub watches, for the card
// the overview's Activity opens. The hub adds the days up in the browser's
// time zone; this file turns them into what the card says.

import {knownAgentName} from "./agents";
import {formatTokens} from "./format";
import {hubCall} from "./hub-api";
import {levelOf, levelThresholds} from "./hub-activity";
import type {Fetcher} from "./http";

// TODO(integration): replace with hub-schema.ts Wrapped types
export interface WrappedTokens {
  input: number;
  output: number;
  cache_write: number;
  cache_read: number;
  total: number;
}

export interface WrappedStreak {
  days: number;
  from: string;
  to: string;
}

export interface WrappedMonth {
  work_seconds: number;
  usd: number;
}

export interface WrappedDay {
  date: string;
  work_seconds: number;
}

export interface WrappedAgent {
  agent: string;
  work_seconds: number;
  usd: number;
}

export interface WrappedProject {
  name: string;
  work_seconds: number;
  usd: number;
}

export interface WrappedDispatch {
  issues: number;
  pull_requests: number;
  merged: number;
}

export interface Wrapped {
  year: number;
  time_zone: string;
  // The first and last days counted, YYYY-MM-DD: from is after January 1
  // when the hub kept its activity later, to is today in the year under way.
  from: string;
  to: string;
  since: string;
  // The first day of the per-agent and per-project breakdown; "" if none.
  breakdown_since: string;
  work_seconds: number;
  usd: number;
  tokens: WrappedTokens;
  active_days: number;
  longest_streak: WrappedStreak;
  current_streak: number;
  best_month: {month: number; work_seconds: number} | null;
  best_weekday: {weekday: number; work_seconds: number} | null;
  busiest_day: {date: string; work_seconds: number} | null;
  months: WrappedMonth[];
  weekdays: {work_seconds: number}[];
  days: WrappedDay[];
  agents: WrappedAgent[];
  projects: WrappedProject[];
  instances: number;
  dispatch: WrappedDispatch;
}

// parseWrapped checks the hub's answer; undefined when it isn't one.
export function parseWrapped(body: unknown): Wrapped | undefined {
  const value = body as Partial<Wrapped> | null;
  if (
    !value ||
    typeof value.year !== "number" ||
    typeof value.from !== "string" ||
    typeof value.to !== "string" ||
    typeof value.work_seconds !== "number" ||
    !Array.isArray(value.days) ||
    !Array.isArray(value.months)
  ) {
    return undefined;
  }
  return value as Wrapped;
}

// fetchWrapped reads the year in review of year in timeZone; it throws
// ApiError.
export async function fetchWrapped(root: string, year: number, timeZone: string, fetcher?: Fetcher): Promise<Wrapped> {
  const response = await hubCall(root, fetcher)(`/api/wrapped?year=${year}&tz=${encodeURIComponent(timeZone)}`);
  const wrapped = parseWrapped(await response.json().catch(() => null));
  if (!wrapped) throw new Error("The hub's answer has no year in review.");
  return wrapped;
}

// The year the card opens on, beside the Activity card that opens it so
// the hub's first load doesn't take this file in.
export {defaultWrappedYear} from "./hub-activity";

// The card's colors: its dark ground and the blocks'.
export const WRAPPED_COLORS = {
  ground: "#0b0b0b",
  panel: "#1a1a1a",
  lime: "#d4ff3f",
  pink: "#ff4fb3",
  lavender: "#c9b8ff",
  orange: "#ff6b1a",
  blue: "#2f3cf5",
} as const;

const utcOf = (date: string) => Date.parse(`${date}T00:00:00Z`);
const DAY_MS = 24 * 3600 * 1000;

// formatCount is a whole number for a big figure: "7", "1,234", then
// compact from 10,000 on so it fits a block: "12.3k", "123k", "1.2M";
// 999,500 is 1M, not 1000k.
export function formatCount(n: number): string {
  const value = Math.max(0, Math.round(n));
  if (value < 10_000) return value.toLocaleString("en-US");
  if (value < 999_500) {
    const k = value / 1000;
    return `${k < 99.95 ? k.toFixed(1).replace(/\.0$/, "") : Math.round(k)}k`;
  }
  const m = value / 1e6;
  return `${m < 99.95 ? m.toFixed(1).replace(/\.0$/, "") : Math.round(m)}M`;
}

// workFigure is the work time as the card's big number and its unit:
// minutes below an hour, hours with a decimal below ten, whole hours on.
// Rounded down, as the hub's other work figures.
export function workFigure(seconds: number): {value: string; unit: string} {
  if (seconds < 3600) {
    const minutes = Math.floor(Math.max(0, seconds) / 60);
    return {value: String(minutes), unit: minutes === 1 ? "minute" : "minutes"};
  }
  if (seconds < 36_000) {
    const hours = Math.floor(seconds / 360) / 10;
    return {value: String(hours), unit: hours === 1 ? "hour" : "hours"};
  }
  return {value: formatCount(Math.floor(seconds / 3600)), unit: "hours"};
}

// formatSpend is the year's spend at a glance: "$0", "$4.20", "$612",
// "$4,524", then compact: "$12.3k", "$123k", "$1.2M".
export function formatSpend(usd: number): string {
  if (!(usd >= 0.005)) return "$0";
  if (usd < 10) return `$${usd.toFixed(2)}`;
  return `$${formatCount(usd)}`;
}

// tokensLine says the tokens under the spend: "1.2B tokens".
export function tokensLine(tokens: number): string {
  return `${formatTokens(tokens)} tokens`;
}

const MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
const WEEKDAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

// monthName names a month, 1 to 12; "" for another number.
export const monthName = (month: number) => MONTHS[month - 1] ?? "";
// weekdayShort names a weekday, 0 (Sunday) to 6, short: "Tue".
export const weekdayShort = (weekday: number) => WEEKDAYS[weekday]?.slice(0, 3) ?? "";
// weekdayName names a weekday in full.
export const weekdayName = (weekday: number) => WEEKDAYS[weekday] ?? "";

// shortDate is a YYYY-MM-DD day as "Nov 3".
export function shortDate(date: string): string {
  const time = utcOf(date);
  if (Number.isNaN(time)) return "";
  return new Date(time).toLocaleDateString("en-US", {month: "short", day: "numeric", timeZone: "UTC"});
}

// partialSince is the day the card's year starts at when it isn't January
// 1 (the hub kept its activity later): "Nov 3"; undefined for a whole year.
export function partialSince(wrapped: Pick<Wrapped, "year" | "from">): string | undefined {
  return wrapped.from > `${wrapped.year}-01-01` ? shortDate(wrapped.from) : undefined;
}

// breakdownNote says when the agents' and projects' breakdown starts, when
// later than the card's year: "Breakdown since Dec 4".
export function breakdownNote(wrapped: Pick<Wrapped, "from" | "breakdown_since">): string | undefined {
  return wrapped.breakdown_since && wrapped.breakdown_since > wrapped.from ? `Breakdown since ${shortDate(wrapped.breakdown_since)}` : undefined;
}

const plural = (n: number, one: string, many: string) => `${n.toLocaleString("en-US")} ${n === 1 ? one : many}`;

// subline is what the header says under the year: "3 agents · 12
// projects", either left out when the hub doesn't know it.
export function subline(wrapped: Pick<Wrapped, "agents" | "instances">): string {
  const agents = wrapped.agents.filter((agent) => agent.work_seconds > 0).length;
  const parts = [];
  if (agents > 0) parts.push(plural(agents, "agent", "agents"));
  if (wrapped.instances > 0) parts.push(plural(wrapped.instances, "project", "projects"));
  return parts.join(" · ");
}

// A power level: a title for the year's work time, from the first rung to
// the top, as a gardener's (Tendyard tends a yard of agents).
export interface PowerLevel {
  level: number;
  title: string;
  // The hours from which the title holds.
  from: number;
}

export const POWER_LEVELS: readonly PowerLevel[] = [
  {level: 1, title: "Seedling", from: 0},
  {level: 2, title: "Sprout", from: 1},
  {level: 3, title: "Gardener", from: 10},
  {level: 4, title: "Head Gardener", from: 100},
  {level: 5, title: "Orchard Keeper", from: 500},
  {level: 6, title: "Forest Maker", from: 2000},
];

// powerLevel is the title of a year's work time.
export function powerLevel(seconds: number): PowerLevel {
  const hours = seconds / 3600;
  return POWER_LEVELS.findLast((rung) => hours >= rung.from) ?? POWER_LEVELS[0];
}

// monthBars are the months' work as heights from 0 to 1 of the busiest;
// a month with any work shows at least a sliver.
export function monthBars(months: WrappedMonth[]): number[] {
  const values = Array.from({length: 12}, (_, i) => Math.max(0, months[i]?.work_seconds ?? 0));
  const most = Math.max(...values);
  return values.map((value) => (most > 0 && value > 0 ? Math.max(0.06, value / most) : 0));
}

// An agent's share of the year's work, for the card's bar.
export interface AgentShare {
  agent: string;
  name: string;
  color: string;
  // A whole percent; the shares add up to 100.
  percent: number;
  work_seconds: number;
}

// The color of each agent on the card; others take the next in line.
const AGENT_COLORS: Record<string, string> = {
  claude: WRAPPED_COLORS.orange,
  codex: WRAPPED_COLORS.blue,
  pi: WRAPPED_COLORS.pink,
  agy: WRAPPED_COLORS.lavender,
};
const SPARE_COLORS = [WRAPPED_COLORS.lime, "#7a7a7a", "#4a4a4a"];

// agentShares are the agents with work, the most first, each with its
// name from the chat's table, its color and its share in whole percents
// that add up to 100 (largest remainder). Past max, the rest are one share,
// "Others", so the card's legend keeps to a line.
export function agentShares(agents: WrappedAgent[], max = 4): AgentShare[] {
  let working = agents.filter((agent) => agent.work_seconds > 0).sort((a, b) => b.work_seconds - a.work_seconds);
  if (working.length > max) {
    const rest = working.slice(max - 1).reduce((sum, agent) => ({...sum, work_seconds: sum.work_seconds + agent.work_seconds, usd: sum.usd + agent.usd}), {
      agent: "others",
      work_seconds: 0,
      usd: 0,
    });
    working = [...working.slice(0, max - 1), rest];
  }
  const total = working.reduce((sum, agent) => sum + agent.work_seconds, 0);
  if (total === 0) return [];
  const exact = working.map((agent) => (agent.work_seconds / total) * 100);
  const percents = exact.map(Math.floor);
  let left = 100 - percents.reduce((sum, p) => sum + p, 0);
  for (const i of exact.map((value, i) => ({i, rest: value - Math.floor(value)})).sort((a, b) => b.rest - a.rest).map((r) => r.i)) {
    if (left <= 0) break;
    percents[i]++;
    left--;
  }
  let spare = 0;
  return working.map((agent, i) => ({
    agent: agent.agent,
    name: agent.agent === "other" ? "Other" : agent.agent === "others" ? "Others" : (knownAgentName(agent.agent) ?? agent.agent),
    color: AGENT_COLORS[agent.agent] ?? SPARE_COLORS[spare++ % SPARE_COLORS.length],
    percent: percents[i],
    work_seconds: agent.work_seconds,
  }));
}

// topProjects are the n projects that worked the most.
export function topProjects(projects: WrappedProject[], n = 3): WrappedProject[] {
  return projects
    .filter((project) => project.work_seconds > 0)
    .sort((a, b) => b.work_seconds - a.work_seconds)
    .slice(0, n);
}

// hasDispatch says whether the dispatch did anything in the year.
export function hasDispatch(dispatch: WrappedDispatch | undefined): dispatch is WrappedDispatch {
  return !!dispatch && dispatch.issues + dispatch.pull_requests + dispatch.merged > 0;
}

// A day of the card's heatmap: its level 0 to 4 by the work quantiles of
// the days with any; outside, a day of the year the card doesn't count
// (before from, or after to: still to come).
export interface WrappedCell {
  date: string;
  level: 0 | 1 | 2 | 3 | 4;
  outside: boolean;
}

// wrappedGrid lays the whole year out as weeks (columns), Sunday on top:
// the first column starts on the Sunday on or before January 1, and the
// days of another year in the first and last columns are null.
export function wrappedGrid(wrapped: Pick<Wrapped, "year" | "from" | "to" | "days">): (WrappedCell | null)[][] {
  const work = new Map(wrapped.days.map((day) => [day.date, day.work_seconds]));
  const thresholds = levelThresholds(wrapped.days.map((day) => day.work_seconds));
  const first = utcOf(`${wrapped.year}-01-01`);
  const last = utcOf(`${wrapped.year}-12-31`);
  const start = first - new Date(first).getUTCDay() * DAY_MS;
  const weeks: (WrappedCell | null)[][] = [];
  for (let time = start; time <= last; time += 7 * DAY_MS) {
    const week: (WrappedCell | null)[] = [];
    for (let d = 0; d < 7; d++) {
      const day = time + d * DAY_MS;
      if (day < first || day > last) {
        week.push(null);
        continue;
      }
      const date = new Date(day).toISOString().slice(0, 10);
      const outside = date < wrapped.from || date > wrapped.to;
      week.push({date, outside, level: outside ? 0 : levelOf(work.get(date) ?? 0, thresholds)});
    }
    weeks.push(week);
  }
  return weeks;
}

// wrappedFileName is the PNG's name.
export const wrappedFileName = (year: number) => `tendyard-wrapped-${year}.png`;

// wrappedSummary says the card in words, for a screen reader.
export function wrappedSummary(wrapped: Wrapped): string {
  if (wrapped.work_seconds <= 0) return `${wrapped.year}: no work counted yet.`;
  const work = workFigure(wrapped.work_seconds);
  const parts = [`${wrapped.year}: ${work.value} ${work.unit} of work`, `${formatSpend(wrapped.usd)} spent`, `${tokensLine(wrapped.tokens.total)}`];
  if (wrapped.longest_streak.days > 0) parts.push(`longest streak ${plural(wrapped.longest_streak.days, "day", "days")}`);
  if (wrapped.best_month) parts.push(`best month ${monthName(wrapped.best_month.month)}`);
  if (wrapped.best_weekday) parts.push(`best day ${weekdayName(wrapped.best_weekday.weekday)}`);
  return `${parts.join(", ")}.`;
}
