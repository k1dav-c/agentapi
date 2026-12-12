// The chat's /events stream: it opens from where the chat's state is (the
// tracker's epoch and watermark), collects the events and hands them on in
// batches (EVENT_FLUSH_MS), a replay at once when it is complete
// (SyncTracker), and keeps the connection open (EventSourceConnection).
// use-event-stream.ts applies what it hands on to the React state.

import {
  messageFromEvent,
  queueFromEvent,
  requestFromEvent,
  richMessageFromEvent,
  taskFromEvent,
  type AgentErrorEvent,
  type MessageUpdateEvent,
  type QueueUpdateEvent,
  type RequestUpdateEvent,
  type RichMessageUpdateEvent,
  type SessionSyncEvent,
  type StatusChangeEvent,
  type TaskUpdateEvent,
} from "./events";
import {
  browserEnvironment,
  EventSourceConnection,
  type Clock,
  type ConnectionEnvironment,
  type ConnectionState,
  type StreamListeners,
} from "./event-source";
import {PendingEvents, type EventBatch} from "./pending-events";
import type {SyncTracker} from "./session-sync";

// How long incoming conversation events are collected before they are
// applied together. A reload replays the whole session as one event per
// message; applying them one by one re-rendered the transcript each time.
export const EVENT_FLUSH_MS = 32;
// While a reconnect replays state, updates are held until the replay is
// complete and applied at once; a very long replay still shows progress
// this often.
export const REPLAY_FLUSH_MAX_MS = 1500;
// The server sends a heartbeat every 15s. Nothing (heartbeat or otherwise)
// for this long means the connection is dead, even when the EventSource
// still reports itself open.
export const STALE_CONNECTION_MS = 45_000;

export interface ChatStreamHandlers {
  // Applies a batch of updates, with the point of the conversation they
  // bring the state to.
  apply(batch: EventBatch): void;
  // The replay of a connection that resumed was applied: it doesn't tell
  // of what the server dropped meanwhile (closed requests).
  replayed(): void;
  statusChange(event: StatusChangeEvent): void;
  agentError(event: AgentErrorEvent): void;
  // The stream opened: the queue is read on every connection.
  opened(): void;
  // A connection failed: EventSource hides a 401, so the session is checked.
  failed(): void;
  connection(state: ConnectionState): void;
}

export class ChatStream {
  private readonly pending: PendingEvents;
  private readonly connection: EventSourceConnection;
  private readonly clock: Clock;
  private flushTimer: unknown;
  // The replay of a connection that resumed (not a full one) is on its way,
  // and was applied, for replayed.
  private partialReplay = false;
  private replayedPending = false;

  constructor(
    agentAPIUrl: string,
    private readonly sync: SyncTracker,
    private readonly handlers: ChatStreamHandlers,
    {withCredentials = false, env = browserEnvironment()}: {withCredentials?: boolean; env?: ConnectionEnvironment} = {},
  ) {
    this.pending = new PendingEvents(sync);
    this.clock = env.clock;
    this.connection = new EventSourceConnection(
      {
        url: () => {
          const {epoch, watermark} = this.sync;
          return epoch
            ? `${agentAPIUrl}/events?sync=1&since=${watermark}&epoch=${encodeURIComponent(epoch)}`
            : `${agentAPIUrl}/events?sync=1`;
        },
        withCredentials,
        staleAfter: STALE_CONNECTION_MS,
        listeners: () => this.listeners(),
        onOpen: () => handlers.opened(),
        onError: () => handlers.failed(),
        onChange: (state) => handlers.connection(state),
      },
      env,
    );
  }

  start() {
    this.connection.start();
  }

  // Stops the stream; what was received and not applied yet is applied.
  stop() {
    this.connection.stop();
    if (this.flushTimer !== undefined) this.flush();
  }

  reconnectNow() {
    this.connection.reconnectNow();
  }

  // Closes the connection while nobody sees the chat (lib/chat-activity.ts);
  // what was received is applied as it would be. resume opens it again from
  // the tracker's epoch and watermark: the server sends what changed since,
  // or everything when its epoch changed (a restart, a new session).
  suspend() {
    this.connection.suspend();
  }

  resume() {
    this.connection.resume();
  }

  private flush = () => {
    if (this.flushTimer !== undefined) this.clock.clearTimeout(this.flushTimer);
    this.flushTimer = undefined;
    this.handlers.apply(this.pending.take());
    if (this.replayedPending) {
      this.replayedPending = false;
      this.handlers.replayed();
    }
  };

  // Schedules applying the events received so far. An event that completes
  // the replay (see SyncTracker) applies the replay now, in one batch.
  private schedule(event?: MessageEvent<string>, immediate = false) {
    if (event && this.sync.noteEvent(event.lastEventId)) {
      this.replayedPending ||= this.partialReplay;
      this.partialReplay = false;
      if (this.flushTimer !== undefined) this.clock.clearTimeout(this.flushTimer);
      this.flushTimer = this.clock.setTimeout(this.flush, 0);
      return;
    }
    const replaying = this.sync.replaying;
    if (immediate && !replaying) {
      this.flush();
      return;
    }
    if (this.flushTimer !== undefined) return;
    this.flushTimer = this.clock.setTimeout(this.flush, replaying ? REPLAY_FLUSH_MAX_MS : EVENT_FLUSH_MS);
  }

