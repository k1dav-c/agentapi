import {describe, expect, test} from "bun:test";
import {
  CACHE_TTL_MS,
  CACHED_TASKS,
  EVICT_INTERVAL_MS,
  MAX_CACHED_RECORDS,
  MAX_CACHED_RECORDS_PER_SERVER,
  MAX_CACHED_SERVERS,
  SessionCache,
  cachesToEvict,
  loadSession,
  parseCachedSession,
  recentWindow,
  type CacheMeta,
  type CacheStorage,
  type CachedSession,
} from "./session-cache";
import type {Message, RichMessage} from "./conversation";
import {conversationReducer, initialConversation} from "./conversation-state";
import {earlierTasks} from "./history";
import type {ServerTask} from "./server-tasks";

describe("loadSession", () => {
  test("returns null instead of throwing when IndexedDB is unavailable", async () => {
    expect(await loadSession("http://localhost:3284")).toBeNull();
  });
});

describe("parseCachedSession", () => {
  test("normalizes what an earlier version cached", () => {
    // A cache that holds a rich message with null content showed a blank
    // page on every reload.
    const cached = parseCachedSession({
      epoch: "e1",
      seq: 12,
      messages: [{id: 0, role: "user", content: "hi", time: "2026-10-22T10:00:00Z"}],
      richMessages: [{message_id: "m1", role: "assistant", content: null, timestamp: "2026-10-22T10:00:01Z"}],
      savedAt: 1,
    });
    expect(cached?.richMessages[0].content).toEqual([]);
    expect(cached?.requests).toEqual([]);
    expect(cached?.seq).toBe(12);
  });

  test("rejects what isn't a cached session", () => {
    expect(parseCachedSession(null)).toBeNull();
    expect(parseCachedSession(undefined)).toBeNull();
    expect(parseCachedSession({epoch: "e1", messages: []})).toBeNull();
    expect(parseCachedSession({epoch: 1, seq: 1, messages: []})).toBeNull();
  });

  test("drops entries that aren't objects", () => {
    const cached = parseCachedSession({epoch: "e1", seq: 1, messages: [null, {id: 0, role: "user", content: "a"}], richMessages: "x", requests: [null], savedAt: 1});
    expect(cached?.messages).toHaveLength(1);
    expect(cached?.richMessages).toEqual([]);
    expect(cached?.requests).toEqual([]);
  });
});

// A storage in memory, as IndexedDB keeps it: a meta per server, and a
// record per message by its place. It counts the records written.
function memoryStorage() {
  const metas = new Map<string, CacheMeta>();
  const records = new Map<string, unknown>();
  const key = (scope: string, kind: string, index: number) => JSON.stringify([scope, kind, index]);
  const parse = (k: string) => JSON.parse(k) as [string, keyof CacheMeta["counts"], number];
  let written = 0;
  const clone = <T,>(value: T): T => structuredClone(value);
  const storage: CacheStorage = {
    async read(scope) {
      const meta = metas.get(scope);
      if (!meta) return null;
      const list = (kind: string) =>
        [...records]
          .map(([k, value]) => ({at: parse(k), value}))
          .filter(({at}) => at[0] === scope && at[1] === kind)
          .sort((a, b) => a.at[2] - b.at[2])
          .map(({value}) => clone(value));
      return {meta: clone(meta), records: {messages: list("messages"), richMessages: list("richMessages"), requests: list("requests"), tasks: list("tasks")}};
    },
    async update(scope, change) {
      const write = change(metas.has(scope) ? clone(metas.get(scope)!) : undefined);
      if (!write) return;
      const {starts, counts} = write.meta;
      for (const [k] of records) {
        const [s, kind, index] = parse(k);
        if (s === scope && (index < starts[kind] || index >= starts[kind] + counts[kind])) records.delete(k);
      }
      for (const {kind, index, value} of write.put) records.set(key(scope, kind, index), clone(value));
      written += write.put.length;
      metas.set(scope, clone(write.meta));
    },
    async list() {
      return [...metas].map(([scope, meta]) => ({scope, meta: clone(meta)}));
    },
    async remove(scopes) {
      for (const scope of scopes) {
        metas.delete(scope);
        for (const [k] of records) if (parse(k)[0] === scope) records.delete(k);
      }
    },
  };
  return {storage, metas, records, written: () => written};
}

