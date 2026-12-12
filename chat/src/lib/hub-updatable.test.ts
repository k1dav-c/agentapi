import {describe, expect, test} from "bun:test";
import {hubInstance} from "./hub-fixtures";
import type {Fetcher} from "./http";
import {cantReason, count, machines, proxiedURL, sendUpdate, sentences, sortByAction, type UpdatableAction} from "./hub-updatable";

describe("the hub's updates, in one model", () => {
  test("proxied URLs, counts and sentences", () => {
    expect(proxiedURL("/hub", "m:3284", "/agent/update")).toBe("/hub/i/m%3A3284/agent/update");
    expect(count(1, "needs", "need")).toBe("1 needs");
    expect(count(2, "needs", "need")).toBe("2 need");
    expect(sentences([false, "One", "two"])).toBe("One. two.");
    expect(sentences([false])).toBe("");
  });

  test("sorts instances by their action, and names their machines once", () => {
    const a = hubInstance("a", {hostname: "beta"});
    const b = hubInstance("b", {hostname: "alpha"});
    const c = hubInstance("c", {hostname: "beta"});
    const actions: Record<string, UpdatableAction<string> | undefined> = {a: {kind: "update"}, b: {kind: "off"}, c: {kind: "off"}};
    const sorted = sortByAction([a, b, c], (instance) => actions[instance.id], (action) => (action?.kind === "off" ? "off" : action ? "targets" : undefined), {targets: [], off: []});
    expect(sorted.targets).toEqual([a]);
    expect(sorted.off).toEqual([b, c]);
    expect(machines(sorted.off)).toEqual(["alpha", "beta"]);
    expect(cantReason(sorted.off, (n) => `${n} off`)).toEqual({text: "2 off", hosts: ["alpha", "beta"]});
    expect(cantReason(sorted.off, (n) => `${n} old`, false)).toEqual({text: "2 old", hosts: []});
    expect(cantReason([], (n) => `${n} off`)).toBe(false);
  });

  test("an answer is read; a refusal is worded by the updatable", async () => {
    const answer = (status: number, body: unknown): Fetcher => async () => new Response(JSON.stringify(body), {status, headers: {"Content-Type": "application/json"}});
    expect(await sendUpdate(answer(200, {state: "waiting"}), "/u", {}, (body) => ({state: (body as {state: string}).state}))).toEqual({ok: true, state: "waiting"});
    const refused = await sendUpdate(answer(403, {detail: "off"}), "/u", {}, () => ({}), (status) => `refused ${status}`);
    expect(refused).toEqual({ok: false, status: 403, error: "refused 403"});
    const unanswered = await sendUpdate(async () => Promise.reject(new TypeError("down")), "/u", {}, () => ({}));
    expect(unanswered).toMatchObject({ok: false, status: 0});
  });
});
