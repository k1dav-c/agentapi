// The insights a page records: which features it used and where it got
// stuck, as events of the vocabulary (lib/insights.Vocabulary, which make
// gen exports as insightsVocabulary). Each event is a name and a few small
// enums (device, framed, variant, result, error code), never text: no
// prompt, message, file name, path, repository, title, address or token.
//
// track queues an event; the queue goes to the page's own server every
// 30 s and when the page is hidden (pagehide, with sendBeacon): the chat
// to its instance (POST /insights, through the hub's proxy when framed),
// the hub's page to the hub (POST /api/insights). There is no ID of the
// browser or the user. A server that answers enabled: false (no hub, or
// the hub's insights off) turns the tracker off for the page's life, and
// the hub's stream says so for the hub's page (setInsightsEnabled).

import {insightsVocabulary, type components} from "./hub-schema";

type Vocabulary = typeof insightsVocabulary;
type Schemas = components["schemas"];

// InsightsSurface is the page that sends: the chat or the hub's.
export type InsightsSurface = "chat" | "hub";

// InsightsName is an event a surface sends.
export type InsightsName<S extends InsightsSurface = InsightsSurface> = {
  [N in keyof Vocabulary]: S extends Vocabulary[N]["surfaces"][number] ? N : never;
}[keyof Vocabulary];

// InsightsProps are what an event may carry besides its name: only what
// its definition allows.
export type InsightsProps<N extends keyof Vocabulary> = {
  variant?: Vocabulary[N]["variants"][number];
  result?: Vocabulary[N]["results"][number];
  error?: Vocabulary[N]["errors"] extends true ? Schemas["InsightsErrorCode"] : never;
  agent?: Schemas["InsightsAgent"];
};

// InsightsEvent is an event as the servers take it.
export type InsightsEvent = Schemas["InsightsPost"]["events"][number];

// The flush's interval, and the most events a POST carries (the servers'
// limit).
export const flushEveryMs = 30_000;
export const maxEventsPerPost = 200;
// The most events kept while the server doesn't answer.
const maxQueued = 1000;

// InsightsTransport sends the events: post answers whether the server
// keeps them (false turns the tracker off); beacon sends them as the page
// goes, without an answer.
export interface InsightsTransport {
  post: (events: InsightsEvent[]) => Promise<{enabled: boolean}>;
  beacon: (events: InsightsEvent[]) => boolean;
}

// Tracker queues a page's events and sends them.
export class Tracker {
  private queue: InsightsEvent[] = [];
  private enabled = true;
  private timer: ReturnType<typeof setInterval> | undefined;
  private sending = false;

  constructor(
    readonly surface: InsightsSurface,
    private readonly transport: InsightsTransport,
    private readonly context: () => {device?: Schemas["InsightsDevice"]; framed?: boolean} = pageContext,
  ) {}

  // start sends the queue every flushEveryMs and on pagehide; the
  // returned function stops it.
  start(): () => void {
    this.timer = setInterval(() => void this.flush(), flushEveryMs);
    const hidden = () => this.flushOnHide();
    const visibility = () => {
      if (document.visibilityState === "hidden") hidden();
    };
    window.addEventListener("pagehide", hidden);
    document.addEventListener("visibilitychange", visibility);
    return () => {
      clearInterval(this.timer);
      window.removeEventListener("pagehide", hidden);
      document.removeEventListener("visibilitychange", visibility);
    };
  }

  // track queues name with props, while the tracker is on.
  track(name: keyof Vocabulary, props: Partial<Omit<InsightsEvent, "name">> = {}) {
    if (!this.enabled) return;
    const {device, framed} = this.context();
    const event: InsightsEvent = {name, ...props};
    if (device) event.device = device;
    if (this.surface === "chat" && framed !== undefined) event.framed = framed;
    this.queue.push(event);
    if (this.queue.length > maxQueued) this.queue.splice(0, this.queue.length - maxQueued);
  }

  // setEnabled turns the tracker on or off; off drops the queue.
  setEnabled(enabled: boolean) {
    this.enabled = enabled;
    if (!enabled) this.queue = [];
  }

  get isEnabled(): boolean {
    return this.enabled;
  }

  get pending(): number {
    return this.queue.length;
  }