const message = (id: number, content: string): Message => ({id, role: id % 2 ? "agent" : "user", content, time: "2026-10-22T10:00:00Z"});
const rich = (id: string, text: string): RichMessage => ({message_id: id, role: "assistant", timestamp: "2026-10-22T10:00:01Z", content: [{type: "text", text}]});
const session = (messages: Message[], richMessages: RichMessage[], seq: number, tasks: ServerTask[] = []): CachedSession => ({epoch: "e1", seq, messages, richMessages, requests: [], tasks});
const serverTask = (id: number, status: ServerTask["status"], seq: number): ServerTask => ({id, status, prompt: `task ${id}`, started_at: "2026-10-22T10:00:00Z", errors: [], steered: [], seq});
const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

describe("SessionCache", () => {
  test("loads what it saved", async () => {
    const {storage} = memoryStorage();
    const messages = [message(0, "task"), message(1, "reply")];
    const richMessages = [rich("m1", "thinking it over")];
    await new SessionCache(storage).save("s", session(messages, richMessages, 4));
    expect(await new SessionCache(storage).load("s")).toEqual(session(messages, richMessages, 4));
  });

  test("writes only the messages that changed, and nothing when none did", async () => {
    const memory = memoryStorage();
    const cache = new SessionCache(memory.storage);
    const messages = Array.from({length: 50}, (_, i) => message(i, `message ${i}`));
    const richMessages = Array.from({length: 200}, (_, i) => rich(`m${i}`, `step ${i}`));
    await cache.save("s", session(messages, richMessages, 10));
    expect(memory.written()).toBe(250);
    // The last reply grows, and a rich message comes.
    const grown = [...messages.slice(0, -1), message(49, "message 49, longer")];
    const more = [...richMessages, rich("m200", "new step")];
    await cache.save("s", session(grown, more, 12));
    expect(memory.written()).toBe(252);
    await cache.save("s", session(grown, more, 12));
    expect(memory.written()).toBe(252);
    // Only the watermark moved: the meta is written, no message.
    await cache.save("s", session(grown, more, 13));
    expect(memory.written()).toBe(252);
    expect(memory.metas.get("s")?.seq).toBe(13);
    expect(await new SessionCache(memory.storage).load("s")).toEqual(session(grown, more, 13));
  });

  test("a shorter conversation drops the records past its end", async () => {
    const memory = memoryStorage();
    const cache = new SessionCache(memory.storage);
    await cache.save("s", session([message(0, "a"), message(1, "b"), message(2, "c")], [rich("m1", "x")], 3));
    await cache.save("s", {...session([message(0, "fresh")], [], 1), epoch: "e2"});
    expect(memory.records.size).toBe(1);
    expect(await new SessionCache(memory.storage).load("s")).toEqual({...session([message(0, "fresh")], [], 1), epoch: "e2"});
  });

  test("after another page wrote, a page writes everything again", async () => {
    // Two tabs on the same server: the records may hold what the other one
    // wrote, older or newer.
    const memory = memoryStorage();
    const first = new SessionCache(memory.storage);
    const second = new SessionCache(memory.storage);
    const messages = [message(0, "task"), message(1, "reply")];
    await first.save("s", session(messages, [], 2));
    await second.save("s", session([message(0, "task"), message(1, "other reply")], [], 3));
    const written = memory.written();
    const next = [...messages, message(2, "next")];
    await first.save("s", session(next, [], 4));
    expect(memory.written()).toBe(written + 3);
    expect(await new SessionCache(memory.storage).load("s")).toEqual(session(next, [], 4));
  });

  test("a load is where saving goes on from", async () => {
    const memory = memoryStorage();
    const messages = [message(0, "task"), message(1, "reply")];
    await new SessionCache(memory.storage).save("s", session(messages, [], 2));
    const cache = new SessionCache(memory.storage);
    const loaded = (await cache.load("s"))!;
    const written = memory.written();
    await cache.save("s", session([...loaded.messages, message(2, "new")], loaded.richMessages, 3));
    expect(memory.written()).toBe(written + 1);
  });

  test("keeps the server's tasks with the conversation", async () => {
    const memory = memoryStorage();
    const cache = new SessionCache(memory.storage);
    const messages = [message(0, "task")];
    await cache.save("s", session(messages, [], 3, [serverTask(0, "running", 2)]));
    const written = memory.written();
    // The task ended: only its record is written again.
    const tasks = [serverTask(0, "completed", 3)];
    await cache.save("s", session(messages, [], 3, tasks));
    expect(memory.written()).toBe(written + 1);
    expect((await new SessionCache(memory.storage).load("s"))?.tasks).toEqual(tasks);
  });

  test("a cache from before the tasks were kept isn't loaded", async () => {
    // Its watermark covers task updates it doesn't hold, which a resumed
    // connection wouldn't send again.
    const memory = memoryStorage();
    await new SessionCache(memory.storage).save("s", session([message(0, "task")], [], 3));
    const meta = memory.metas.get("s")!;
    memory.metas.set("s", {...meta, counts: {messages: 1, richMessages: 0, requests: 0} as CacheMeta["counts"]});
    expect(await new SessionCache(memory.storage).load("s")).toBeNull();
  });

  test("a load normalizes what an earlier version kept", async () => {
    const memory = memoryStorage();
    await new SessionCache(memory.storage).save("s", session([message(0, "task")], [{...rich("m1", ""), content: null} as unknown as RichMessage], 1));
    expect((await new SessionCache(memory.storage).load("s"))?.richMessages[0].content).toEqual([]);
  });

  test("a load marks the cache used, and lets go of old ones and those beyond the cap", async () => {
    const memory = memoryStorage();
    let now = 1_000_000_000_000;
    const cache = new SessionCache(memory.storage, () => now);
    for (let i = 0; i < MAX_CACHED_SERVERS + 3; i++) {
      now += 1000;
      await cache.save(`server-${i}`, session([message(0, `task ${i}`)], [], 1));
    }
    now += CACHE_TTL_MS / 2;
    await cache.load("server-0");
    await flush();
    await flush();
    const kept = [...memory.metas.keys()];
    expect(kept).toHaveLength(MAX_CACHED_SERVERS);
    // The one loaded stays; the least recently used before it went.
    expect(kept).toContain("server-0");
    expect(kept).not.toContain("server-1");
    expect(memory.metas.get("server-0")?.usedAt).toBe(now);
    now += CACHE_TTL_MS;
    await cache.load("server-0");
    await flush();
    await flush();
    expect([...memory.metas.keys()]).toEqual(["server-0"]);
    expect(memory.records.size).toBe(1);
  });

  test("clearing forgets a server's cache", async () => {
    const memory = memoryStorage();
    const cache = new SessionCache(memory.storage);
    await cache.save("s", session([message(0, "task")], [], 1));
    await cache.clear("s");
    expect(await cache.load("s")).toBeNull();
    expect(memory.records.size).toBe(0);
  });
});

