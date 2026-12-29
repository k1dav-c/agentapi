// The machines that report to the hub, as Hub settings → Machines shows
// them (GET /api/machines): those with a key of their own, those that
// still sign with the hub's shared secret, and the revoked ones.

import type {HubWire} from "./hub";
import {hubCall} from "./hub-api";
import type {Fetcher} from "./http";

export type MachineStatus = HubWire["MachineStatus"];
export type MachinesBody = HubWire["MachinesBody"];

// fetchMachines reads the machines.
export async function fetchMachines(root: string, fetcher?: Fetcher): Promise<MachinesBody> {
  const response = await hubCall(root, fetcher)("/api/machines", {cache: "no-store"});
  const body = (await response.json()) as Partial<MachinesBody>;
  return {machines: Array.isArray(body.machines) ? body.machines : [], shared_secret: body.shared_secret ?? "none"};
}

// revokeMachine has the hub refuse a machine from now on.
export async function revokeMachine(root: string, name: string, fetcher?: Fetcher): Promise<void> {
  await hubCall(root, fetcher)(`/api/machines/${encodeURIComponent(name)}/revoke`, {method: "POST"});
}

// sharedSecretNote says what the hub does with its shared secret.
export function sharedSecretNote(body: MachinesBody): string {
  const using = body.machines.filter((m) => m.state === "shared_secret").length;
  switch (body.shared_secret) {
    case "accepted":
      return using === 0
        ? "The hub still accepts its shared secret, but no machine used it in the last day: start the hub with --refuse-shared-secret."
        : `The hub still accepts its shared secret: ${using === 1 ? "1 machine uses" : `${using} machines use`} it. Join each again with a join code.`;
    case "refused":
      return "The hub refuses its shared secret: only machines with a key of their own report to it.";
    case "none":
      return "The hub has no shared secret: machines join with a join code.";
  }
}

// machineStateLabel is how the list names a machine's state.
export function machineStateLabel(state: MachineStatus["state"]): string {
  switch (state) {
    case "own_key":
      return "Own key";
    case "shared_secret":
      return "Shared secret";
    case "revoked":
      return "Revoked";
  }
}
