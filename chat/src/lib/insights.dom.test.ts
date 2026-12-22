import {afterEach, describe, expect, test} from "bun:test";
import {withDOM} from "@/test/dom";
import {clientHint, errorCode, flushEveryMs, maxEventsPerPost, setTracker, statusOf, track, Tracker, type InsightsEvent} from "./insights";

withDOM();

afterEach(() => setTracker(undefined));

// A transport that records what it was given; post answers enabled.
function recorder(enabled = true) {
  const log = {posts: [] as InsightsEvent[][], beacons: [] as InsightsEvent[][], fail: 0 as number};
  return {
    log,
    transport: {
      post: async (events: InsightsEvent[]) => {
        if (log.fail) throw Object.assign(new Error("refused"), {status: log.fail});
        log.posts.push(events);
        return {enabled};
      },
      beacon: (events: InsightsEvent[]) => {
        log.beacons.push(events);
        return true;
      },
    },
  };
}

describe("Tracker", () => {
  test("batches events and sends them on flush, with the page's device and frame", async () => {
    const {log, transport} = recorder();
    const tracker = new Tracker("chat", transport, () => ({device: "phone", framed: true}));
    tracker.track("composer.send", {variant: "queued", result: "done"});
    tracker.track("file.open", {variant: "markdown"});
    expect(log.posts).toHaveLength(0);
    await tracker.flush();
    expect(log.posts).toEqual([
      [
        {name: "composer.send", variant: "queued", result: "done", device: "phone", framed: true},
        {name: "file.open", variant: "markdown", device: "phone", framed: true},
      ],
    ]);
    expect(tracker.pending).toBe(0);
  });

  test("the hub's page says no frame", async () => {
    const {log, transport} = recorder();
    const tracker = new Tracker("hub", transport, () => ({device: "desktop", framed: false}));
    tracker.track("hub.pin", {variant: "pin"});
    await tracker.flush();
    expect(log.posts[0]).toEqual([{name: "hub.pin", variant: "pin", device: "desktop"}]);
  });

  test("sends at most a POST's worth at once", async () => {
    const {log, transport} = recorder();
    const tracker = new Tracker("chat", transport, () => ({}));
    for (let i = 0; i < maxEventsPerPost + 5; i++) tracker.track("copy.markdown");
    await tracker.flush();
    expect(log.posts[0]).toHaveLength(maxEventsPerPost);
    expect(tracker.pending).toBe(5);
  });

  test("keeps the events the server didn't answer, drops a refused batch", async () => {
    const {log, transport} = recorder();
    const tracker = new Tracker("chat", transport, () => ({}));
    tracker.track("terminal.open");
    log.fail = 502;
    await tracker.flush();
    expect(tracker.pending).toBe(1);
    log.fail = 400;
    await tracker.flush();
    expect(tracker.pending).toBe(0);
  });

  test("a server without insights (404, 405, 403, 410) turns it off", async () => {
    for (const status of [403, 404, 405, 410]) {
      const {log, transport} = recorder();
      const tracker = new Tracker("chat", transport, () => ({}));
      tracker.track("terminal.open");
      log.fail = status;
      await tracker.flush();
      expect(tracker.isEnabled).toBe(false);
      expect(tracker.pending).toBe(0);
    }
  });

  test("a server that keeps no insights turns it off", async () => {
    const {log, transport} = recorder(false);
    const tracker = new Tracker("chat", transport, () => ({}));
    tracker.track("terminal.open");
    await tracker.flush();
    expect(tracker.isEnabled).toBe(false);
    tracker.track("terminal.open");
    expect(tracker.pending).toBe(0);
    await tracker.flush();
    expect(log.posts).toHaveLength(1);
  });

  test("pagehide hands the queue to sendBeacon", () => {
    const {log, transport} = recorder();
    const tracker = new Tracker("chat", transport, () => ({}));
    const stop = tracker.start();
    try {
      tracker.track("changes.open");
      window.dispatchEvent(new Event("pagehide"));
      expect(log.beacons).toEqual([[{name: "changes.open"}]]);
      expect(tracker.pending).toBe(0);
    } finally {
      stop();
    }
  });

  test("flushes on a timer", async () => {
    const {log, transport} = recorder();
    const tracker = new Tracker("chat", transport, () => ({}));
    const intervals: number[] = [];
    const original = globalThis.setInterval;
    let tick: (() => void) | undefined;
    globalThis.setInterval = ((fn: () => void, ms: number) => {
      intervals.push(ms);
      tick = fn;
      return 1 as unknown as ReturnType<typeof setInterval>;
    }) as typeof setInterval;
    try {
      const stop = tracker.start();
      tracker.track("usage.open");
      tick?.();
      await Promise.resolve();
      await Promise.resolve();
      expect(intervals).toEqual([flushEveryMs]);
      expect(log.posts).toHaveLength(1);
      stop();
    } finally {
      globalThis.setInterval = original;
    }
  });
});

describe("track", () => {
  test("does nothing without a tracker, and records with one", async () => {
    track("copy.markdown");
    const {log, transport} = recorder();
    const tracker = new Tracker("chat", transport, () => ({}));
    setTracker(tracker);
    track("sessions.resume", {variant: "fork", result: "done"});
    await tracker.flush();
    expect(log.posts).toEqual([[{name: "sessions.resume", variant: "fork", result: "done"}]]);
  });
});

test("errorCode maps a status to a code", () => {
  expect(errorCode(0)).toBe("network");
  expect(errorCode(401)).toBe("not_signed_in");
  expect(errorCode(409)).toBe("conflict");
  expect(errorCode(404)).toBe("refused");
  expect(errorCode(503)).toBe("server");
  // A fetch that got no answer throws a TypeError: unanswered.
  expect(errorCode(statusOf(new TypeError("Failed to fetch")))).toBe("network");
  expect(errorCode(statusOf({status: 413}))).toBe("too_large");
  expect(statusOf(new Error("other"))).toBeUndefined();
});

test("clientHint names the device and the frame", () => {
  expect(clientHint()).toMatch(/^(phone|desktop),(framed|standalone)$/);
});
