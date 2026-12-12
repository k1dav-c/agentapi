import {describe, expect, test} from "bun:test";
import {alertForHubTransition, alertForTransition, faviconDataUrl, missedFinish} from "./background-alerts";

describe("alertForTransition", () => {
  test("starting to wait for the user", () => {
    expect(alertForTransition("working", "needs-you")).toBe("needs-you");
    expect(alertForTransition("ready", "needs-you")).toBe("needs-you");
  });
  test("still waiting is not a new alert", () => {
    expect(alertForTransition("needs-you", "needs-you")).toBeNull();
  });
  test("finishing work", () => {
    expect(alertForTransition("working", "ready")).toBe("finished");
  });
  test("answering a prompt or reconnecting is not 'finished'", () => {
    expect(alertForTransition("needs-you", "ready")).toBeNull();
    expect(alertForTransition("reconnecting", "ready")).toBeNull();
    expect(alertForTransition("connecting", "ready")).toBeNull();
  });
});

describe("alertForHubTransition", () => {
  test("needs you, as the hub's stream says", () => {
    expect(alertForHubTransition("working", "needs-you")).toBe("needs-you");
    expect(alertForHubTransition("needs-you", "needs-you")).toBeNull();
    expect(alertForHubTransition("working", "muted")).toBeNull();
  });
  test("a finished turn, even one too short to show working", () => {
    expect(alertForHubTransition("working", "unread")).toBe("finished");
    expect(alertForHubTransition("idle", "unread")).toBe("finished");
    expect(alertForHubTransition("working", "idle")).toBe("finished");
    expect(alertForHubTransition("unread", "idle")).toBeNull();
  });
  test("the first state the chat hears of is no change", () => {
    expect(alertForHubTransition(undefined, "unread")).toBeNull();
    expect(alertForHubTransition("connecting", "idle")).toBeNull();
  });
});

describe("missedFinish", () => {
  const point = (turn: number, status = "stable", pendingRequests = 0) => ({turn, status, pendingRequests});
  test("a whole turn between two reads", () => {
    expect(missedFinish(point(3), point(4))).toBe(true);
    expect(missedFinish(point(3), point(5))).toBe(true);
  });
  test("not when the reads saw it, it still runs, it waits for you, or the server restarted", () => {
    expect(missedFinish(null, point(4))).toBe(false);
    expect(missedFinish(point(3, "running"), point(4))).toBe(false);
    expect(missedFinish(point(3), point(4, "running"))).toBe(false);
    expect(missedFinish(point(3), point(4, "stable", 1))).toBe(false);
    expect(missedFinish(point(9), point(1))).toBe(false);
    expect(missedFinish(point(3), point(3))).toBe(false);
  });
});

describe("faviconDataUrl", () => {
  test("adds a state dot only when there is a badge", () => {
    expect(decodeURIComponent(faviconDataUrl(null, "custom"))).not.toContain("<circle");
    expect(decodeURIComponent(faviconDataUrl("needs-you", "custom"))).toContain('fill="#c27c0e"');
  });

  test("draws the agent's mark", () => {
    const claude = decodeURIComponent(faviconDataUrl(null, "claude"));
    expect(claude).toContain('fill="#d97757"');
    expect(claude).toContain('d="m4.7144 15.9555'); // the Claude logo, not a square
    expect(claude).not.toMatch(/<rect[^>]*#d97757/);
    const pi = decodeURIComponent(faviconDataUrl("working", "pi"));
    for (const color of ["#F09082", "#4D9ABF", "#F1BE58"]) expect(pi).toContain(`fill="${color}"`);
    expect(pi).toContain('viewBox="0 0 469.43 469.43"');
    const codex = decodeURIComponent(faviconDataUrl(null, "codex"));
    expect(codex).toContain('viewBox="0 0 24 24"');
    expect(codex).toContain('fill="#e8eaf0"');
  });
});
