"use client";

import {useMemo, useState} from "react";
import {toast} from "sonner";
import {getErrorMessage} from "@/lib/error-utils";
import {createHubAPI} from "@/lib/hub-api";
import type {ProviderChange} from "@/lib/hub-providers";
import {ApiError} from "@/lib/http";
import {useAction} from "@/lib/use-action";
import {useHubProviders} from "./use-hub-providers";

// useProviders is the data side of the settings' Providers section: the
// hub's providers, read when it shows (the list read before showing
// meanwhile, while the Usage page keeps one), whole-list saves and the
// prices' refresh, whose answers are the list the page shows.
export function useProviders(root: string) {
  const api = useMemo(() => createHubAPI(root), [root]);
  const {loaded, set} = useHubProviders(root);
  const snapshot = loaded?.data;
  const loadError = !snapshot && loaded?.state === "error" ? getErrorMessage(loaded.error) : "";
  const [saving, setSaving] = useState(false);
  const {busy: refreshing, run: runRefresh} = useAction();

  // save sends the whole list at the revision last read. A conflict gets the
  // current list without touching the editor, whose draft may still be useful.
  const save = async (next: ProviderChange[]): Promise<boolean> => {
    if (!snapshot) return false;
    setSaving(true);
    try {
      set(await api.setProviders(snapshot.revision, next));
      return true;
    } catch (error) {
      if (error instanceof ApiError && error.status === 409) {
        toast.error("The providers changed elsewhere", {description: "Your draft is still open. Review the latest list before saving again."});
        try {
          set(await api.getProviders());
        } catch (refreshError) {
          toast.error("Couldn't read the latest providers", {description: getErrorMessage(refreshError)});
        }
      } else {
        toast.error("Couldn't save the providers", {description: getErrorMessage(error)});
      }
      return false;
    } finally {
      setSaving(false);
    }
  };

  // refreshPrices has the hub get OpenRouter's prices again; it answers the
  // providers, with why OpenRouter failed if it did.
  const refreshPrices = () =>
    runRefresh(
      async () => {
        const answer = await api.refreshPrices();
        set(answer);
        if (answer.prices?.error) toast.error("Couldn't get OpenRouter's prices", {description: `${answer.prices.error}. The hub keeps those it had.`});
      },
      {failed: "Couldn't refresh the prices"},
    );

  return {api, snapshot, loadError, saving, save, refreshing, refreshPrices};
}
