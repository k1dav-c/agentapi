// Years in review as the hub answers GET /api/wrapped, for the card's
// tests and its visual check: a whole year with every figure, a partial
// one (the hub kept its activity from November 3), and an empty hub.

import type {Wrapped, WrappedDay} from "@/lib/hub-wrapped";

const DAY_MS = 24 * 3600 * 1000;
const dateOf = (time: number) => new Date(time).toISOString().slice(0, 10);

// A small seeded random, so the fixture is the same in every run.
function random(seed: number) {
  let state = seed >>> 0;
  return () => {
    state = (state * 1664525 + 1013904223) >>> 0;
    return state / 2 ** 32;
  };
}

// days are from..to, each with work: none on some weekend days, more in
// the busy months, from rand.
function days(from: string, to: string, seed: number): WrappedDay[] {
  const rand = random(seed);
  const out: WrappedDay[] = [];
  for (let time = Date.parse(`${from}T00:00:00Z`); time <= Date.parse(`${to}T00:00:00Z`); time += DAY_MS) {
    const date = new Date(time);
    const weekend = date.getUTCDay() === 0 || date.getUTCDay() === 6;
    const month = date.getUTCMonth();
    const busy = month >= 8 ? 1.6 : month >= 4 ? 1.1 : 0.7;
    const r = rand();
    const work = (weekend && r < 0.55) || r < 0.08 ? 0 : Math.round((1800 + rand() * 30_000) * busy);
    out.push({date: dateOf(time), work_seconds: work});
  }
  return out;
}

// wrappedOf adds up days into the rest of the answer, as the hub does.
function wrappedOf(year: number, from: string, to: string, list: WrappedDay[], extra: Partial<Wrapped>): Wrapped {
  const months = Array.from({length: 12}, () => ({work_seconds: 0, usd: 0}));
  const weekdays = Array.from({length: 7}, () => ({work_seconds: 0}));
  let work = 0;
  let active = 0;
  let longest = {days: 0, from: "", to: ""};
  let run = 0;
  let runFrom = "";
  let busiest: Wrapped["busiest_day"] = null;
  for (const day of list) {
    const date = new Date(`${day.date}T00:00:00Z`);
    months[date.getUTCMonth()].work_seconds += day.work_seconds;
    months[date.getUTCMonth()].usd += day.work_seconds * 0.0011;
    weekdays[date.getUTCDay()].work_seconds += day.work_seconds;
    work += day.work_seconds;
    if (day.work_seconds > 0) {
      active++;
      if (run === 0) runFrom = day.date;
      run++;
      if (run > longest.days) longest = {days: run, from: runFrom, to: day.date};
      if (!busiest || day.work_seconds > busiest.work_seconds) busiest = {date: day.date, work_seconds: day.work_seconds};
    } else {
      run = 0;
    }
  }
  const bestMonth = months.reduce((best, m, i) => (m.work_seconds > months[best].work_seconds ? i : best), 0);
  const bestWeekday = weekdays.reduce((best, w, i) => (w.work_seconds > weekdays[best].work_seconds ? i : best), 0);
  const usd = Math.round(work * 0.0011 * 100) / 100;
  return {
    year,
    time_zone: "Asia/Taipei",
    from,
    to,
    since: from,
    breakdown_since: from,
    work_seconds: work,
    usd,
    tokens: {input: work * 900, output: work * 120, cache_write: work * 400, cache_read: work * 9000, total: work * 10_420},
    active_days: active,
    longest_streak: longest,
    current_streak: run,
    best_month: work > 0 ? {month: bestMonth + 1, work_seconds: months[bestMonth].work_seconds} : null,
    best_weekday: work > 0 ? {weekday: bestWeekday, work_seconds: weekdays[bestWeekday].work_seconds} : null,
    busiest_day: busiest,
    months,
    weekdays,
    days: list,
    agents: [],
    projects: [],
    instances: 0,
    dispatch: {issues: 0, pull_requests: 0, merged: 0},
    ...extra,
  };
}

// fullYear is 2025 from January 1 to December 31: four agents, a dozen
// projects, the dispatch busy.
export function fullYear(): Wrapped {
  const list = days("2025-01-01", "2025-12-31", 2025);
  const work = list.reduce((sum, day) => sum + day.work_seconds, 0);
  return wrappedOf(2025, "2025-01-01", "2025-12-31", list, {
    agents: [
      {agent: "claude", work_seconds: Math.round(work * 0.52), usd: 2100},
      {agent: "codex", work_seconds: Math.round(work * 0.29), usd: 1300},
      {agent: "pi", work_seconds: Math.round(work * 0.13), usd: 600},
      {agent: "agy", work_seconds: Math.round(work * 0.06), usd: 280},
    ],
    projects: [
      {name: "checkout-api", work_seconds: Math.round(work * 0.24), usd: 1100},
      {name: "billing-service", work_seconds: Math.round(work * 0.17), usd: 790},
      {name: "design-system", work_seconds: Math.round(work * 0.12), usd: 540},
      {name: "mobile-app", work_seconds: Math.round(work * 0.08), usd: 360},
      {name: "infra", work_seconds: Math.round(work * 0.05), usd: 210},
    ],
    instances: 12,
    dispatch: {issues: 148, pull_requests: 121, merged: 97},
  });
}

// partialYear is 2026 as the hub kept it: from November 3 to today,
// December 4, the breakdown only since December 1.
export function partialYear(): Wrapped {
  const list = days("2026-11-03", "2026-12-04", 2026);
  const work = list.reduce((sum, day) => sum + day.work_seconds, 0);
  return wrappedOf(2026, "2026-11-03", "2026-12-04", list, {
    since: "2026-11-03",
    breakdown_since: "2026-12-01",
    agents: [
      {agent: "claude", work_seconds: Math.round(work * 0.05), usd: 30},
      {agent: "codex", work_seconds: Math.round(work * 0.02), usd: 9},
    ],
    projects: [{name: "checkout-api", work_seconds: Math.round(work * 0.04), usd: 22}],
    instances: 3,
  });
}

// emptyYear is a hub that hasn't seen any work this year.
export function emptyYear(): Wrapped {
  const list = days("2026-12-04", "2026-12-04", 1).map((day) => ({...day, work_seconds: 0}));
  return wrappedOf(2026, "2026-12-04", "2026-12-04", list, {breakdown_since: ""});
}
