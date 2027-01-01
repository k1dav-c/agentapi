import {describe, expect, mock, test} from "bun:test";
import {loadPart, replaceStalePage, type PageHost} from "./load-part";

function host(over: Partial<PageHost> = {}) {
  const kept = new Map<string, string>();
  return {
    loaded: "6.11.0",
    serving: async () => "6.12.0",
    storage: () => ({getItem: (key: string) => kept.get(key) ?? null, setItem: (key: string, value: string) => void kept.set(key, value)}),
    typed: () => false,
    reload: mock(() => {}),
    offer: mock(() => {}),
    ...over,
  };
}

describe("replaceStalePage", () => {
  test("reloads a page of another build, once for each build", async () => {
    const page = host();
    expect(await replaceStalePage(page)).toBe(true);
    expect(page.reload).toHaveBeenCalledTimes(1);
    // It came back old: no loop.
    expect(await replaceStalePage(page)).toBe(false);
    expect(page.reload).toHaveBeenCalledTimes(1);
    expect(page.offer).toHaveBeenCalledTimes(1);
    expect(await replaceStalePage({...page, serving: async () => "6.13.0"})).toBe(true);
  });

  test("leaves the page when a reload wouldn't help", async () => {
    for (const over of [{serving: async () => "6.11.0"}, {serving: async () => ""}, {loaded: ""}, {serving: () => Promise.reject(new TypeError("offline"))}]) {
      const page = host(over);
      expect(await replaceStalePage(page)).toBe(false);
      expect(page.reload).not.toHaveBeenCalled();
      expect(page.offer).not.toHaveBeenCalled();
    }
  });

  test("offers the reload when it would lose something, or can't tell", async () => {
    const blocked = () => {
      throw new Error("storage is blocked");
    };
    for (const over of [{typed: () => true}, {storage: blocked}]) {
      const page = host(over);
      expect(await replaceStalePage(page)).toBe(false);
      expect(page.reload).not.toHaveBeenCalled();
      expect(page.offer).toHaveBeenCalledTimes(1);
    }
  });
});

describe("loadPart", () => {
  test("gives the part, or its error when the page isn't old", async () => {
    expect(await loadPart(async () => 1)).toBe(1);
    const error = new Error("Loading chunk 1 failed");
    expect(loadPart(() => Promise.reject(error), async () => false)).rejects.toBe(error);
  });

  test("keeps loading while the page reloads, and checks once for parts failing together", async () => {
    const replace = mock(async () => true);
    const fails = () => Promise.reject(new Error("gone"));
    const both = Promise.race([loadPart(fails, replace), loadPart(fails, replace)]);
    expect(await Promise.race([both.then(() => "settled", () => "settled"), new Promise((resolve) => setTimeout(() => resolve("loading"), 10))])).toBe("loading");
    expect(replace).toHaveBeenCalledTimes(1);
  });
});
