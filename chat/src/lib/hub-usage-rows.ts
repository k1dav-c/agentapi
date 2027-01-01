// The rows of the Usage page's Spend & tokens card: each agent, machine,
// provider, model or group with its last 24 hours and 7 days, as the agents'
// summaries and the machines' reporters say them now, beside its figures
// over the range of the bars, from the hub's usage history
// (lib/hub-usage). Both name a row by the same key.

import {displayName, type HubInstance} from "./hub";
import {groupOf} from "./hub-groups";
import {machineOf} from "./hub-machines";
import type {MachineUsage} from "./hub-machine-usage";
import {countedSpends, currentSpend, noTokens, type Tokens} from "./hub-spend";
import {seriesName, type Stack, type UsageHistory, type UsageSplit} from "./hub-usage";

export interface Figures {
  usd: number;
  tokens: Tokens;
}

const noFigures = (): Figures => ({usd: 0, tokens: noTokens()});

function add(sum: Figures, more: Figures): void {
  sum.usd += more.usd;
  for (const kind of Object.keys(sum.tokens) as (keyof Tokens)[]) sum.tokens[kind] += more.tokens[kind];
}

// sumFigures adds up what is there; undefined when nothing is.
function sumFigures(all: (Figures | undefined)[]): Figures | undefined {
  const there = all.filter((figures) => figures !== undefined);
  if (there.length === 0) return undefined;
  const sum = noFigures();
  for (const figures of there) add(sum, figures);
  return sum;
}

// A spend scope's figures now: an agent's, or one only its machine's
// reporter reports (no instance).
interface LiveScope {
  instance?: HubInstance;
  machine: string;
  // outside is the key and name of sessions no Tendyard instance ever
  // reported.
  outside?: {key: string};
  day: Figures;
  week: Figures;
}

// LiveUsage is the last 24 hours and 7 days: every scope once, in all and
// each.
export interface LiveUsage {
  day: Figures;
  week: Figures;
  // elsewhere is the part of week no connected agent reports: sessions a
  // machine's reporter found.
  elsewhere: Figures;
  // counted is how many agents report what they spend.
  counted: number;
  scopes: LiveScope[];
  // whole are the machines whose reporter reports every session on them.
  whole: ReadonlySet<string>;
}

// liveUsage adds up what the connected agents report and, for the scopes
// none of them does, what the machines' reporters report.
export function liveUsage(instances: readonly HubInstance[], reports: readonly MachineUsage[] = []): LiveUsage {
  const live: LiveUsage = {
    day: noFigures(),
    week: noFigures(),
    elsewhere: noFigures(),
    counted: instances.filter((instance) => currentSpend(instance)).length,
    scopes: [],
    whole: new Set(reports.map((report) => report.machine)),
  };
  const seen = new Set<string>();
  for (const {instance, spend} of countedSpends(instances)) {
    if (spend.scope) seen.add(spend.scope);
    live.scopes.push({
      instance,
      machine: machineOf(instance),
      day: {usd: spend.day_usd, tokens: spend.day_tokens ?? noTokens()},
      week: {usd: spend.week_usd, tokens: spend.week_tokens ?? noTokens()},
    });
  }
  for (const report of reports) {
    for (const scope of report.scopes) {
      if (seen.has(scope.scope)) continue;
      const week = {usd: scope.week_usd, tokens: scope.week_tokens};
      add(live.elsewhere, week);
      live.scopes.push({
        machine: report.machine,
        outside: scope.outside ? {key: `${report.machine}/outside/${scope.agent}/${scope.directory}`} : undefined,
        day: {usd: scope.day_usd, tokens: scope.day_tokens},
        week,
      });
    }
  }
  for (const scope of live.scopes) {
    add(live.day, scope.day);
    add(live.week, scope.week);
  }
  return live;
}

interface LiveRow {
  key: string;
  label: string;
  machine?: string;
  // instance is the row's agent, the one with the most this week.
  instance?: HubInstance;
  day: Figures;
  week: Figures;
}

