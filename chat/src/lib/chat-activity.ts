// Whether the chat is suspended: nobody has seen it for a while, so it
// holds no connection and polls nothing. The hub keeps up to four chats
// loaded in its frames (lib/hub-frames.ts), all on the hub's origin, and a
// browser opens at most six HTTP/1.1 connections to one origin: chats that
// kept their streams out of sight left a second tab, or a terminal on its
// event stream, waiting for one. A chat the hub keeps out of sight
// suspends soon (FRAME_HIDDEN_GRACE_MS), and one in a background tab later
// (PAGE_HIDDEN_GRACE_MS), so switching between agents or tabs doesn't
// close and open streams each time. It resumes as soon as it shows again,
// from where it was (the stream's since= and epoch=).

import type {Clock} from "./event-source";

export const FRAME_HIDDEN_GRACE_MS = 3_000;
export const PAGE_HIDDEN_GRACE_MS = 30_000;

export interface Activity {
  // Nobody has seen the chat for the grace period: its stream and polls
  // stop.
  suspended: boolean;
  // The hub keeps the chat out of sight (frame-shown.ts). A suspended chat
  // that the hub shows, in a background tab, still alerts; see
  // useSuspendedStatus.
  frameHidden: boolean;
}

// What ChatActivity reads; tests give fakes.
export interface ActivitySources {
  frameHidden(): boolean;
  documentHidden(): boolean;
  // Calls listener when either may have changed; returns what stops it.
  subscribe(listener: () => void): () => void;
  clock: Pick<Clock, "now" | "setTimeout" | "clearTimeout">;
}

export class ChatActivity {
  private snapshot: Activity = {suspended: false, frameHidden: false};
  private readonly listeners = new Set<() => void>();
  private unsubscribe: (() => void) | undefined;
  private timer: unknown;
  private deadline = 0;

  constructor(private readonly sources: ActivitySources) {}

  // The same object until something changes (useSyncExternalStore).
  get current(): Activity {
    return this.snapshot;
  }

  // Follows the sources while anyone listens.
  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    if (!this.unsubscribe) {
      this.unsubscribe = this.sources.subscribe(this.update);
      this.update();
    }
    return () => {
      this.listeners.delete(listener);
      if (this.listeners.size > 0 || !this.unsubscribe) return;
      this.unsubscribe();
      this.unsubscribe = undefined;
      this.clearTimer();
    };
  };

  private readonly update = () => {
    const frameHidden = this.sources.frameHidden();
    if (!frameHidden && !this.sources.documentHidden()) {
      this.clearTimer();
      this.set({suspended: false, frameHidden});
      return;
    }
    this.set({...this.snapshot, frameHidden});
    if (this.snapshot.suspended) return;
    // The earlier of the deadlines: a chat the hub hides in a tab that went
    // to the background a moment ago suspends on the hub's.
    const {clock} = this.sources;
    const deadline = clock.now() + (frameHidden ? FRAME_HIDDEN_GRACE_MS : PAGE_HIDDEN_GRACE_MS);
    if (this.timer !== undefined && this.deadline <= deadline) return;
    this.clearTimer();
    this.deadline = deadline;
    this.timer = clock.setTimeout(() => {
      this.timer = undefined;
      this.set({suspended: true, frameHidden: this.sources.frameHidden()});
    }, deadline - clock.now());
  };

  private clearTimer() {
    if (this.timer === undefined) return;
    this.sources.clock.clearTimeout(this.timer);
    this.timer = undefined;
  }

  private set(next: Activity) {
    if (next.suspended === this.snapshot.suspended && next.frameHidden === this.snapshot.frameHidden) return;
    this.snapshot = next;
    for (const listener of [...this.listeners]) listener();
  }
}
