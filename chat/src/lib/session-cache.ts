// Client-side cache of the conversation, so reopening the chat shows the
// transcript at once and only asks the server for what changed since.
//
// IndexedDB rather than localStorage: long sessions exceed localStorage's
// ~5 MB quota, and localStorage reads block the page while they parse.
//
// Only the recent part of the conversation is kept: the latest
// CACHED_TASKS tasks, as the server's full replay holds them, with their
// messages and rich messages, and fewer when they hold more than
// MAX_CACHED_RECORDS_PER_SERVER records. Earlier tasks the user reads
// (lib/history.ts) aren't kept: the chat reads them again when asked.
//
// Each message is a record of its own, by its place in its list, and a
// save writes only the records whose message changed since the last save
// (the chat keeps a message's object until it changes): a streaming turn
// rewrites its last messages, not the whole transcript. A place is
// counted from the start of the list the cache began with (CacheMeta's
// starts), so the kept part moving on by a task drops the records before
// it and writes none of the others again. A cache not used for
// CACHE_TTL_MS goes, and so do the least recently used beyond
// MAX_CACHED_SERVERS or MAX_CACHED_RECORDS records in all, checked when a
// cache is loaded and at most every EVICT_INTERVAL_MS on save. Each server
// has one cached conversation, which a new one (another epoch) replaces. A
// hub opens each of its instances as a server of its own (/i/<id>), so the
// cap on servers is high, and the records keep the total bounded.

import {normalizeRichMessage, richMessageTime, type Message, type RichMessage, type RichMessagePayload} from "./conversation";
import {normalizeRequest, type NativeRequest, type RequestPayload} from "./native-requests";
import {normalizeTask, type ServerTask} from "./server-tasks";
import type {components} from "./api-schema";

export interface CachedSession {
  // Server conversation state the cache belongs to (session_sync.epoch).
  epoch: string;
  // Highest change sequence applied; sent back as /events?since=.
  seq: number;
  messages: Message[];
  richMessages: RichMessage[];
  // Requests the agent made.
  requests: NativeRequest[];
  // The tasks as the server derives them; none from servers that don't.
  tasks: ServerTask[];
}

// How long a cache is kept after it was last used (loaded or saved).
export const CACHE_TTL_MS = 14 * 24 * 60 * 60 * 1000;
// How many servers' conversations are kept, the most recently used, and
// how many records (messages, rich messages, requests, tasks) all of them
// may hold.
export const MAX_CACHED_SERVERS = 100;
export const MAX_CACHED_RECORDS = 50_000;
// How many records one server's conversation may hold: a save keeps fewer
// tasks than CACHED_TASKS to stay within it, and a cache bigger than it
// goes, the open server's too.
export const MAX_CACHED_RECORDS_PER_SERVER = 10_000;
// How many of the latest tasks a save keeps: as many as the server's full
// /events replay holds (the latest 20 tasks, docs/api.md), so a restored
// cache paints what a connection would and the earlier ones load the same
// way after either (GET /tasks, /messages, /rich-messages with before=).
export const CACHED_TASKS = 20;
// Minimum time between the evictions a save runs.
export const EVICT_INTERVAL_MS = 60 * 1000;

const KINDS = ["messages", "richMessages", "requests", "tasks"] as const;
type Kind = (typeof KINDS)[number];
type Lists = Record<Kind, readonly unknown[]>;
type Counts = Record<Kind, number>;

// What is kept of a server's cache besides its records.
export interface CacheMeta {
  epoch: string;
  seq: number;
  // When the cache was last loaded or saved.
  usedAt: number;
  // How many records of each kind there are.
  counts: Counts;
  // The place of the first record of each kind: the records of a kind are
  // at starts[kind] to starts[kind] + counts[kind] - 1. A cache without
  // them (written before the chat kept only the recent tasks) isn't read.
  starts: Counts;
  // Who wrote the records last (a page, and its write): a page that didn't
  // can't know what the records hold, and writes them all.
  writer: string;
}

// A change to a server's cache: its meta, and the records to put. Records
// outside meta.starts and meta.counts go.
export interface CacheWrite {
  meta: CacheMeta;
  put: {kind: Kind; index: number; value: unknown}[];
}

