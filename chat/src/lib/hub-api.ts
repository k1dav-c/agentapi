// The hub's API for the changes its page makes: signing in, an instance
// added by its URL, its pin, group and mute, forgetting one or the stopped
// ones, the order of the pinned ones, the favorites, and the model
// providers. Each change but the providers' comes back on the event stream
// (/api/events), like any other; a call throws
// ApiError when the hub refuses it or doesn't answer.

import type {HubWire} from "./hub";
import {parseFavorites, type Favorite, type FavoriteDraft} from "./hub-favorites";
import {
  parsePrice,
  parseProviders,
  type OpenRouterModel,
  type PriceStatus,
  type ProviderChange,
  type ProviderRevision,
  type ProviderSnapshot,
} from "./hub-providers";
import {ApiError, call as httpCall, jsonInit as json, type Fetcher} from "./http";

// InstanceChange is what PATCH /api/instances/{id} sets; the rest is left
// as it is.
export type InstanceChange = HubWire["InstanceChange"];

// hubCall calls the hub's API at path, and returns its answer, or throws
// ApiError with what the hub said (refusal in http.ts).
export function hubCall(root: string, fetcher: Fetcher = (url, init) => fetch(url, init)) {
  return (path: string, init: RequestInit = {}): Promise<Response> =>
    httpCall(fetcher, `${root}${path}`, {credentials: "same-origin", ...init}, {
      unanswered: "The hub didn't answer.",
      refused: (status) => `The hub answered ${status}.`,
    });
}

export function createHubAPI(root: string, fetcher: Fetcher = (url, init) => fetch(url, init)) {
  const call = hubCall(root, fetcher);
  const instance = (id: string) => `/api/instances/${encodeURIComponent(id)}`;
  const done = async (answer: Promise<unknown>): Promise<void> => {
    await answer;
  };
  return {
    // Trades the hub's token for its session cookie (POST /api/session),
    // which the other calls need; this one doesn't.
    signIn: (token: string) => done(call("/api/session", json("POST", {token} satisfies HubWire["SignInBody"]))),
    // Ends this browser's session (DELETE /api/session); with its push
    // endpoint, the hub stops pushing to it too.
    signOut: (endpoint?: string) => done(call("/api/session", endpoint ? json("DELETE", {endpoint} satisfies HubWire["SignOutBody"]) : {method: "DELETE"})),
    // Signs every browser out (POST /api/session/revoke-all), this one too,
    // and returns how many push devices stopped with their sessions; the
    // hub token still signs in.
    revokeSessions: async (): Promise<number> => {
      const response = await call("/api/session/revoke-all", {method: "POST"});
      const body = (await response.json().catch(() => null)) as Partial<Record<keyof HubWire["RevokeSessionsBody"], unknown>> | null;
      return typeof body?.ended_devices === "number" ? body.ended_devices : 0;
    },
    // Adds an AgentAPI by its URL (POST /api/instances), and returns its ID.
    addInstance: async (body: HubWire["AddInstanceBody"]): Promise<string> => {
      const response = await call("/api/instances", json("POST", body));
      const added = (await response.json().catch(() => null)) as Partial<Record<keyof HubWire["Instance"], unknown>> | null;
      if (typeof added?.id !== "string" || !added.id) throw new ApiError("The hub's answer doesn't say which instance it added.", response.status);
      return added.id;
    },
    // Pins, groups or mutes an instance (PATCH /api/instances/{id}).
    changeInstance: (id: string, change: InstanceChange) => done(call(instance(id), json("PATCH", change))),
    // Forgets an instance the hub doesn't follow now.
    forgetInstance: (id: string) => done(call(instance(id), {method: "DELETE"})),
    // Forgets those of ids that are stopped (POST /api/instances/forget),
    // at once, and returns those the hub forgot: one that started again
    // since stays.
    forgetStopped: async (ids: string[]): Promise<string[]> => {
      const response = await call("/api/instances/forget", json("POST", {ids} satisfies HubWire["ForgetBody"]));
      const body = (await response?.json().catch(() => null)) as Partial<Record<keyof HubWire["ForgetBody"], unknown>> | null;
      if (!Array.isArray(body?.ids)) throw new ApiError("The hub's answer doesn't say which it forgot.", response?.status ?? 0);
      return body.ids.filter((id): id is string => typeof id === "string");
    },
    // The order of all the pinned instances (PUT /api/pins).
    setPins: (ids: string[]) => done(call("/api/pins", json("PUT", {ids} satisfies HubWire["PinsBody"]))),
    // Replaces the favorites (PUT /api/favorites), and returns them as the
    // hub keeps them: those sent without an ID have one.
    setFavorites: async (favorites: FavoriteDraft[]): Promise<Favorite[]> => {
      const response = await call("/api/favorites", json("PUT", {favorites}));
      const body = (await response?.json().catch(() => null)) as Partial<Record<keyof HubWire["FavoritesBody"], unknown>> | null;
      const kept = parseFavorites(body?.favorites);
      if (!kept) throw new ApiError("The hub's answer has no favorites.", response?.status ?? 0);
      return kept;
    },
    // The model providers and the revision of their list (GET
    // /api/providers), without their keys.
    getProviders: async (): Promise<ProviderSnapshot> => providersOf(await call("/api/providers")),
    // Replaces the model providers if revision is still current (PUT
    // /api/providers), and returns the list and its new revision.
    setProviders: async (revision: ProviderRevision, providers: ProviderChange[]): Promise<ProviderSnapshot> =>
      providersOf(await call("/api/providers", json("PUT", {revision, providers}))),
    // Asks a provider for its models from the hub (POST
    // /api/providers/check): without api_key, with the key the provider
    // with the ID has. A provider that doesn't answer throws its reason.
    checkProvider: async (check: HubWire["ProviderCheck"]): Promise<ProviderCheckResult> => {
      const response = await call("/api/providers/check", json("POST", check));
      const body = (await response.json().catch(() => null)) as Partial<ProviderCheckResult> | null;
      if (!Array.isArray(body?.models)) throw new ApiError("The hub's answer has no models.", response.status);
      return {models: body.models.filter((m) => typeof m?.id === "string"), latency_ms: Number(body.latency_ms) || 0};
    },
    // Has the hub get OpenRouter's prices again and the providers that list
    // their models list them (POST /api/providers/prices), and returns the
    // providers with their prices; OpenRouter failing is in prices.error.
    refreshPrices: async (): Promise<ProviderSnapshot> => providersOf(await call("/api/providers/prices", {method: "POST"})),
    // The OpenRouter models of the hub's copy whose ID or name has every
    // word of query (GET /api/providers/openrouter), at most 50.
    searchOpenRouter: async (query: string): Promise<OpenRouterModel[]> => {
      const response = await call(`/api/providers/openrouter?q=${encodeURIComponent(query)}`);
      const body = (await response.json().catch(() => null)) as {models?: unknown} | null;
      if (!Array.isArray(body?.models)) throw new ApiError("The hub's answer has no models.", response.status);
      return body.models.flatMap((entry: unknown): OpenRouterModel[] => {
        const {id, name, price} = (entry ?? {}) as {id?: unknown; name?: unknown; price?: unknown};
        const parsed = parsePrice(price);
        return typeof id === "string" && id && parsed ? [{id, name: typeof name === "string" && name ? name : id, price: parsed}] : [];
      });
    },
  };
}

