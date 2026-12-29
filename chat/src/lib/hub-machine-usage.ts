// What each machine's launcher reports of its usage (GET
// /api/usage/machines): every spend scope of the machine with spend in the
// last 7 days, sessions run outside Tendyard included. The Usage page's
// Spend and Tokens cards add the scopes no counted agent reports to the
// machine's By machine row, so each scope still counts once.

import type {HubWire} from "./hub";

export type MachineUsage = HubWire["MachineUsage"];
export type MachineUsageScope = HubWire["MachineUsageScope"];

// fetchMachineUsage reads the launchers' reports.
export async function fetchMachineUsage(root: string, fetcher: typeof fetch = fetch): Promise<MachineUsage[]> {
  const response = await fetcher(`${root}/api/usage/machines`, {credentials: "same-origin", cache: "no-store"});
  if (!response.ok) throw new Error(`The hub answered ${response.status}.`);
  const body = (await response.json()) as Partial<HubWire["MachineUsageBody"]>;
  return Array.isArray(body.machines) ? body.machines : [];
}

// A machine's figures that no counted agent reports.
export interface MachineExtra {
  day: number;
  week: number;
}

// extraByMachine adds up, by machine, what the launchers report of the
// scopes that aren't among counted (the scopes the cards count already
// from the agents' own figures): figure picks the day and week of one.
// A machine whose launcher reports is in it even with nothing to add: its
// row is the whole machine's.
export function extraByMachine(
  reports: readonly MachineUsage[] | undefined,
  counted: ReadonlySet<string>,
  figure: (scope: MachineUsageScope) => MachineExtra,
): Map<string, MachineExtra> {
  const extra = new Map<string, MachineExtra>();
  for (const report of reports ?? []) {
    const sum = {day: 0, week: 0};
    for (const scope of report.scopes) {
      if (counted.has(scope.scope)) continue;
      const f = figure(scope);
      sum.day += f.day;
      sum.week += f.week;
    }
    extra.set(report.machine, sum);
  }
  return extra;
}
