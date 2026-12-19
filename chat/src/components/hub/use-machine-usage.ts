"use client";

// useMachineUsage reads what the machines' launchers report of their usage
// (GET /api/usage/machines) now and after each of the hub's usage events
// (useLiveRefresh); undefined until the first answer, or on a hub without
// it.

import {useCallback, useState} from "react";
import {fetchMachineUsage, type MachineUsage} from "@/lib/hub-machine-usage";
import {useLiveRefresh} from "./live";

// How often it reads them again from a hub before 6.2, which doesn't say
// when they change.
const REFRESH_MS = 60_000;

export function useMachineUsage(root: string): MachineUsage[] | undefined {
  const [machines, setMachines] = useState<MachineUsage[]>();
  const load = useCallback(() => {
    fetchMachineUsage(root).then(setMachines, () => {
      // A hub before the launchers' reports, or one that failed: the
      // cards count the agents alone.
    });
  }, [root]);
  useLiveRefresh("usage", load, REFRESH_MS);
  return machines;
}