export type ProviderCheckResult = HubWire["ProviderCheckResult"];

// providersOf reads the providers and their list revision, or throws. Keep
// the revision's JSON type so a hub's token remains opaque to this client.
async function providersOf(response: Response): Promise<ProviderSnapshot> {
  const body = (await response.json().catch(() => null)) as {providers?: unknown; revision?: unknown; prices?: unknown} | null;
  const providers = parseProviders(body?.providers);
  if (!providers) throw new ApiError("The hub's answer has no providers.", response.status);
  const revision = body?.revision;
  if ((typeof revision !== "string" && typeof revision !== "number") || (typeof revision === "number" && !Number.isFinite(revision))) {
    throw new ApiError("The hub's answer has no providers revision.", response.status);
  }
  const prices = parsePriceStatus(body?.prices);
  return prices ? {revision, providers, prices} : {revision, providers};
}

// parsePriceStatus reads where the hub's copy of OpenRouter's list stands;
// undefined from a hub before the prices.
function parsePriceStatus(data: unknown): PriceStatus | undefined {
  if (!data || typeof data !== "object") return undefined;
  const {enabled, fetched_at, models, error} = data as Partial<Record<keyof PriceStatus, unknown>>;
  if (typeof enabled !== "boolean") return undefined;
  const status: PriceStatus = {enabled, models: typeof models === "number" && Number.isFinite(models) ? models : 0};
  if (typeof fetched_at === "string" && fetched_at) status.fetched_at = fetched_at;
  if (typeof error === "string" && error) status.error = error;
  return status;
}