// A conversation of count tasks as a server that pages them sends it: an
// agent's message before the first task, then each task's user message,
// its reply and a rich message of each.
function conversation(count: number, seq = 1): CachedSession {
  const at = (minute: number) => new Date(Date.UTC(2026, 11, 1, 0, minute)).toISOString();
  const tasks: ServerTask[] = [];
  const messages: Message[] = [{id: 0, role: "agent", content: "ready", time: at(0)}];
  const richMessages: RichMessage[] = [{...rich("r-start", "ready"), timestamp: at(0)}];
  for (let k = 0; k < count; k++) {
    const id = 2 * k + 1;
    tasks.push({...serverTask(id, "completed", seq), number: k + 1, started_at: at(k + 1)});
    messages.push({id, role: "user", content: `task ${k}`, time: at(k + 1)}, {id: id + 1, role: "agent", content: `reply ${k}`, time: at(k + 1)});
    richMessages.push({...rich(`r${k}`, `reply ${k}`), timestamp: at(k + 1), task_id: id});
  }
  return {epoch: "e1", seq, messages, richMessages, requests: [], tasks};
}

// The latest count tasks of session, with what belongs to them.
function latest(session: CachedSession, count: number): CachedSession {
  const first = session.tasks[session.tasks.length - count];
  return {
    ...session,
    tasks: session.tasks.slice(-count),
    messages: session.messages.filter((m) => m.id >= first.id),
    richMessages: session.richMessages.filter((m) => m.task_id !== undefined && m.task_id >= first.id),
  };
}