// Where the caches are kept: IndexedDB, which tests replace.
export interface CacheStorage {
  // The meta of scope and its records of each kind, in the order of their
  // places.
  read(scope: string): Promise<{meta: CacheMeta; records: Lists} | null>;
  // Applies what change returns for the meta it finds, at once (in one
  // transaction); null changes nothing.
  update(scope: string, change: (meta: CacheMeta | undefined) => CacheWrite | null): Promise<void>;
  list(): Promise<{scope: string; meta: CacheMeta}[]>;
  remove(scopes: string[]): Promise<void>;
}

// What a page last read or wrote for a server: its lists, by object, and
// its meta.
interface Saved {
  lists: Lists;
  meta: CacheMeta;
}

// SessionCache keeps the conversations of servers in a storage.
export class SessionCache {
  private saved = new Map<string, Saved>();
  // The servers whose conversation is too big to cache, and whose cache
  // went for it.
  private tooBig = new Set<string>();
  private writes = 0;
  private lastEvict = -Infinity;
  private readonly page = Math.random().toString(36).slice(2);

  constructor(
    private readonly storage: CacheStorage,
    private readonly now: () => number = Date.now,
  ) {}

  // Loads the cached session of scope, or null when there is none. It also
  // marks the cache used, and lets go of those of other servers that expired
  // or are the least recently used beyond the cap.
  async load(scope: string): Promise<CachedSession | null> {
    const stored = await this.storage.read(scope);
    if (!stored) return null;
    const {meta, records} = stored;
    // A cache of an earlier layout may hold the whole conversation, by
    // other places: it goes, and the next connection reads the
    // conversation from the server.
    if (!KINDS.every((kind) => Number.isInteger(meta.starts?.[kind]))) {
      await this.clear(scope);
      return null;
    }
    const session = parseCachedSession({...meta, ...records});
    if (!session) return null;
    // A cache written before the chat kept a kind (the tasks) can't say
    // what of it the watermark covers: the next connection gets it all.
    if (KINDS.some((kind) => typeof meta.counts[kind] !== "number" || records[kind].length !== meta.counts[kind])) return null;
    // What the page holds is what the records hold, unless some had to go.
    if (KINDS.every((kind) => session[kind].length === records[kind].length)) {
      this.saved.set(scope, {lists: listsOf(session), meta});
    }
    const usedAt = this.now();
    this.lastEvict = usedAt;
    void this.storage
      .update(scope, (current) => (current ? {meta: {...current, usedAt}, put: []} : null))
      .then(() => this.evict(scope))
      .catch(() => undefined);
    return session;
  }

  // Saves the recent part of session for scope (recentWindow): only the
  // records whose message isn't the object this page last saved or loaded
  // there, and nothing when nothing changed. A page that didn't write the
  // records last writes them all. A conversation whose recent part is too
  // big to keep isn't cached.
  async save(scope: string, session: CachedSession): Promise<void> {
    const recent = recentWindow(session);
    if (!recent) {
      if (!this.tooBig.has(scope)) {
        this.tooBig.add(scope);
        await this.clear(scope);
      }
      return;
    }
    this.tooBig.delete(scope);
    const lists = listsOf(recent);
    const saved = this.saved.get(scope);
    if (
      saved &&
      saved.meta.epoch === recent.epoch &&
      saved.meta.seq === recent.seq &&
      KINDS.every((kind) => sameItems(saved.lists[kind], lists[kind]))
    ) {
      return;
    }
    const usedAt = this.now();
    const counts = countsOf(lists);
    const writer = `${this.page}:${++this.writes}`;
    const written: {meta?: CacheMeta} = {};
    await this.storage.update(scope, (current) => {
      // What the records hold, when this page wrote them last.
      const previous = saved && current?.writer === saved.meta.writer ? saved : undefined;
      const starts = {} as Counts;
      const put: CacheWrite["put"] = [];
      for (const kind of KINDS) {
        const list = lists[kind];
        // How far the list moved on since the last save: where its first
        // item was then, if it was there.
        const moved = previous && list.length > 0 ? previous.lists[kind].indexOf(list[0]) : -1;
        starts[kind] = previous && moved >= 0 ? previous.meta.starts[kind] + moved : 0;
        list.forEach((value, index) => {
          if (!previous || moved < 0 || value !== previous.lists[kind][index + moved]) put.push({kind, index: starts[kind] + index, value});
        });
      }
      written.meta = {epoch: recent.epoch, seq: recent.seq, usedAt, counts, starts, writer};
      return {meta: written.meta, put};
    });
    if (written.meta) this.saved.set(scope, {lists, meta: written.meta});
    if (usedAt - this.lastEvict >= EVICT_INTERVAL_MS) {
      this.lastEvict = usedAt;
      await this.evict(scope).catch(() => undefined);
    }
  }

