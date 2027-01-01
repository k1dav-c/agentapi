// The hub's year in review (GET /api/wrapped): the year's work, spend,
// streaks and best days across every agent the hub watches, for the story
// and the card the Usage page's Work card opens. The hub adds the days up in the browser's
// time zone; this file turns them into what the card says.

import {knownAgentName} from "./agents";
import {formatTokens} from "./format";
import {hubCall} from "./hub-api";
import type {Fetcher} from "./http";
import type {HubWire} from "./hub";

// The answer's types, from the hub's schema (lib/hub/activity/wrapped.go).
export type WrappedStreak = HubWire["WrappedStreak"];
export type WrappedMonth = HubWire["WrappedMonth"];
export type WrappedDay = HubWire["WrappedDay"];
export type WrappedAgent = HubWire["WrappedAgent"];
export type WrappedProject = HubWire["WrappedProject"];
export type Wrapped = HubWire["WrappedBody"];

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

// The year the card opens on, beside the Work card that opens it so
// the hub's first load doesn't take this file in.
export {defaultWrappedYear} from "./hub-activity";

const utcOf = (date: string) => Date.parse(`${date}T00:00:00Z`);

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

// breakdownNote says how much of the work the agents' and the projects'
// figures are of, when that isn't all of it: a hub counted its agents' work
// before it kept whose it was. "Of the 339 hours (out of 664) with an agent
// on record".
export function breakdownNote(wrapped: Pick<Wrapped, "work_seconds" | "agents">): string | undefined {
  const known = wrapped.agents.reduce((sum, agent) => sum + Math.max(0, agent.work_seconds), 0);
  // A hundredth is rounding, and work still going on.
  if (known <= 0 || known >= wrapped.work_seconds * 0.99) return undefined;
  const [some, all] = [workFigure(known), workFigure(wrapped.work_seconds)];
  return `Of the ${some.value} ${some.unit} (out of ${all.value}${all.unit === some.unit ? "" : ` ${all.unit}`}) with an agent on record`;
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

// What grows in a month's bed of the yard, by its work against the busiest
// month's: soil without any, then a sprout, a bush, a tree, two trees, and
// an orchard. closed is a month the year doesn't count: before the hub kept
// it, or still to come.
export type Growth = 0 | 1 | 2 | 3 | 4 | 5;
export interface Bed {
  // 1 for January.
  month: number;
  growth: Growth;
  closed: boolean;
}

export function monthBeds(wrapped: Pick<Wrapped, "year" | "from" | "to" | "months">): Bed[] {
  const values = Array.from({length: 12}, (_, i) => Math.max(0, wrapped.months[i]?.work_seconds ?? 0));
  const most = Math.max(...values);
  return values.map((value, i) => {
    const key = `${wrapped.year}-${String(i + 1).padStart(2, "0")}`;
    const share = most > 0 ? value / most : 0;
    const growth = share <= 0 ? 0 : share < 0.35 ? 1 : share < 0.6 ? 2 : share < 0.75 ? 3 : share < 0.95 ? 4 : 5;
    return {month: i + 1, growth, closed: key < wrapped.from.slice(0, 7) || key > wrapped.to.slice(0, 7)};
  });
}

// A page of the story; the card is its last.
export type StoryPage = "total" | "month" | "streak" | "agents" | "projects" | "card";

// storyPages are the pages the year has something to say on: a best month
// among several, a streak of three days or more, a split between agents,
// and between projects. A year without work has the card alone.
export function storyPages(wrapped: Wrapped): StoryPage[] {
  if (!(wrapped.work_seconds > 0)) return ["card"];
  const pages: StoryPage[] = ["total"];
  if (wrapped.best_month && wrapped.months.filter((month) => month.work_seconds > 0).length > 1) pages.push("month");
  if (wrapped.longest_streak.days >= 3) pages.push("streak");
  if (agentShares(wrapped.agents).length > 1) pages.push("agents");
  if (topProjects(wrapped.projects).length > 1) pages.push("projects");
  return [...pages, "card"];
}

// An agent's share of the year's work.
export interface AgentShare {
  agent: string;
  name: string;
  color: string;
  // A whole percent; the shares add up to 100.
  percent: number;
  work_seconds: number;
}

// The color of each agent's creature; others take the next in line.
const AGENT_COLORS: Record<string, string> = {
  claude: "#f6b08a",
  codex: "#8fb8f5",
  pi: "#f2a9c4",
  agy: "#c9b8f2",
};
const SPARE_COLORS = ["#bfe3c8", "#f3d79a", "#ddd8c6"];

// agentShares are the agents with work, the most first, each with its
// name from the chat's table, its color and its share in whole percents
// that add up to 100 (largest remainder), without those that round to none. Past max, the rest are one share,
// "Others", so they fit in a line.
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
  const shares = working.map((agent, i) => ({
    agent: agent.agent,
    name: agent.agent === "other" ? "Other" : agent.agent === "others" ? "Others" : (knownAgentName(agent.agent) ?? agent.agent),
    color: AGENT_COLORS[agent.agent] ?? SPARE_COLORS[spare++ % SPARE_COLORS.length],
    percent: percents[i],
    work_seconds: agent.work_seconds,
  }));
  return shares.filter((share) => share.percent > 0);
}

// topProjects are the n projects that worked the most.
export function topProjects(projects: WrappedProject[], n = 3): WrappedProject[] {
  return projects
    .filter((project) => project.work_seconds > 0)
    .sort((a, b) => b.work_seconds - a.work_seconds)
    .slice(0, n);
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
