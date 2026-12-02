"use client";

import {useCallback, useEffect, useState} from "react";
import {toast} from "sonner";
import {getErrorMessage} from "./error-utils";

export interface RunOptions {
  // failed is the title of the toast that says why the action failed, for
  // a view that shows no error of its own; error stays empty then.
  failed?: string;
}

// useAction runs one action of a card's or a dialog's at a time: busy
// while it runs, and the message of the last one that failed until another
// starts. A new subject (another stop, another failure) starts without the
// last one's error; reset clears it too, e.g. when a dialog opens again.
export function useAction(subject?: unknown) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => setError(""), [subject]);
  const reset = useCallback(() => setError(""), []);
  // run resolves to whether the action went through; it doesn't throw.
  const run = async (action: () => Promise<void>, options: RunOptions = {}): Promise<boolean> => {
    if (busy) return false;
    setBusy(true);
    setError("");
    try {
      await action();
      return true;
    } catch (failure) {
      if (options.failed) toast.error(options.failed, {description: getErrorMessage(failure)});
      else setError(getErrorMessage(failure));
      return false;
    } finally {
      setBusy(false);
    }
  };
  return {busy, error, run, reset};
}
