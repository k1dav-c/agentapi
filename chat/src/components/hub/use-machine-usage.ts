"use client";

// useMachineUsage reads what the machines' launchers report of their usage
// (GET /api/usage/machines) now, every minute, and when the page comes
// back into view; undefined until the first answer, or on a hub without
// it.

import {useCallback, useEffect, useState} from "react";
import {fetchMachineUsage, type MachineUsage} from "@/lib/hub-machine-usage";

const REFRESH_MS = 60_000;

export function useMachineUsage(root: string): MachineUsage[] | undefined {
  const [machines, setMachines] = useState<MachineUsage[]>();
  const load = useCallback(async () => {
    try {
      setMachines(await fetchMachineUsage(root));
    } catch {
      // A hub before the launchers' reports, or one that failed: the
      // cards count the agents alone.
    }
  }, [root]);
  useEffect(() => {
    void load();
    const timer = setInterval(() => void load(), REFRESH_MS);
    const onVisible = () => {
      if (document.visibilityState === "visible") void load();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [load]);
  return machines;
}