  // flush posts the queue; one the server didn't take stays for the next.
  async flush(): Promise<void> {
    if (this.sending || !this.enabled || this.queue.length === 0) return;
    const batch = this.queue.splice(0, maxEventsPerPost);
    this.sending = true;
    try {
      const {enabled} = await this.transport.post(batch);
      if (!enabled) this.setEnabled(false);
    } catch (error) {
      const status = (error as {status?: number}).status;
      if (status === 403 || status === 404 || status === 405 || status === 410) {
        // A server without insights (an older one), or one that won't take
        // them from this page: stop sending to it.
        this.setEnabled(false);
      } else if (status !== 400) {
        // Unanswered, or a server error: tried again with the next flush.
        // A refusal (400) wouldn't pass next time either, and is dropped.
        this.queue.unshift(...batch);
      }
    } finally {
      this.sending = false;
    }
  }

  // flushOnHide hands the queue to sendBeacon, which outlives the page.
  flushOnHide() {
    if (!this.enabled) return;
    while (this.queue.length > 0) {
      const batch = this.queue.slice(0, maxEventsPerPost);
      if (!this.transport.beacon(batch)) return;
      this.queue.splice(0, batch.length);
    }
  }
}

// pageContext is the device the page runs on and whether it is in a
// frame (the hub's).
export function pageContext(): {device?: Schemas["InsightsDevice"]; framed?: boolean} {
  if (typeof window === "undefined") return {};
  const phone = window.matchMedia?.("(max-width: 767px), (pointer: coarse)").matches ?? false;
  let framed = false;
  try {
    framed = window.self !== window.top;
  } catch {
    framed = true;
  }
  return {device: phone ? "phone" : "desktop", framed};
}

// clientHint is X-Tendyard-Client of an answer to a request: the device
// and the frame, for the instance's request.wait.
export function clientHint(): string | undefined {
  const {device, framed} = pageContext();
  if (!device) return undefined;
  return `${device},${framed ? "framed" : "standalone"}`;
}

// httpTransport posts to url with fetcher (credentials of the page's own
// origin) and beacons there.
export function httpTransport(url: string, fetcher: (url: string, init: RequestInit) => Promise<Response> = fetch): InsightsTransport {
  return {
    async post(events) {
      const response = await fetcher(url, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({events}),
        credentials: "same-origin",
        keepalive: true,
      });
      if (!response.ok) throw Object.assign(new Error(`insights: ${response.status}`), {status: response.status});
      return (await response.json()) as {enabled: boolean};
    },
    beacon(events) {
      if (typeof navigator === "undefined" || !navigator.sendBeacon) return false;
      return navigator.sendBeacon(url, new Blob([JSON.stringify({events})], {type: "application/json"}));
    },
  };
}

// The page's tracker: none until a page starts one (startInsights), and
// track does nothing meanwhile (and in tests).
let current: Tracker | undefined;

// startInsights starts the page's tracker, sending to url; the returned
// function stops it, with what it holds sent by beacon.
export function startInsights(surface: InsightsSurface, url: string, fetcher?: (url: string, init: RequestInit) => Promise<Response>): () => void {
  const tracker = new Tracker(surface, httpTransport(url, fetcher));
  current = tracker;
  const stop = tracker.start();
  return () => {
    stop();
    tracker.flushOnHide();
    if (current === tracker) current = undefined;
  };
}

// setTracker replaces the page's tracker, for tests; undefined removes it.
export function setTracker(tracker: Tracker | undefined) {
  current = tracker;
}

// setInsightsEnabled turns the page's tracker on or off, as the hub's
// stream says.
export function setInsightsEnabled(enabled: boolean) {
  current?.setEnabled(enabled);
}

// track records that the page used name, with props of its definition:
// typed from the vocabulary, so an event or a property outside it doesn't
// compile.
export function track<N extends InsightsName>(name: N, props?: InsightsProps<N>) {
  current?.track(name, props as Partial<Omit<InsightsEvent, "name">>);
}

// trackError records an error the page showed, by code.
export function trackError(error: Schemas["InsightsErrorCode"], variant: "toast" | "banner" = "toast") {
  track("error.shown", {error, variant});
}

// errorCode is the code of a failed call by its status (ApiError's): 0
// unanswered, 401, 409, 413, 4xx, 5xx.
export function errorCode(status: number | undefined): Schemas["InsightsErrorCode"] {
  if (status === undefined) return "other";
  if (status === 0) return "network";
  if (status === 401) return "not_signed_in";
  if (status === 409) return "conflict";
  if (status === 413) return "too_large";
  if (status >= 500) return "server";
  if (status >= 400) return "refused";
  return "other";
}

// statusOf is the status of a failed call, if it has one.
// A fetch that got no answer at all (a TypeError) counts as 0, unanswered.
export function statusOf(error: unknown): number | undefined {
  const status = (error as {status?: unknown} | null)?.status;
  if (typeof status === "number") return status;
  return error instanceof TypeError ? 0 : undefined;
}