  async clear(scope: string): Promise<void> {
    this.saved.delete(scope);
    await this.storage.remove([scope]);
  }

  private async evict(current: string): Promise<void> {
    const caches = (await this.storage.list()).map(({scope, meta}) => ({scope, usedAt: meta.usedAt, records: recordCount(meta)}));
    const gone = cachesToEvict(caches, this.now(), current);
    if (gone.length === 0) return;
    for (const scope of gone) this.saved.delete(scope);
    await this.storage.remove(gone);
  }
}

// recentWindow returns the part of session a save keeps: the latest
// CACHED_TASKS tasks with their messages and rich messages, fewer when
// those hold more than MAX_CACHED_RECORDS_PER_SERVER records, and the
// requests. It returns session itself when all of it is kept, and null
// when no part fits. A server that doesn't number its tasks (one before
// the pages) sends the whole conversation and pages none of it back, so
// all of it is kept or none.
export function recentWindow(session: CachedSession): CachedSession | null {
  const {tasks} = session;
  const pages = tasks.length > 0 && tasks.every((task) => typeof task.number === "number");
  if (!pages) return fits(session) ? session : null;
  if (fits(session) && tasks.length <= CACHED_TASKS) return session;
  const keep = tasksThatFit(session);
  if (keep === 0) return null;
  return keep === tasks.length ? session : fromTask(session, tasks[tasks.length - keep]);
}

// tasksThatFit returns how many of session's latest tasks, up to
// CACHED_TASKS and fewer than all of them, fromTask keeps within
// MAX_CACHED_RECORDS_PER_SERVER records: 0 when not even the latest one
// fits. One pass over the lists counts, for each message, the fewest of
// the latest tasks that hold it.
function tasksThatFit(session: CachedSession): number {
  const {tasks} = session;
  // The candidate first tasks, oldest first; all of them would be the
  // whole session, which the caller checks.
  const most = Math.min(tasks.length - 1, CACHED_TASKS);
  if (most <= 0) return 0;
  const firsts = tasks.slice(tasks.length - most);
  const ids = firsts.map((task) => task.id);
  const starts = firsts.map((task) => Date.parse(task.started_at));
  // added[k] counts the records kept from k of the latest tasks on.
  const added = new Array<number>(most + 1).fill(0);
  const add = (thresholds: number[], value: number) => {
    const index = lastAtMost(thresholds, value);
    if (index >= 0) added[most - index]++;
  };
  for (const task of firsts) add(ids, task.id);
  for (const message of session.messages) add(ids, message.id);
  for (const message of session.richMessages) {
    if (message.task_id !== undefined) add(ids, message.task_id);
    else add(starts, richMessageTime(message));
  }
  let records = session.requests.length;
  let keep = 0;
  for (let k = 1; k <= most; k++) {
    records += added[k];
    if (records > MAX_CACHED_RECORDS_PER_SERVER) break;
    keep = k;
  }
  return keep;
}

// lastAtMost returns the index of the last of sorted that is at most
// value, -1 when none is.
function lastAtMost(sorted: number[], value: number): number {
  let low = 0;
  let high = sorted.length;
  while (low < high) {
    const middle = (low + high) >> 1;
    if (sorted[middle] <= value) low = middle + 1;
    else high = middle;
  }
  return low - 1;
}

// fits says whether session's records are few enough to cache.
function fits(session: CachedSession): boolean {
  return recordCount({counts: countsOf(listsOf(session))}) <= MAX_CACHED_RECORDS_PER_SERVER;
}