describe("SessionCache keeps the recent tasks", () => {
  test("a save keeps the latest tasks, not the earlier ones the user read", async () => {
    const memory = memoryStorage();
    const cache = new SessionCache(memory.storage);
    // What the replay gave: the latest CACHED_TASKS tasks of 50.
    const all = conversation(50, 7);
    const replayed = latest(all, CACHED_TASKS);
    await cache.save("s", replayed);
    const written = memory.written();
    // The user read every earlier page: they go before the same objects.
    await cache.save("s", all);
    expect(memory.written()).toBe(written);
    const loaded = await new SessionCache(memory.storage).load("s");
    expect(loaded).toEqual(replayed);
    // The earlier tasks load as they do after a connection.
    expect(earlierTasks(loaded!.tasks)).toBe(50 - CACHED_TASKS);
  });

  test("a conversation that never had the window loaded saves only its latest tasks", async () => {
    const memory = memoryStorage();
    await new SessionCache(memory.storage).save("s", conversation(50, 3));
    expect(memory.records.size).toBe(CACHED_TASKS * 4);
    expect(await new SessionCache(memory.storage).load("s")).toEqual(latest(conversation(50, 3), CACHED_TASKS));
  });

  test("a short conversation is kept whole, with what came before the first task", async () => {
    const memory = memoryStorage();
    const short = conversation(3);
    await new SessionCache(memory.storage).save("s", short);
    expect(await new SessionCache(memory.storage).load("s")).toEqual(short);
  });

  test("a new task moves the window on: the records before it go, the others stay", async () => {
    const memory = memoryStorage();
    const cache = new SessionCache(memory.storage);
    const before = conversation(CACHED_TASKS, 1);
    await cache.save("s", before);
    const written = memory.written();
    // Task 21 starts: the same objects, and its user message and task.
    const k = CACHED_TASKS;
    const next: CachedSession = {
      ...before,
      seq: 2,
      tasks: [...before.tasks, {...serverTask(2 * k + 1, "running", 2), number: k + 1}],
      messages: [...before.messages, message(2 * k + 1, "task 21")],
    };
    await cache.save("s", next);
    expect(memory.written()).toBe(written + 2);
    const window = latest(next, CACHED_TASKS);
    expect(memory.records.size).toBe(window.messages.length + window.richMessages.length + window.tasks.length);
    expect(await new SessionCache(memory.storage).load("s")).toEqual(window);
    // Saving goes on from there after a load.
    const reloaded = new SessionCache(memory.storage);
    const loaded = (await reloaded.load("s"))!;
    const now = memory.written();
    await reloaded.save("s", {...loaded, seq: 3, messages: [...loaded.messages, message(2 * k + 2, "reply 21")]});
    expect(memory.written()).toBe(now + 1);
    expect((await new SessionCache(memory.storage).load("s"))?.messages.at(-1)?.content).toBe("reply 21");
  });

  test("keeps fewer tasks when the latest hold more records than a server's cap", async () => {
    const memory = memoryStorage();
    const big = conversation(CACHED_TASKS);
    // The last task's steps fill most of the cap.
    const last = big.tasks.at(-1)!;
    const steps = Array.from({length: MAX_CACHED_RECORDS_PER_SERVER - 10}, (_, i) => ({...rich(`step${i}`, "x"), task_id: last.id}));
    const session = {...big, richMessages: [...big.richMessages, ...steps]};
    await new SessionCache(memory.storage).save("s", session);
    const loaded = (await new SessionCache(memory.storage).load("s"))!;
    expect(loaded.tasks.length).toBeLessThan(CACHED_TASKS);
    expect(loaded.tasks.at(-1)?.id).toBe(last.id);
    expect(memory.records.size).toBeLessThanOrEqual(MAX_CACHED_RECORDS_PER_SERVER);
  });

  test("doesn't cache a task bigger than a server's cap, and lets go of the cache", async () => {
    const memory = memoryStorage();
    const cache = new SessionCache(memory.storage);
    const small = conversation(2);
    await cache.save("s", small);
    const last = small.tasks.at(-1)!;
    const steps = Array.from({length: MAX_CACHED_RECORDS_PER_SERVER + 1}, (_, i) => ({...rich(`step${i}`, "x"), task_id: last.id}));
    await cache.save("s", {...small, seq: 2, richMessages: [...small.richMessages, ...steps]});
    expect(memory.metas.has("s")).toBe(false);
    expect(memory.records.size).toBe(0);
    // It caches again once it fits.
    await cache.save("s", {...small, seq: 3});
    expect((await new SessionCache(memory.storage).load("s"))?.seq).toBe(3);
  });

  test("a server that doesn't number its tasks is kept whole or not at all", async () => {
    const memory = memoryStorage();
    const all = conversation(30);
    const unnumbered = {...all, tasks: all.tasks.map((task) => ({...task, number: undefined}))};
    await new SessionCache(memory.storage).save("s", unnumbered);
    expect(await new SessionCache(memory.storage).load("s")).toEqual(unnumbered);
  });

  test("a save lets go of old caches and those beyond the cap, at most every interval", async () => {
    const memory = memoryStorage();
    let now = 1_000_000_000_000;
    const cache = new SessionCache(memory.storage, () => now);
    // The first save evicts; those within the interval after it don't.
    for (let i = 0; i < MAX_CACHED_SERVERS + 3; i++) {
      now += 10;
      await cache.save(`server-${i}`, session([message(0, `task ${i}`)], [], 1));
    }
    expect(memory.metas.size).toBe(MAX_CACHED_SERVERS + 3);
    now += EVICT_INTERVAL_MS;
    await cache.save("server-0", session([message(0, "task 0, again")], [], 2));
    const kept = [...memory.metas.keys()];
    expect(kept).toHaveLength(MAX_CACHED_SERVERS);
    expect(kept).toContain("server-0");
    expect(kept).not.toContain("server-1");
  });

  test("a cache of the earlier layout is dropped, not read", async () => {
    // Version 2 kept the whole conversation by places from 0, without
    // starts.
    const memory = memoryStorage();
    await new SessionCache(memory.storage).save("s", session([message(0, "task")], [], 3));
    const old: Partial<CacheMeta> = {...memory.metas.get("s")!};
    delete old.starts;
    memory.metas.set("s", old as CacheMeta);
    expect(await new SessionCache(memory.storage).load("s")).toBeNull();
    expect(memory.metas.has("s")).toBe(false);
    expect(memory.records.size).toBe(0);
  });

  test("a restored window paints as the conversation did and resumes from its point", async () => {
    const memory = memoryStorage();
    const all = conversation(40, 9);
    const window = latest(all, CACHED_TASKS);
    await new SessionCache(memory.storage).save("s", all);
    const loaded = (await new SessionCache(memory.storage).load("s"))!;
    const restored = conversationReducer(initialConversation, {type: "restore", cached: loaded});
    const expected = conversationReducer(initialConversation, {type: "restore", cached: window});
    expect(restored).toEqual(expected);
    expect(restored.synced).toEqual({epoch: "e1", seq: 9});
  });
});

