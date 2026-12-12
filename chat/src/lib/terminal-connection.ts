// The shell terminal's connection: a WebSocket (GET /terminal/ws) that
// carries the output, the keys and the resizes, or else the output's event
// stream (GET /terminal) with a request per key (POST /terminal/input) and
// per resize. Behind a proxy that authenticates every request (Coder's
// workspace apps), each request costs hundreds of milliseconds: on the
// socket a key costs a frame each way. A socket that never gets a message
// (an older server answers 404, a proxy that doesn't pass WebSockets)
// falls back to the stream for the rest of the page's life. A suspended
// connection (suspend: nobody sees the chat, lib/chat-activity.ts) holds
// neither until it resumes; the shell keeps running on the server.

import {EventSourceConnection, browserEnvironment, type ConnectionEnvironment, type ConnectionState} from "./event-source";
import type {TerminalExitEvent, TerminalOutputEvent} from "./events";
import {getReconnectDelay, reconnectAtOnce} from "./reconnect";
import {decodeBase64} from "./shell";

export type TerminalTransport = "websocket" | "sse";

// The parts of WebSocket used here.
export interface WebSocketLike {
  readonly readyState: number;
  onmessage: ((event: MessageEvent<string>) => void) | null;
  onclose: ((event: CloseEvent) => void) | null;
  send(data: string): void;
  close(code?: number, reason?: string): void;
}

// What a terminal connection uses of the browser; tests give it fakes.
export interface TerminalEnvironment extends ConnectionEnvironment {
  WebSocket: new (url: string) => WebSocketLike;
}

export function browserTerminalEnvironment(): TerminalEnvironment {
  return {...browserEnvironment(), WebSocket: globalThis.WebSocket};
}

export interface TerminalHandlers {
  // A connection opened: the output that follows starts with the recent
  // output, to replay on a clean terminal.
  onOpen: () => void;
  onOutput: (data: Uint8Array) => void;
  // The shell exited, or there is none; nothing connects again.
  onExit: (reason: string) => void;
  // The server couldn't type the keys or resize (the socket's errors; a
  // request's error rejects its promise instead).
  onError: (message: string) => void;
  // Whether a connection is open.
  onStatus: (open: boolean) => void;
  // The transport in use, once known and when it changes.
  onTransport?: (transport: TerminalTransport) => void;
  // A connection failed and the next waits: the place to ask whether the
  // server wants a sign-in.
  onConnectError?: () => void;
}

export interface TerminalConnectionOptions {
  // The AgentAPI's URL, as the chat's requests use it.
  baseUrl: string;
  withCredentials: boolean;
  handlers: TerminalHandlers;
  // The requests of the stream's transport.
  postInput: (data: string) => Promise<void>;
  postResize: (cols: number, rows: number) => Promise<void>;
}

// The servers whose socket didn't work this page: they get the stream.
const streamOnly = new Set<string>();

// Forgets the servers above; for tests.
export function resetTerminalTransports() {
  streamOnly.clear();
}

// The terminal's WebSocket URL for the AgentAPI at baseUrl, which may be
// relative to the page (a hub's /i/{id}).
export function terminalSocketUrl(baseUrl: string, page = globalThis.location?.href): string {
  const url = new URL(`${baseUrl}/terminal/ws`, page);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  url.hash = "";
  return url.toString();
}

const OPEN = 1;
const CLOSED = 3;

type SocketMessage =
  | {type: "output"; data: string}
  | {type: "exit"; reason?: string}
  | {type: "error"; message?: string};

export class TerminalConnection {
  private readonly env: TerminalEnvironment;
  private socket: WebSocketLike | null = null;
  // Whether the socket has had its first message, which says it works.
  private socketReady = false;
  // Whether a socket worked for this connection: then a failure is the
  // network's or the server's, not a reason to fall back.
  private socketWorked = false;
  private stream: EventSourceConnection | null = null;
  private retryTimer: unknown;
  private attempt = 0;
  private quickReconnects: number[] = [];
  private started = false;
  private stopped = false;
  private suspended = false;

  constructor(
    private readonly options: TerminalConnectionOptions,
    env?: TerminalEnvironment,
  ) {
    this.env = env ?? browserTerminalEnvironment();
  }

  get transport(): TerminalTransport {
    return this.stream || streamOnly.has(this.options.baseUrl) || !this.env.WebSocket ? "sse" : "websocket";
  }

  start() {
    if (this.started || this.stopped) return;
    this.started = true;
    if (this.transport === "sse") {
      this.startStream();
      return;
    }
    this.env.window.addEventListener("online", this.handleOnline);
    this.env.document.addEventListener("visibilitychange", this.handleVisible);
    this.options.handlers.onTransport?.("websocket");
    if (!this.suspended) this.connectSocket();
  }

  // Closes the socket or the stream until resume, and stops waiting to
  // connect again. Before start, start connects nothing.
  suspend() {
    if (this.suspended || this.stopped) return;
    this.suspended = true;
    this.clearRetry();
    this.closeSocket();
    this.stream?.suspend();
    if (this.started) this.options.handlers.onStatus(false);
  }

  // Connects again after suspend, at once: the connection starts with the
  // recent output, as any does (onOpen).
  resume() {
    if (!this.suspended || this.stopped) return;
    this.suspended = false;
    if (!this.started) return;
    if (this.stream) {
      this.stream.resume();
      return;
    }
    this.attempt = 0;
    this.connectSocket();
  }

