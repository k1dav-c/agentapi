"use client";

import {useEffect, useSyncExternalStore} from "react";
import {providersStore} from "@/lib/hub-providers-store";

// useHubProviders is the hub's model providers as the settings' Providers
// section and the Usage page's Spend & tokens card share them: read when wanted
// (again each time a view that wants them shows), the last list showing
// meanwhile.
export function useHubProviders(root: string, wanted = true) {
  const store = providersStore(root);
  const loaded = useSyncExternalStore(store.subscribe, store.get, store.get);
  useEffect(() => {
    if (wanted) store.read();
  }, [store, wanted]);
  return {loaded, set: store.set};
}