// fromTask returns session from first on: the tasks from it, the messages
// from its user's message, and the rich messages of those tasks. A rich
// message without a task (from before the first, or a server that doesn't
// say) is kept when it came after the task started.
function fromTask(session: CachedSession, first: ServerTask): CachedSession {
  const since = Date.parse(first.started_at);
  return {
    ...session,
    tasks: session.tasks.filter((task) => task.id >= first.id),
    messages: session.messages.filter((message) => message.id >= first.id),
    richMessages: session.richMessages.filter((message) =>
      message.task_id !== undefined ? message.task_id >= first.id : richMessageTime(message) >= since,
    ),
  };
}

// recordCount is how many records meta's cache holds.
function recordCount(meta: Pick<CacheMeta, "counts">): number {
  return KINDS.reduce((sum, kind) => sum + (Number(meta.counts?.[kind]) || 0), 0);
}

function countsOf(lists: Lists): Counts {
  return {messages: lists.messages.length, richMessages: lists.richMessages.length, requests: lists.requests.length, tasks: lists.tasks.length};
}

// cachesToEvict returns the caches to let go of: those not used for
// CACHE_TTL_MS or holding more than MAX_CACHED_RECORDS_PER_SERVER records,
// and the least recently used beyond MAX_CACHED_SERVERS or past
// MAX_CACHED_RECORDS records in all. The cache of current, the server open
// now, counts first, and stays unless it is too big.
export function cachesToEvict(caches: {scope: string; usedAt: number; records?: number}[], now: number, current: string): string[] {
  const fresh = (usedAt: number) => now - usedAt < CACHE_TTL_MS;
  const withinCap = (cache: {records?: number}) => (cache.records ?? 0) <= MAX_CACHED_RECORDS_PER_SERVER;
  const gone = caches.filter((cache) => !withinCap(cache)).map(({scope}) => scope);
  const kept = caches.filter(withinCap);
  const open = kept.filter((cache) => cache.scope === current);
  let servers = open.length;
  let records = open.reduce((sum, cache) => sum + (cache.records ?? 0), 0);
  const others = kept.filter(({scope}) => scope !== current);
  gone.push(...others.filter((cache) => !fresh(cache.usedAt)).map(({scope}) => scope));
  for (const cache of others.filter((cache) => fresh(cache.usedAt)).sort((a, b) => b.usedAt - a.usedAt)) {
    const size = cache.records ?? 0;
    if (servers < MAX_CACHED_SERVERS && records + size <= MAX_CACHED_RECORDS) {
      servers++;
      records += size;
    } else {
      gone.push(cache.scope);
    }
  }
  return gone;
}

// parseCachedSession checks what the cache held, and normalizes it as the
// events are normalized when they arrive: a cache can hold a rich message
// with null content, which the transcript can't show.
export function parseCachedSession(value: unknown): CachedSession | null {
  if (!value || typeof value !== "object") return null;
  const session = value as Partial<Record<keyof CachedSession, unknown>>;
  if (typeof session.epoch !== "string" || typeof session.seq !== "number" || !Array.isArray(session.messages)) return null;
  return {
    epoch: session.epoch,
    seq: session.seq,
    messages: items<Message>(session.messages),
    richMessages: items<RichMessagePayload>(session.richMessages).map(normalizeRichMessage),
    requests: items<RequestPayload>(session.requests).map(normalizeRequest),
    tasks: items<components["schemas"]["Task"]>(session.tasks).map(normalizeTask),
  };
}

function listsOf(session: CachedSession): Lists {
  return {messages: session.messages, richMessages: session.richMessages, requests: session.requests, tasks: session.tasks};
}

// The objects in list, or none when it isn't one.
function items<T>(list: unknown): T[] {
  return Array.isArray(list) ? list.filter((item): item is T => typeof item === "object" && item !== null) : [];
}

function sameItems(a: readonly unknown[], b: readonly unknown[]): boolean {
  return a.length === b.length && a.every((item, i) => item === b[i]);
}

const DB_NAME = "agentapi-chat";
// Version 1 kept a server's whole conversation in one record of
// "sessions", written again on every save; version 2 kept all of it a
// record per message, by its place from 0.
const DB_VERSION = 3;
const META = "sessions";
const RECORDS = "records";