describe("cachesToEvict", () => {
  const now = 2_000_000_000_000;
  test("lets go of caches not used for the TTL", () => {
    const caches = [
      {scope: "fresh", usedAt: now - 1000},
      {scope: "old", usedAt: now - CACHE_TTL_MS - 1},
      {scope: "broken", usedAt: Number.NaN},
    ];
    expect(cachesToEvict(caches, now, "fresh")).toEqual(["old", "broken"]);
  });

  test("keeps the most recently used up to the cap, the open server first", () => {
    const caches = Array.from({length: MAX_CACHED_SERVERS + 2}, (_, i) => ({scope: `s${i}`, usedAt: now - i * 1000}));
    // s0 is the newest; the open one is the oldest.
    const open = `s${MAX_CACHED_SERVERS + 1}`;
    expect(cachesToEvict(caches, now, open)).toEqual([`s${MAX_CACHED_SERVERS - 1}`, `s${MAX_CACHED_SERVERS}`]);
    expect(cachesToEvict(caches.slice(0, MAX_CACHED_SERVERS), now, "s0")).toEqual([]);
  });

  test("keeps a hub's instances: many small caches fit", () => {
    // A hub opens each instance as a server of its own.
    const caches = Array.from({length: 40}, (_, i) => ({scope: `https://hub.test/i/dev-${i}%3A3284`, usedAt: now - i * 1000, records: 200}));
    expect(cachesToEvict(caches, now, caches[0].scope)).toEqual([]);
  });

  test("lets go of the least recently used past the records' budget", () => {
    const big = MAX_CACHED_RECORDS_PER_SERVER;
    const fill = MAX_CACHED_RECORDS / big - 1;
    const caches = [
      {scope: "open", usedAt: now - 9000, records: big},
      ...Array.from({length: fill}, (_, i) => ({scope: `big-${i}`, usedAt: now - 1000 - i, records: big})),
      {scope: "newer", usedAt: now - 2000, records: 10},
      {scope: "older", usedAt: now - 3000, records: 1},
    ];
    expect(cachesToEvict(caches, now, "open")).toEqual(["newer", "older"]);
  });

  test("lets go of a cache bigger than a server's cap, the open one's too", () => {
    const caches = [
      {scope: "open", usedAt: now, records: MAX_CACHED_RECORDS_PER_SERVER + 1},
      {scope: "huge", usedAt: now, records: MAX_CACHED_RECORDS_PER_SERVER * 2},
      {scope: "s", usedAt: now, records: 1},
    ];
    expect(cachesToEvict(caches, now, "open")).toEqual(["open", "huge"]);
  });
});

