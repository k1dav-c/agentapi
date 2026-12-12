import {afterEach, describe, expect, test} from "bun:test";
import {OrderedInput} from "./shell";
import {TerminalConnection, resetTerminalTransports, terminalSocketUrl, type TerminalEnvironment, type TerminalTransport, type WebSocketLike} from "./terminal-connection";
import {fakeEnvironment} from "@/test/fake-event-source";

class FakeWebSocket implements WebSocketLike {
  readyState = 0;
  onmessage: ((event: MessageEvent<string>) => void) | null = null;
  onclose: ((event: CloseEvent) => void) | null = null;
  sent: unknown[] = [];

  constructor(readonly url: string) {}

  send(data: string) {
    if (this.readyState !== 1) throw new Error("not open");
    this.sent.push(JSON.parse(data));
  }

  close() {
    this.readyState = 3;
  }

  // The handshake worked.
  open() {
    this.readyState = 1;
  }

  message(data: unknown) {
    this.onmessage?.(new MessageEvent("message", {data: JSON.stringify(data)}));
  }

  // The server or the network closed it, or it never opened (a 404).
  drop() {
    this.readyState = 3;
    this.onclose?.({code: 1006} as CloseEvent);
  }
}

const base64 = (text: string) => btoa(text);

function connect(baseUrl = "http://agentapi.test") {
  const sockets: FakeWebSocket[] = [];
  const env: TerminalEnvironment & ReturnType<typeof fakeEnvironment> = Object.assign(fakeEnvironment(), {
    WebSocket: class extends FakeWebSocket {
      constructor(url: string) {
        super(url);
        sockets.push(this);
      }
    },
  });
  const log: string[] = [];
  const posted: string[] = [];
  const transports: TerminalTransport[] = [];
  let release: (() => void) | null = null;
  const connection = new TerminalConnection(
    {
      baseUrl,
      withCredentials: false,
      postInput: (data) => {
        posted.push(data);
        // A request that answers when the test says.
        return new Promise((resolve) => {
          release = resolve;
        });
      },
      postResize: async (cols, rows) => {
        posted.push(`resize ${cols}x${rows}`);
      },
      handlers: {
        onOpen: () => log.push("open"),
        onOutput: (data) => log.push(`output ${new TextDecoder().decode(data)}`),
        onExit: (reason) => log.push(`exit ${reason}`),
        onError: (message) => log.push(`error ${message}`),
        onStatus: (open) => log.push(open ? "status open" : "status connecting"),
        onTransport: (transport) => transports.push(transport),
        onConnectError: () => log.push("connect error"),
      },
    },
    env,
  );
  connection.start();
  return {
    env,
    connection,
    sockets,
    socket: () => sockets[sockets.length - 1],
    log,
    posted,
    transports,
    release: () => release?.(),
  };
}

afterEach(() => resetTerminalTransports());

describe("terminalSocketUrl", () => {
  test("follows the API's URL and scheme, relative ones too", () => {
    expect(terminalSocketUrl("http://dev:3284", "https://hub.test/chat/hub/")).toBe("ws://dev:3284/terminal/ws");
    expect(terminalSocketUrl("https://ws.coder.test/@me/apps/ccw", "https://x.test/")).toBe("wss://ws.coder.test/@me/apps/ccw/terminal/ws");
    // The hub's frame: /i/{id}, escaped, on the hub's origin.
    expect(terminalSocketUrl("/i/dev%3A3284", "https://hub.test/chat/embed#token=x")).toBe("wss://hub.test/i/dev%3A3284/terminal/ws");
  });
});

