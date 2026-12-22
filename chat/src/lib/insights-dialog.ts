// A dialog's funnel for the insights: dialog.open when it opens, and one
// dialog.end per opening, done or error as the dialog says (done, failed)
// and cancel when it closes, or goes away, without either.

import {useCallback, useEffect, useRef} from "react";
import {errorCode, statusOf, track, type InsightsProps} from "./insights";

// InsightsDialog is a dialog whose funnel the insights card shows.
export type InsightsDialog = NonNullable<InsightsProps<"dialog.open">["variant"]>;

export interface DialogFunnel {
  // done ends the opening as done: the dialog did what it is for.
  done: () => void;
  // failed ends the opening as an error, with the error's code.
  failed: (error?: unknown) => void;
}

// useDialogFunnel records the funnel of dialog, open while open is true.
// Only the first end of an opening counts.
export function useDialogFunnel(dialog: InsightsDialog, open: boolean): DialogFunnel {
  // Whether an opening is under way that has no end yet.
  const pending = useRef(false);

  useEffect(() => {
    if (!open) return;
    pending.current = true;
    track("dialog.open", {variant: dialog});
    return () => {
      if (!pending.current) return;
      pending.current = false;
      track("dialog.end", {variant: dialog, result: "cancel"});
    };
  }, [dialog, open]);

  const done = useCallback(() => {
    if (!pending.current) return;
    pending.current = false;
    track("dialog.end", {variant: dialog, result: "done"});
  }, [dialog]);

  const failed = useCallback(
    (error?: unknown) => {
      if (!pending.current) return;
      pending.current = false;
      track("dialog.end", {variant: dialog, result: "error", error: errorCode(statusOf(error))});
    },
    [dialog],
  );

  return {done, failed};
}