  // The listeners of one connection. Each event is read on its own: one
  // that isn't JSON, lacks what its type needs (shapes) or fails to apply
  // is skipped with a warning, and still counts for the replay (schedule),
  // so a malformed event can't hold the replay back or end the stream.
  private listeners(): StreamListeners {
    const {sync, pending, handlers} = this;
    // Servers that predate session_sync replay everything on every
    // connection without saying so; treat that replay as the full state.
    let synced = false;
    const assumeFullReplay = () => {
      if (synced) return;
      synced = true;
      sync.reset();
      pending.replaceAll();
    };
    // Reads event as type and applies it; whether it was applied.
    const read = <T>(type: keyof typeof shapes, event: MessageEvent<string>, apply: (data: T) => void): boolean => {
      const data = parseEvent(event.data);
      if (!data || !shapes[type](data)) {
        console.warn(`Skipped a malformed ${type} event`, event.data);
        return false;
      }
      try {
        apply(data as T);
        return true;
      } catch (error) {
        console.error(`Failed to apply a ${type} event:`, error);
        return false;
      }
    };
    return {
      session_sync: (event) => {
        synced = true;
        read<SessionSyncEvent>("session_sync", event, (data) => {
          const full = sync.begin(data, event.lastEventId);
          // Everything that follows is the full state: it replaces what the
          // cache or an earlier connection left. Otherwise it is what changed
          // since, which says nothing of the closed requests the server let
          // go of in the meantime: once it is applied, replayed.
          if (full) pending.replaceAll();
          this.partialReplay = !full && sync.replaying;
          this.replayedPending = !full && !sync.replaying;
          if (full || !sync.replaying) this.schedule();
        });
      },
      // Keeps the connection alive; the replay's last event may be one.
      heartbeat: (event) => {
        if (sync.replaying) this.schedule(event);
      },
      message_update: (event) => {
        assumeFullReplay();
        read<MessageUpdateEvent>("message_update", event, (data) => pending.addMessage(messageFromEvent(data)));
        this.schedule(event);
      },
      rich_message_update: (event) => {
        assumeFullReplay();
        read<RichMessageUpdateEvent>("rich_message_update", event, (data) => pending.addRichMessage(richMessageFromEvent(data)));
        this.schedule(event);
      },
      // A request the agent waits on opened or changed.
      // Requests are part of the replay, like messages; a full replay's
      // replace the chat's once it is complete (PendingEvents). Outside a
      // replay one applies at once: the status_change the server sends
      // right after it (now "stable", waiting) must not show before it.
      request_update: (event) => {
        assumeFullReplay();
        read<RequestUpdateEvent>("request_update", event, (data) => pending.addRequest(requestFromEvent(data)));
        this.schedule(event, true);
      },
      // A task the server derives started or changed (sync clients). Tasks
      // are part of the replay, like requests, and come last in it: a full
      // replay's replace the chat's once it is complete (PendingEvents).
      task_update: (event) => {
        read<TaskUpdateEvent>("task_update", event, (data) => pending.addTask(taskFromEvent(data)));
        this.schedule(event);
      },
      // The message queue changed (sync clients): the whole queue, applied
      // with the messages it sent. The replay holds the latest.
      queue_update: (event) => {
        read<QueueUpdateEvent>("queue_update", event, (data) => pending.setQueue(queueFromEvent(data), data.seq));
        this.schedule(event);
      },
      status_change: (event) => {
        assumeFullReplay();
        // The replay's last event may be its status.
        if (sync.replaying) this.schedule(event);
        read<StatusChangeEvent>("status_change", event, (data) => handlers.statusChange(data));
      },
      agent_error: (event) => {
        if (sync.replaying) this.schedule(event);
        read<AgentErrorEvent>("agent_error", event, (data) => handlers.agentError(data));
      },
    };
  }
}

type EventData = Record<string, unknown>;

// What each event needs to be applied at all; the rest is normalized where
// it is read (lib/events.ts).
const shapes = {
  session_sync: (data: EventData) => typeof data.epoch === "string" && typeof data.seq === "number",
  message_update: (data: EventData) => typeof data.id === "number" && typeof data.message === "string",
  rich_message_update: (data: EventData) => typeof data.message_id === "string",
  request_update: (data: EventData) => typeof data.id === "string",
  task_update: (data: EventData) => typeof data.id === "number",
  queue_update: (data: EventData) => typeof data.seq === "number",
  status_change: (data: EventData) => typeof data.status === "string",
  agent_error: (data: EventData) => typeof data.message === "string",
} satisfies Record<string, (data: EventData) => boolean>;

// parseEvent reads an event's data as a JSON object; null if it isn't one.
function parseEvent(raw: string): EventData | null {
  try {
    const data: unknown = JSON.parse(raw);
    return typeof data === "object" && data !== null && !Array.isArray(data) ? (data as EventData) : null;
  } catch {
    return null;
  }
}
