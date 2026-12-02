import {describe, expect, test} from "bun:test";
import type {ProviderSnapshot} from "./hub-providers";
import {createProvidersStore} from "./hub-providers-store";

const snapshot = (revision: string, ...ids: string[]) => ({revision, providers: ids.map((id) => ({id, base_url: `https://${id}.example/v1`, has_key: false}))}) as unknown as ProviderSnapshot;

// An API whose reads wait in line until answered.
function fakeAPI() {
  const reads: {resolve: (value: ProviderSnapshot) => void; reject: (error: unknown) => void}[] = [];
  const api = {getProviders: () => new Promise<ProviderSnapshot>((resolve, reject) => void reads.push({resolve, reject}))};
  return {api, reads};
}

const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

describe("the hub's providers, shared", () => {
  test("a read keeps the list read before until it answers", async () => {
    const {api, reads} = fakeAPI();
    const store = createProvidersStore(api);
    const stop = store.subscribe(() => {});
    expect(store.get()).toBeNull();
    store.read();
    expect(store.get()).toEqual({state: "loading", data: undefined});
    reads[0].resolve(snapshot("1", "alpha"));
    await tick();
    expect(store.get()).toEqual({state: "ready", data: snapshot("1", "alpha")});
    store.read();
    expect(store.get()).toEqual({state: "loading", data: snapshot("1", "alpha")});
    reads[1].reject(new Error("The hub didn't answer."));
    await tick();
    expect(store.get()).toMatchObject({state: "error", data: snapshot("1", "alpha")});
    stop();
  });

  test("a save's answer wins over a read under way, and a later read over an earlier one", async () => {
    const {api, reads} = fakeAPI();
    const store = createProvidersStore(api);
    const stop = store.subscribe(() => {});
    store.read();
    store.set(snapshot("2", "saved"));
    reads[0].resolve(snapshot("1", "old"));
    await tick();
    expect(store.get()?.data).toEqual(snapshot("2", "saved"));
    store.read();
    store.read();
    reads[2].resolve(snapshot("4", "newer"));
    reads[1].resolve(snapshot("3", "older"));
    await tick();
    expect(store.get()?.data).toEqual(snapshot("4", "newer"));
    stop();
  });

  test("the list goes with the last view that showed it", async () => {
    const {api, reads} = fakeAPI();
    const store = createProvidersStore(api);
    const settings = store.subscribe(() => {});
    const overview = store.subscribe(() => {});
    store.read();
    reads[0].resolve(snapshot("1", "alpha"));
    await tick();
    settings();
    expect(store.get()?.data).toEqual(snapshot("1", "alpha"));
    store.read();
    overview();
    expect(store.get()).toBeNull();
    reads[1].resolve(snapshot("2", "late"));
    await tick();
    expect(store.get()).toBeNull();
  });
});
