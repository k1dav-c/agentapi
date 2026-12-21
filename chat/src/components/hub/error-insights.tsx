"use client";

// The hub page's error toasts for the insights, in one place: each error
// toast the page shows is an error.shown, with the code its call noted
// (noteToastError), or "other".

import {useEffect, useRef} from "react";
import {useSonner} from "sonner";
import {toastErrorCode} from "@/lib/hub-insights";
import {trackError} from "@/lib/insights";

// ErrorToastInsights renders nothing; it watches the toasts. A component
// of its own, so a toast doesn't render the page again.
export function ErrorToastInsights() {
  const {toasts} = useSonner();
  // The toasts recorded, by ID, while they show.
  const seen = useRef(new Set<string | number>());
  useEffect(() => {
    const shown = new Set<string | number>();
    for (const toast of toasts) {
      shown.add(toast.id);
      if (toast.type !== "error" || seen.current.has(toast.id)) continue;
      trackError(toastErrorCode(toast.id), "toast");
    }
    for (const toast of toasts) if (toast.type === "error") seen.current.add(toast.id);
    // Forget those that went.
    for (const id of seen.current) if (!shown.has(id)) seen.current.delete(id);
  }, [toasts]);
  return null;
}
