"use client";

// A hub dialog's funnel (lib/insights-dialog.ts) for a dialog that stays
// open after a failure, so the user can try again: done when it does what
// it is for; closed after a failure with no success since, an error with
// the last failure's code; closed otherwise, cancelled.

import {useCallback, useEffect, useRef} from "react";
import {useDialogFunnel, type InsightsDialog} from "@/lib/insights-dialog";

export function useHubFunnel(dialog: InsightsDialog, open: boolean) {
  const funnel = useDialogFunnel(dialog, open);
  // The last failure since the dialog opened, or since it last went
  // through.
  const failure = useRef<{error: unknown} | undefined>(undefined);
  useEffect(() => {
    if (open) failure.current = undefined;
  }, [open]);
  const {done, failed} = funnel;
  return {
    done: useCallback(() => {
      failure.current = undefined;
      done();
    }, [done]),
    // failed notes a failure; the dialog stays open.
    failed: useCallback((error: unknown) => {
      failure.current = {error};
    }, []),
    // closing ends the opening as an error when its last try failed; the
    // funnel's own end (cancel) follows otherwise.
    closing: useCallback(() => {
      if (failure.current) failed(failure.current.error);
      failure.current = undefined;
    }, [failed]),
  };
}
