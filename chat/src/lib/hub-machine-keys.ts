// The machines that report to the hub, as Hub settings → Machines shows
// them (GET /api/machines): those with a key, and the revoked ones.

import type {HubWire} from "./hub";
import {hubCall} from "./hub-api";
import type {Fetcher} from "./http";

export type MachineStatus = HubWire["MachineStatus"];
export type MachinesBody = HubWire["MachinesBody"];

// fetchMachines reads the machines.
export async function fetchMachines(root: string, fetcher?: Fetcher): Promise<MachinesBody> {
  const response = await hubCall(root, fetcher)("/api/machines", {cache: "no-store"});
  const body = (await response.json()) as Partial<MachinesBody>;
  return {machines: Array.isArray(body.machines) ? body.machines : []};
}

// revokeMachine has the hub refuse a machine from now on.
export async function revokeMachine(root: string, name: string, fetcher?: Fetcher): Promise<void> {
  await hubCall(root, fetcher)(`/api/machines/${encodeURIComponent(name)}/revoke`, {method: "POST"});
}

// machineStateLabel is how the list names a machine's state.
export function machineStateLabel(state: MachineStatus["state"]): string {
  switch (state) {
    case "own_key":
      return "Own key";
    case "revoked":
      return "Revoked";
  }
}
