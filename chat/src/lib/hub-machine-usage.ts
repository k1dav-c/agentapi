// What each machine's reporter reports of its usage (GET
// /api/usage/machines): every spend scope of the machine with spend in the
// last 7 days, sessions run outside Tendyard included. The Usage page's
// Spend & tokens card adds the scopes no counted agent reports
// (hub-usage-rows), so each scope still counts once.

import type {HubWire} from "./hub";
import {hubCall} from "./hub-api";
import type {Fetcher} from "./http";

export type MachineUsage = HubWire["MachineUsage"];
export type MachineUsageScope = HubWire["MachineUsageScope"];

// fetchMachineUsage reads the reporters' reports.
export async function fetchMachineUsage(root: string, fetcher?: Fetcher): Promise<MachineUsage[]> {
  const response = await hubCall(root, fetcher)("/api/usage/machines", {cache: "no-store"});
  const body = (await response.json()) as Partial<HubWire["MachineUsageBody"]>;
  return Array.isArray(body.machines) ? body.machines : [];
}
