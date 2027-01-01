// The organization's statistics collector, for its page (agentapi stats
// serve, lib/orgstats/collector): signing in, the figures of a range, and
// the people who may report.

import type {HubWire} from "./hub";
import {call as httpCall, jsonInit, type Fetcher} from "./http";
import {knownAgentName} from "./agents";
import type {Stack} from "./hub-usage";

export type Stats = HubWire["StatsBody"];
export type StatsPerson = HubWire["StatsPerson"];
export type StatsFeature = HubWire["StatsFeature"];
export type StatsPersonKey = HubWire["StatsPersonKey"];
export type StatsRange = Stats["range"];

export const statsRanges: {key: StatsRange; label: string; title: string}[] = [
  {key: "7d", label: "7 d", title: "The last 7 days"},
  {key: "30d", label: "30 d", title: "The last 30 days"},
  {key: "90d", label: "90 d", title: "The last 90 days"},
];

export function createStatsAPI(root: string, fetcher: Fetcher = (url, init) => fetch(url, init)) {
  const call = (path: string, init: RequestInit = {}) =>
    httpCall(fetcher, `${root}${path}`, {credentials: "same-origin", ...init}, {
      unanswered: "The collector didn't answer.",
      refused: (status) => `The collector answered ${status}.`,
    });
  const read = async <T>(path: string, init?: RequestInit): Promise<T> => (await call(path, init)).json() as Promise<T>;
  const person = (id: string) => `/api/people/${encodeURIComponent(id)}`;
  return {
    signedIn: async () => (await read<HubWire["StatsSession"]>("/api/session")).authenticated,
    signIn: async (token: string) => void (await call("/api/session", jsonInit("POST", {token} satisfies HubWire["StatsSignIn"]))),
    signOut: async () => void (await call("/api/session", {method: "DELETE"})),
    stats: (range: StatsRange) => read<Stats>(`/api/stats?range=${range}`),
    csvURL: (range: StatsRange) => `${root}/api/stats?range=${range}&format=csv`,
    addPerson: (name: string) => read<StatsPersonKey>("/api/people", jsonInit("POST", {name} satisfies HubWire["StatsPersonChange"])),
    rename: async (id: string, name: string) => void (await call(person(id), jsonInit("PATCH", {name} satisfies HubWire["StatsPersonChange"]))),
    newKey: (id: string) => read<StatsPersonKey>(`${person(id)}/key`, {method: "POST"}),
    remove: async (id: string) => void (await call(person(id), {method: "DELETE"})),
  };
}

export type StatsAPI = ReturnType<typeof createStatsAPI>;

// personLink is what a person pastes in their hub. The key goes after the
// #, which a browser sends to no server.
export const personLink = (root: string, key: string) => `${root}/join#${key}`;

// spendStack is everyone's spend each day, one series, for the bars of the
// hub's Spend & tokens card.
export function spendStack(stats: Stats): Stack {
  const key = "spend";
  return {
    series: [{key, name: "Spend", value: stats.usd, color: 0}],
    bars: stats.days.map((day) => ({date: day.day, total: day.usd, segments: day.usd > 0 ? [{key, value: day.usd}] : []})),
    max: Math.max(0, ...stats.days.map((day) => day.usd)),
  };
}

// modelLabel says the names the reports use for a model they don't name.
export const modelLabel = (key: string) => (key === "other" ? "Other models" : key === "unknown" ? "Unknown model" : key);

// agentLabel is an agent type in words; custom is every one the reports
// don't name.
export const agentLabel = (key: string) => (key === "custom" ? "Other agents" : (knownAgentName(key) ?? key));

// taskCount is how many tasks ended.
export const taskCount = (f: Pick<Stats, "completed" | "failed" | "limited">) => f.completed + f.failed + f.limited;
