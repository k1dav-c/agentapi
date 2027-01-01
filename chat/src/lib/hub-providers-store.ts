// The hub's model providers as the page knows them, read once for the
// settings' Providers section and the Usage page's Spend & tokens card alike.
// A read stands for all that came before it, and an answer that carries
// the list (a save, a price refresh) for every read under way: one that
// answers late is dropped. The list is kept while a view shows it, and
// forgotten when the last one goes.

import {createHubAPI} from "./hub-api";
import type {ProviderSnapshot} from "./hub-providers";
import type {Loaded} from "./use-loaded";

export type ProvidersAPI = Pick<ReturnType<typeof createHubAPI>, "getProviders">;

export interface ProvidersStore {
  // get is the list as last read; null before a read.
  get: () => Loaded<ProviderSnapshot> | null;
  subscribe: (listener: () => void) => () => void;
  // read reads the list again, keeping the one read before meanwhile.
  read: () => void;
  // set puts the list a change answered in place of what was read.
  set: (snapshot: ProviderSnapshot) => void;
}

export function createProvidersStore(api: ProvidersAPI): ProvidersStore {
  let state: Loaded<ProviderSnapshot> | null = null;
  const listeners = new Set<() => void>();
  const put = (next: Loaded<ProviderSnapshot> | null) => {
    state = next;
    for (const listener of listeners) listener();
  };
  // The latest read or set: an answer to any read before it is out of date.
  let latest = 0;
  return {
    get: () => state,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          latest++;
          state = null;
        }
      };
    },
    read: () => {
      const seq = ++latest;
      put({state: "loading", data: state?.data});
      api.getProviders().then(
        (data) => {
          if (seq === latest) put({state: "ready", data});
        },
        (error: unknown) => {
          if (seq === latest) put({state: "error", error, data: state?.data});
        },
      );
    },
    set: (data) => {
      latest++;
      put({state: "ready", data});
    },
  };
}

// The store of each hub the page talks to (one, at its root).
const stores = new Map<string, ProvidersStore>();

export function providersStore(root: string): ProvidersStore {
  let store = stores.get(root);
  if (!store) {
    store = createProvidersStore(createHubAPI(root));
    stores.set(root, store);
  }
  return store;
}