// liveRows splits live by by, keyed as the history's series are. Models
// have no figures of these periods, and providers only the agents' own.
function liveRows(live: LiveUsage, by: UsageSplit): Map<string, LiveRow> {
  const rows = new Map<string, LiveRow>();
  const count = (key: string, scope: {day: Figures; week: Figures; instance?: HubInstance}, label: string, machine?: string) => {
    let row = rows.get(key);
    if (!row) {
      row = {key, label, machine, day: noFigures(), week: noFigures()};
      rows.set(key, row);
    }
    if (scope.instance && by === "agent") row.instance ??= scope.instance;
    add(row.day, scope.day);
    add(row.week, scope.week);
  };
  for (const scope of [...live.scopes].sort((a, b) => b.week.usd - a.week.usd)) {
    switch (by) {
      case "agent":
        if (scope.instance) {
          const name = displayName(scope.instance);
          count(`${scope.machine}/${name}`, scope, name, scope.machine);
        } else if (scope.outside) {
          // Named by the history, which has every such scope.
          count(scope.outside.key, scope, scope.outside.key.slice(scope.outside.key.lastIndexOf("/") + 1), scope.machine);
        }
        break;
      case "machine":
        count(scope.machine, scope, scope.machine);
        break;
      case "group": {
        const group = scope.instance ? groupOf(scope.instance) : "";
        count(group, scope, group);
        break;
      }
      case "provider":
        for (const each of (scope.instance && currentSpend(scope.instance)?.providers) ?? []) {
          count(each.provider, {day: {usd: each.day_usd, tokens: each.day_tokens}, week: {usd: each.week_usd, tokens: each.week_tokens}}, each.provider);
        }
        break;
      case "model":
        break;
    }
  }
  return rows;
}

// UsageRow is a row of the card's table; a period it has no figure of is
// undefined (an agent that isn't connected, a model).
export interface UsageRow {
  key: string;
  name: string;
  machine?: string;
  instance?: HubInstance;
  // whole marks a machine whose every session counts.
  whole?: boolean;
  // color is the row's in the bars; none for what they have in Other.
  color?: number;
  day?: Figures;
  week?: Figures;
  range?: Figures;
}

const used = (figures: Figures | undefined) => !!figures && (figures.usd > 0 || figures.tokens.total > 0);

// usageRows are the rows of by: the history's series in the hub's order,
// with their color in stack's bars, then what only the last 7 days have.
export function usageRows(live: LiveUsage, history: UsageHistory | undefined, stack: Stack | undefined, by: UsageSplit, providerNames?: ReadonlyMap<string, string>): UsageRow[] {
  const now = liveRows(live, by);
  const colors = new Map(stack?.series.map((series) => [series.key, series.color]));
  const whole = (key: string) => by === "machine" && live.whole.has(key);
  const rows: UsageRow[] = [];
  for (const series of history?.series ?? []) {
    const row = now.get(series.key);
    now.delete(series.key);
    if (!used(series) && !used(row?.week)) continue;
    rows.push({
      key: series.key,
      name: seriesName(by, series, providerNames),
      machine: series.machine || undefined,
      instance: row?.instance,
      whole: whole(series.key),
      color: colors.get(series.key),
      day: row?.day,
      week: row?.week,
      range: {usd: series.usd, tokens: series.tokens},
    });
  }
  const left = [...now.values()].filter((row) => used(row.week)).sort((a, b) => b.week.usd - a.week.usd || b.week.tokens.total - a.week.tokens.total);
  for (const row of left) {
    rows.push({key: row.key, name: seriesName(by, row, providerNames), machine: row.machine || undefined, instance: row.instance, whole: whole(row.key), day: row.day, week: row.week});
  }
  return rows;
}

// SHOWN_ROWS is how many rows show before the rest folds, where no bars
// color them.
export const SHOWN_ROWS = 7;

// foldRows splits the rows into those shown and the rest, which the bars
// have in Other: one left over shows as it is.
export function foldRows(rows: UsageRow[]): {shown: UsageRow[]; rest: UsageRow[]; other?: UsageRow} {
  const colored = rows.filter((row) => row.color !== undefined);
  const shown = colored.length > 0 ? colored : rows.slice(0, SHOWN_ROWS);
  const rest = rows.filter((row) => !shown.includes(row));
  if (rest.length < 2) return {shown: [...shown, ...rest], rest: []};
  return {
    shown,
    rest,
    other: {
      key: "\u0000rest",
      name: `Other ${rest.length}`,
      day: sumFigures(rest.map((row) => row.day)),
      week: sumFigures(rest.map((row) => row.week)),
      range: sumFigures(rest.map((row) => row.range)),
    },
  };
}
