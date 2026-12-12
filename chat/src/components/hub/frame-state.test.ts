import {afterEach, describe, expect, test} from "bun:test";
import {inHubFrame, onFrameState, resetFrameState, setFrameState} from "./frame-state";

afterEach(() => resetFrameState());

describe("frame state", () => {
  test("outside the hub there is none; the hub's first message puts the chat in its frame", () => {
    expect(inHubFrame()).toBe(false);
    setFrameState("idle");
    expect(inHubFrame()).toBe(true);
  });

  test("each change is told once, with the state before it", () => {
    const changes: string[] = [];
    const stop = onFrameState((before, now) => changes.push(`${before ?? "none"}→${now}`));
    setFrameState("idle");
    setFrameState("working");
    setFrameState("working");
    setFrameState("unread");
    stop();
    setFrameState("idle");
    expect(changes).toEqual(["none→idle", "idle→working", "working→unread"]);
  });
});