describe("recentWindow", () => {
  // The window as it was found before the single pass: try the latest
  // CACHED_TASKS tasks, then one fewer, until they fit.
  function reference(session: CachedSession): CachedSession | null {
    const size = (s: CachedSession) => s.messages.length + s.richMessages.length + s.requests.length + s.tasks.length;
    const {tasks} = session;
    for (let keep = Math.min(tasks.length, CACHED_TASKS); keep > 0; keep--) {
      if (keep === tasks.length) {
        if (size(session) <= MAX_CACHED_RECORDS_PER_SERVER) return session;
        continue;
      }
      const first = tasks[tasks.length - keep];
      const since = Date.parse(first.started_at);
      const recent = {
        ...session,
        tasks: tasks.filter((task) => task.id >= first.id),
        messages: session.messages.filter((message) => message.id >= first.id),
        richMessages: session.richMessages.filter((message) =>
          message.task_id !== undefined ? message.task_id >= first.id : Date.parse(message.timestamp) >= since,
        ),
      };
      if (size(recent) <= MAX_CACHED_RECORDS_PER_SERVER) return recent;
    }
    return null;
  }

  // A conversation of n tasks with random sizes, some rich messages
  // without a task, and some requests.
  function randomSession(seed: number, n: number, perTask: number): CachedSession {
    let state = seed;
    const random = () => ((state = (state * 1103515245 + 12345) % 2 ** 31) / 2 ** 31);
    const messages: Message[] = [];
    const richMessages: RichMessage[] = [];
    const tasks: ServerTask[] = [];
    const at = (minute: number) => new Date(Date.UTC(2026, 11, 1, 0, minute)).toISOString();
    let minute = 0;
    // A rich message before the first task.
    richMessages.push({message_id: "pre", role: "assistant", content: [], timestamp: at(minute++)} as RichMessage);
    for (let i = 0; i < n; i++) {
      const id = messages.length;
      const started = minute++;
      messages.push({id, role: "user", content: `t${i}`, time: at(started)} as Message);
      tasks.push({id, number: i + 1, status: "completed", started_at: at(started)} as unknown as ServerTask);
      const count = Math.floor(random() * perTask);
      for (let j = 0; j < count; j++) {
        const withTask = random() < 0.8;
        richMessages.push({message_id: `r${i}-${j}`, role: "assistant", content: [], timestamp: at(minute++), ...(withTask ? {task_id: id} : {})} as RichMessage);
      }
      messages.push({id: id + 1, role: "agent", content: "ok", time: at(minute++)} as Message);
    }
    return {epoch: "e", seq: 1, messages, richMessages, requests: [], tasks};
  }

  test("keeps what trying fewer tasks one at a time kept", () => {
    const perTask = [1, 50, 400, 900, 1500, 11_000];
    for (let seed = 1; seed <= 6; seed++) {
      for (const n of [1, 2, 5, CACHED_TASKS, CACHED_TASKS + 1, 30]) {
        const session = randomSession(seed, n, perTask[seed % perTask.length]);
        const got = recentWindow(session);
        const want = reference(session);
        expect(got === null).toBe(want === null);
        if (got && want) {
          expect(got.tasks.map((task) => task.id)).toEqual(want.tasks.map((task) => task.id));
          expect(got.messages.length).toBe(want.messages.length);
          expect(got.richMessages.map((message) => message.message_id)).toEqual(want.richMessages.map((message) => message.message_id));
        }
      }
    }
    // A second on its own, over the default 5 s on a busy machine.
  }, 30_000);
});