function openDb(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(DB_NAME, DB_VERSION);
    request.onupgradeneeded = () => {
      const db = request.result;
      // The caches of earlier versions go: the next connection reads the
      // conversation from the server.
      for (const store of [META, RECORDS]) if (db.objectStoreNames.contains(store)) db.deleteObjectStore(store);
      db.createObjectStore(META);
      db.createObjectStore(RECORDS);
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

// Runs run in a transaction over both stores, and resolves with what it
// passes to done once the transaction completed.
function transact<T>(mode: IDBTransactionMode, run: (meta: IDBObjectStore, records: IDBObjectStore, done: (value: T) => void) => void): Promise<T> {
  return openDb().then((db) => new Promise<T>((resolve, reject) => {
    const tx = db.transaction([META, RECORDS], mode);
    let result: T;
    run(tx.objectStore(META), tx.objectStore(RECORDS), (value) => (result = value));
    tx.oncomplete = () => {
      db.close();
      resolve(result);
    };
    tx.onabort = tx.onerror = () => {
      db.close();
      reject(tx.error);
    };
  }));
}

// The records of scope: of one kind, all or those before or from a
// place, or all of them.
const kindRange = (scope: string, kind: Kind) => IDBKeyRange.bound([scope, kind, -Infinity], [scope, kind, Infinity]);
const kindBefore = (scope: string, kind: Kind, place: number) => IDBKeyRange.bound([scope, kind, -Infinity], [scope, kind, place], false, true);
const kindFrom = (scope: string, kind: Kind, place: number) => IDBKeyRange.bound([scope, kind, place], [scope, kind, Infinity]);
const scopeRange = (scope: string) => IDBKeyRange.bound([scope], [scope, []]);

const indexedDBStorage: CacheStorage = {
  read: (scope) =>
    transact("readonly", (meta, records, done) => {
      const lists: Partial<Lists> = {};
      meta.get(scope).onsuccess = (event) => {
        const found = (event.target as IDBRequest<CacheMeta | undefined>).result;
        if (!found) return done(null);
        for (const kind of KINDS) {
          records.getAll(kindRange(scope, kind)).onsuccess = (got) => {
            lists[kind] = (got.target as IDBRequest<unknown[]>).result;
            if (KINDS.every((each) => lists[each])) done({meta: found, records: lists as Lists});
          };
        }
      };
    }),
  update: (scope, change) =>
    transact<void>("readwrite", (meta, records) => {
      meta.get(scope).onsuccess = (event) => {
        const write = change((event.target as IDBRequest<CacheMeta | undefined>).result);
        if (!write) return;
        for (const kind of KINDS) {
          const start = write.meta.starts[kind];
          records.delete(kindBefore(scope, kind, start));
          records.delete(kindFrom(scope, kind, start + write.meta.counts[kind]));
        }
        for (const {kind, index, value} of write.put) records.put(value, [scope, kind, index]);
        meta.put(write.meta, scope);
      };
    }),
  list: () =>
    transact("readonly", (meta, _records, done) => {
      const keys = meta.getAllKeys();
      const values = meta.getAll();
      values.onsuccess = () => done(values.result.map((value, i) => ({scope: String(keys.result[i]), meta: value as CacheMeta})));
    }),
  remove: (scopes) =>
    transact<void>("readwrite", (meta, records) => {
      for (const scope of scopes) {
        meta.delete(scope);
        records.delete(scopeRange(scope));
      }
    }),
};

const browserCache = new SessionCache(indexedDBStorage);

// Loads the cached session for key, or null when there is none or storage is
// unavailable (private mode, blocked site data). Never throws.
export async function loadSession(key: string): Promise<CachedSession | null> {
  try {
    if (typeof indexedDB === "undefined") return null;
    return await browserCache.load(key);
  } catch {
    return null;
  }
}

export async function saveSession(key: string, session: CachedSession): Promise<void> {
  try {
    if (typeof indexedDB === "undefined") return;
    await browserCache.save(key, session);
  } catch {
    // The cache only speeds up the next load; losing it is harmless.
  }
}

export async function clearSession(key: string): Promise<void> {
  try {
    if (typeof indexedDB === "undefined") return;
    await browserCache.clear(key);
  } catch {
    // See saveSession.
  }
}
