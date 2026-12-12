import {describe, expect, test} from "bun:test";
import {ChatActivity, FRAME_HIDDEN_GRACE_MS, PAGE_HIDDEN_GRACE_MS} from "./chat-activity";
import {FakeClock} from "@/test/fake-event-source";

function activity() {
  const clock = new FakeClock();
  let frameHidden = false;
  let documentHidden = false;
  const listeners = new Set<() => void>();
  const tracker = new ChatActivity({
    frameHidden: () => frameHidden,
    documentHidden: () => documentHidden,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    clock,
  });
  const changes: string[] = [];
  const stop = tracker.subscribe(() => changes.push(`${tracker.current.suspended ? "suspended" : "active"}${tracker.current.frameHidden ? " hidden" : ""}`));
  const tell = () => listeners.forEach((listener) => listener());
  return {
    clock,
    tracker,
    changes,
    stop,
    listeners,
    setFrameHidden(value: boolean) {
      frameHidden = value;
      tell();
    },
    setDocumentHidden(value: boolean) {
      documentHidden = value;
      tell();
    },
  };
}

describe("ChatActivity", () => {
  test("a chat the hub hides suspends after the frame's grace, and resumes when shown", () => {
    const {clock, tracker, setFrameHidden} = activity();
    setFrameHidden(true);
    expect(tracker.current).toEqual({suspended: false, frameHidden: true});
    clock.advance(FRAME_HIDDEN_GRACE_MS - 1);
    expect(tracker.current.suspended).toBe(false);
    clock.advance(1);
    expect(tracker.current).toEqual({suspended: true, frameHidden: true});
    setFrameHidden(false);
    expect(tracker.current).toEqual({suspended: false, frameHidden: false});
  });

  test("a background tab suspends after the page's longer grace", () => {
    const {clock, tracker, setDocumentHidden} = activity();
    setDocumentHidden(true);
    clock.advance(FRAME_HIDDEN_GRACE_MS);
    expect(tracker.current.suspended).toBe(false);
    clock.advance(PAGE_HIDDEN_GRACE_MS - FRAME_HIDDEN_GRACE_MS);
    expect(tracker.current).toEqual({suspended: true, frameHidden: false});
    setDocumentHidden(false);
    expect(tracker.current.suspended).toBe(false);
  });

  test("quick switches don't suspend, nor push the deadline back", () => {
    const {clock, tracker, changes, setFrameHidden, setDocumentHidden} = activity();
    for (let i = 0; i < 10; i++) {
      setFrameHidden(true);
      clock.advance(FRAME_HIDDEN_GRACE_MS / 2);
      setFrameHidden(false);
    }
    expect(changes.every((change) => !change.startsWith("suspended"))).toBe(true);
    // Hidden by the hub, then the tab goes to the background: the hub's
    // deadline holds.
    setFrameHidden(true);
    clock.advance(1000);
    setDocumentHidden(true);
    clock.advance(FRAME_HIDDEN_GRACE_MS - 1000);
    expect(tracker.current.suspended).toBe(true);
  });

  test("a tab in the background, then hidden by the hub, suspends on the hub's sooner deadline", () => {
    const {clock, tracker, setFrameHidden, setDocumentHidden} = activity();
    setDocumentHidden(true);
    clock.advance(1000);
    setFrameHidden(true);
    clock.advance(FRAME_HIDDEN_GRACE_MS);
    expect(tracker.current).toEqual({suspended: true, frameHidden: true});
    // Shown by the hub while the tab is still in the background: it stays
    // suspended, and says the hub shows it (it alerts by polling).
    setFrameHidden(false);
    expect(tracker.current).toEqual({suspended: true, frameHidden: false});
  });

  test("the last listener gone, it stops following and forgets the timer", () => {
    const {clock, tracker, stop, listeners, setFrameHidden} = activity();
    setFrameHidden(true);
    stop();
    expect(listeners.size).toBe(0);
    clock.advance(PAGE_HIDDEN_GRACE_MS);
    expect(tracker.current.suspended).toBe(false);
  });
});