  stop() {
    if (this.stopped) return;
    this.stopped = true;
    this.env.window.removeEventListener("online", this.handleOnline);
    this.env.document.removeEventListener("visibilitychange", this.handleVisible);
    this.clearRetry();
    this.closeSocket();
    this.stream?.stop();
  }

  // Connects again now: the user just signed in.
  reconnectNow() {
    if (!this.started || this.stopped || this.suspended) return;
    if (this.stream) {
      this.stream.reconnectNow();
      return;
    }
    this.clearRetry();
    this.attempt = 0;
    this.connectSocket();
  }

  // Types data: on the socket when it is open, which sends it at once,
  // else with a request. OrderedInput waits for each before the next, so
  // keys keep their order across the two.
  input(data: string): Promise<void> {
    if (this.sendOnSocket({type: "input", data})) return Promise.resolve();
    return this.options.postInput(data);
  }

  resize(cols: number, rows: number): Promise<void> {
    if (this.sendOnSocket({type: "resize", cols, rows})) return Promise.resolve();
    return this.options.postResize(cols, rows);
  }

  private sendOnSocket(message: object): boolean {
    const socket = this.socket;
    if (!socket || !this.socketReady || socket.readyState !== OPEN) return false;
    socket.send(JSON.stringify(message));
    return true;
  }

  private connectSocket() {
    this.closeSocket();
    let socket: WebSocketLike;
    try {
      socket = new this.env.WebSocket(terminalSocketUrl(this.options.baseUrl));
    } catch {
      this.fallBack();
      return;
    }
    this.socket = socket;
    this.socketReady = false;
    socket.onmessage = (event) => {
      if (this.socket !== socket) return;
      let message: SocketMessage;
      try {
        message = JSON.parse(event.data) as SocketMessage;
      } catch {
        return;
      }
      if (!this.socketReady) {
        this.socketReady = true;
        this.socketWorked = true;
        this.attempt = 0;
        this.options.handlers.onOpen();
        this.options.handlers.onStatus(true);
      }
      switch (message.type) {
        case "output":
          if (message.data) this.options.handlers.onOutput(decodeBase64(message.data));
          break;
        case "error":
          this.options.handlers.onError(message.message ?? "");
          break;
        case "exit":
          // Don't connect again: that would start a new shell right away.
          this.stop();
          this.options.handlers.onExit(message.reason ?? "");
          break;
      }
    };
    socket.onclose = () => {
      if (this.socket === socket) this.socketClosed();
    };
  }

  // The socket closed or failed: fall back if it never worked, else
  // connect again, at once if it was open.
  private socketClosed() {
    const wasReady = this.socketReady;
    this.closeSocket();
    if (this.stopped || this.suspended) return;
    if (!wasReady && !this.socketWorked) {
      this.fallBack();
      return;
    }
    const now = this.env.clock.now();
    if (this.env.navigator.onLine && reconnectAtOnce(wasReady, this.quickReconnects, now)) {
      this.connectSocket();
      return;
    }
    this.options.handlers.onStatus(false);
    this.attempt++;
    this.retryTimer = this.env.clock.setTimeout(() => {
      this.retryTimer = undefined;
      this.connectSocket();
    }, getReconnectDelay(this.attempt));
    this.options.handlers.onConnectError?.();
  }

  private fallBack() {
    streamOnly.add(this.options.baseUrl);
    console.info("The terminal's WebSocket didn't open; using its event stream");
    this.startStream();
  }

  private startStream() {
    const {handlers} = this.options;
    handlers.onTransport?.("sse");
    // The stream has no heartbeats; it is opened again when it ends or
    // fails, the browser comes back online or the tab comes back.
    const stream = new EventSourceConnection(
      {
        url: () => `${this.options.baseUrl}/terminal`,
        withCredentials: this.options.withCredentials,
        listeners: () => ({
          output: (event) => {
            let data: Uint8Array;
            try {
              data = decodeBase64((JSON.parse(event.data) as TerminalOutputEvent).data);
            } catch {
              return;
            }
            handlers.onOutput(data);
          },
          exit: (event) => {
            let reason = "";
            try {
              reason = (JSON.parse(event.data) as Partial<TerminalExitEvent>).reason ?? "";
            } catch {
              // The reason is only shown.
            }
            this.stop();
            handlers.onExit(reason);
          },
        }),
        onOpen: () => {
          handlers.onOpen();
          handlers.onStatus(true);
        },
        onError: () => handlers.onConnectError?.(),
        onChange: ({status}: ConnectionState) => {
          if (status !== "connected") handlers.onStatus(false);
        },
      },
      this.env,
    );
    this.stream = stream;
    if (this.suspended) stream.suspend();
    stream.start();
  }

  private closeSocket() {
    const socket = this.socket;
    this.socket = null;
    this.socketReady = false;
    if (!socket) return;
    socket.onmessage = null;
    socket.onclose = null;
    if (socket.readyState !== CLOSED) socket.close();
  }

  private clearRetry() {
    if (this.retryTimer === undefined) return;
    this.env.clock.clearTimeout(this.retryTimer);
    this.retryTimer = undefined;
  }

  private readonly handleOnline = () => {
    if (this.suspended) return;
    if (!this.stream && !this.socketReady) this.reconnectNow();
  };

  // A background tab's timers are throttled: one that comes back without
  // a socket connects at once.
  private readonly handleVisible = () => {
    if (this.env.document.visibilityState !== "visible" || this.stream) return;
    if (!this.socket || this.socket.readyState === CLOSED) this.reconnectNow();
  };
}
