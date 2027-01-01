"use client";

// useMachineUsage reads what the machines' reporters report of their usage
// (GET /api/usage/machines) now and after each of the hub's usage events
// (useLiveRefresh); undefined until the first answer, or on a hub without
// it.

import {useCallback, useState} from "react";
import {fetchMachineUsage, type MachineUsage} from "@/lib/hub-machine-usage";
import {useLiveRefresh} from "./live";

export function useMachineUsage(root: string): MachineUsage[] | undefined {
  const [machines, setMachines] = useState<MachineUsage[]>();
  const load = useCallback(() => {
    fetchMachineUsage(root).then(setMachines, () => {
      // A hub before the reporters' reports, or one that failed: the
      // cards count the agents alone.
    });
  }, [root]);
  useLiveRefresh("usage", load);
  return machines;
}