describe("TerminalConnection", () => {
  test("uses the socket: output, keys and resizes go on it", async () => {
    const {connection, socket, log, posted, transports, env} = connect();
    expect(transports).toEqual(["websocket"]);
    expect(socket().url).toBe("ws://agentapi.test/terminal/ws");
    expect(env.sources).toHaveLength(0);
    socket().open();
    socket().message({type: "output", data: base64("$ ")});
    expect(log).toEqual(["open", "status open", "output $ "]);

    await connection.input("l");
    await connection.input("s");
    await connection.resize(120, 40);
    expect(socket().sent).toEqual([
      {type: "input", data: "l"},
      {type: "input", data: "s"},
      {type: "resize", cols: 120, rows: 40},
    ]);
    expect(posted).toEqual([]);

    socket().message({type: "error", message: "stalled"});
    socket().message({type: "exit", reason: "The shell exited."});
    expect(log.slice(-2)).toEqual(["error stalled", "exit The shell exited."]);
    expect(socket().readyState).toBe(3);
  });

  test("a first message with no recent output still opens the terminal", () => {
    const {socket, log} = connect();
    socket().open();
    socket().message({type: "output", data: ""});
    expect(log).toEqual(["open", "status open"]);
  });

  test("a socket that never works falls back to the stream and requests, for the page", async () => {
    const {sockets, socket, env, log, posted, transports, connection} = connect();
    // An older server answers 404: the socket closes before a message.
    socket().drop();
    expect(transports).toEqual(["websocket", "sse"]);
    expect(env.sources).toHaveLength(1);
    expect(env.latest().url).toBe("http://agentapi.test/terminal");
    env.latest().open();
    env.latest().emit("output", {data: base64("hi")});
    expect(log).toEqual(["open", "status open", "output hi"]);
    void connection.input("x");
    await connection.resize(80, 24);
    expect(posted).toEqual(["x", "resize 80x24"]);

    env.latest().emit("exit", {reason: "bye"});
    expect(log.at(-1)).toBe("exit bye");
    expect(env.latest().closed).toBe(true);

    // A new shell on the same page goes straight to the stream.
    const again = connect();
    expect(again.sockets).toHaveLength(0);
    expect(again.transports).toEqual(["sse"]);
    expect(sockets).toHaveLength(1);
    // Another server tries its socket.
    expect(connect("http://other.test").sockets).toHaveLength(1);
  });

  test("a socket that worked connects again when it drops, at once and then after a backoff", () => {
    const {sockets, socket, env, log} = connect();
    socket().open();
    socket().message({type: "output", data: base64("a")});
    socket().drop();
    // At once, as the stream does.
    expect(sockets).toHaveLength(2);
    expect(env.sources).toHaveLength(0);
    socket().open();
    socket().message({type: "output", data: base64("a")});
    expect(log.filter((entry) => entry === "open")).toHaveLength(2);

    // A server that refuses it now (restarting): no fallback, a backoff.
    socket().drop();
    expect(sockets).toHaveLength(3);
    socket().drop();
    expect(sockets).toHaveLength(3);
    expect(log.slice(-2)).toEqual(["status connecting", "connect error"]);
    env.clock.advance(1500);
    expect(sockets).toHaveLength(4);
    expect(env.sources).toHaveLength(0);
  });

  test("a tab that comes back connects a closed socket at once", () => {
    const {sockets, socket, env} = connect();
    socket().open();
    socket().message({type: "output", data: ""});
    // Dropped, connected again at once, and that one failed: it waits.
    socket().drop();
    socket().drop();
    expect(sockets).toHaveLength(2);
    env.setVisible(false);
    env.setVisible(true);
    expect(sockets).toHaveLength(3);
  });

  test("stop closes the socket and connects nothing again", () => {
    const {sockets, socket, connection, env} = connect();
    socket().open();
    socket().message({type: "output", data: ""});
    connection.stop();
    expect(socket().readyState).toBe(3);
    env.clock.advance(60_000);
    expect(sockets).toHaveLength(1);
  });

  test("suspend lets go of the socket; resume connects again and replays the recent output", () => {
    const {sockets, socket, connection, env, log} = connect();
    socket().open();
    socket().message({type: "output", data: base64("hi")});
    connection.suspend();
    expect(socket().readyState).toBe(3);
    expect(log.at(-1)).toBe("status connecting");
    // Nothing connects again meanwhile: not the backoff, nor the tab.
    env.clock.advance(60_000);
    env.setVisible(false);
    env.setVisible(true);
    env.setOnline(true);
    expect(sockets).toHaveLength(1);
    connection.resume();
    expect(sockets).toHaveLength(2);
    socket().open();
    socket().message({type: "output", data: base64("hi")});
    expect(log.slice(-3)).toEqual(["open", "status open", "output hi"]);
  });

  test("suspend closes the stream of a terminal that fell back to it", () => {
    const {socket, connection, env} = connect();
    socket().drop();
    env.latest().open();
    connection.suspend();
    expect(env.latest().closed).toBe(true);
    env.clock.advance(60_000);
    expect(env.sources).toHaveLength(1);
    connection.resume();
    expect(env.sources).toHaveLength(2);
    expect(env.sources[1].closed).toBe(false);
  });

  test("keys keep their order across a request in flight and the socket", async () => {
    const {connection, socket, posted, release} = connect();
    const input = new OrderedInput((data) => connection.input(data));
    // The socket isn't open yet: the first key goes by request.
    input.push("e");
    input.push("c");
    input.push("h");
    expect(posted).toEqual(["e"]);
    socket().open();
    socket().message({type: "output", data: ""});
    input.push("o");
    expect(socket().sent).toEqual([]);
    release();
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(socket().sent).toEqual([{type: "input", data: "cho"}]);
    // On the socket, each key goes at once.
    input.push(" ");
    await Promise.resolve();
    input.push("x");
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(socket().sent).toEqual([
      {type: "input", data: "cho"},
      {type: "input", data: " "},
      {type: "input", data: "x"},
    ]);
  });
});
