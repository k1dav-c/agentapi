// The parts of the page that load on demand (import()), for a page that
// stayed open while its server was updated: the build's files are named by
// their content, so the new build no longer has the old page's. Loading
// one then fails however often it is tried, and only the new page helps.

import {appVersion, buildChanged} from "./app-version";

// RELOADED_KEY keeps, for the tab, the build the page last reloaded
// itself for: once for each, so a page that comes back old (from a cache)
// doesn't reload forever.
const RELOADED_KEY = "agentapi.chat.reloaded-for";

// STALE_EVENT is sent on the window when the page is of an old build but
// something typed would be lost: StalePageNotice offers the reload.
export const STALE_EVENT = "agentapi-stale-page";

export interface PageHost {
  // loaded is the build the page came with, and serving reads the one its
  // server has now; "" for unknown.
  loaded: string;
  serving: () => Promise<string>;
  storage: () => Pick<Storage, "getItem" | "setItem">;
  typed: () => boolean;
  reload: () => void;
  offer: () => void;
}

// What fills a page: fields whose text is kept over a reload say so.
const FIELDS = 'textarea:not([data-draft-kept]), input:not([type]), input[type="text"], input[type="password"], input[type="email"], input[type="url"]';

// hasUnsentText says whether something typed in the page, or in a frame of
// it, would be lost with a reload.
export function hasUnsentText(doc: Document): boolean {
  for (const field of doc.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>(FIELDS)) {
    if (!field.readOnly && !field.disabled && field.value.trim() !== "") return true;
  }
  for (const frame of doc.querySelectorAll("iframe")) {
    try {
      if (frame.contentDocument && hasUnsentText(frame.contentDocument)) return true;
    } catch {
      // Another origin's: a reload of this page loses what it can't see.
    }
  }
  return false;
}

async function servingVersion(): Promise<string> {
  const response = await fetch(window.location.href.split("#")[0], {cache: "no-store"});
  if (!response.ok) return "";
  return appVersion(new DOMParser().parseFromString(await response.text(), "text/html"));
}

const browserHost = (): PageHost => ({
  loaded: appVersion(),
  serving: servingVersion,
  storage: () => window.sessionStorage,
  typed: () => hasUnsentText(document),
  reload: () => window.location.reload(),
  offer: () => window.dispatchEvent(new Event(STALE_EVENT)),
});

// replaceStalePage reloads the page when its server has another build than
// the one it came with, or offers to when that would lose something typed.
// It says whether the page is reloading; not when the server can't be
// reached, or has the same build: a reload wouldn't help.
export async function replaceStalePage(host: PageHost = browserHost()): Promise<boolean> {
  const serving = await host.serving().catch(() => "");
  if (!buildChanged(host.loaded, serving)) return false;
  let reloaded = true;
  try {
    const storage = host.storage();
    reloaded = storage.getItem(RELOADED_KEY) === serving;
    if (!reloaded && !host.typed()) {
      storage.setItem(RELOADED_KEY, serving);
      host.reload();
      return true;
    }
  } catch {
    // Without storage it can't tell whether it reloaded already.
  }
  host.offer();
  return false;
}

let checking: Promise<boolean> | undefined;

// loadPart loads a part of the page with load (an import()). When that
// fails because the page is of an old build, the page reloads, and the
// part stays loading until it does; else the error is the caller's.
export async function loadPart<T>(load: () => Promise<T>, replace: () => Promise<boolean> = replaceStalePage): Promise<T> {
  try {
    return await load();
  } catch (error) {
    // Several parts failing at once check once.
    checking ??= replace().finally(() => {
      checking = undefined;
    });
    if (await checking) return new Promise<T>(() => {});
    throw error;
  }
}
