// The subscription accounts' usage limits, as the hub keeps them (GET
// /api/accounts/limits and GET /api/accounts/limits/{id}): each account's
// windows now, in the order to show them, and each window's samples as a
// line over the days asked for.

import type {HubWire} from "./hub";
import {hubCall} from "./hub-api";
import type {Fetcher} from "./http";
import {usageTone, type UsageTone} from "./usage";

export type AccountLimits = HubWire["AccountLimits"];
export type AccountLimitWindow = HubWire["AccountLimitWindow"];
export type AccountLimitHistory = HubWire["AccountLimitHistory"];
export type AccountLimitPoint = HubWire["AccountLimitPoint"];

// HISTORY_DAYS is how many days a window's line covers.
export const HISTORY_DAYS = 14;

// fetchAccountLimits reads the accounts and their windows now; it throws
// ApiError.
export async function fetchAccountLimits(root: string, fetcher?: Fetcher): Promise<AccountLimits[]> {
  const response = await hubCall(root, fetcher)("/api/accounts/limits");
  const body = (await response.json().catch(() => null)) as HubWire["AccountLimitsBody"] | null;
  if (!body || !Array.isArray(body.accounts)) throw new Error("The hub's answer has no accounts.");
  return body.accounts;
}

// fetchLimitHistory reads the samples of the account id's windows over the
// last days; it throws ApiError.
export async function fetchLimitHistory(root: string, id: string, days = HISTORY_DAYS, fetcher?: Fetcher): Promise<AccountLimitHistory> {
  const response = await hubCall(root, fetcher)(`/api/accounts/limits/${encodeURIComponent(id)}?days=${days}`);
  const body = (await response.json().catch(() => null)) as AccountLimitHistory | null;
  if (!body || !Array.isArray(body.windows)) throw new Error("The hub's answer has no history.");
  return body;
}

// windowReset says the window reset since it was reported: its reset time
// passed by now.
export function windowReset(window: Pick<AccountLimitWindow, "resets_at">, now: number): boolean {
  const resets = window.resets_at ? Date.parse(window.resets_at) : NaN;
  return Number.isFinite(resets) && resets <= now;
}

// windowUsed is how much of the window is used as of now: nothing once it
// reset, all of it when the agent says it reached it without a share.
export function windowUsed(window: AccountLimitWindow, now: number): number {
  if (windowReset(window, now)) return 0;
  if (window.used_percent === undefined) return window.status === "rejected" ? 100 : 0;
  return Math.min(100, Math.max(0, window.used_percent));
}

// windowTone is how worrying the window is now, as the chat's usage meter
// says it.
export function windowTone(window: AccountLimitWindow, now: number): UsageTone {
  if (windowReset(window, now)) return "ok";
  return usageTone(window.used_percent, window.status);
}

// accountUsed is the account's fullest window as of now.
export function accountUsed(account: AccountLimits, now: number): number {
  return account.windows.reduce((fullest, window) => Math.max(fullest, windowUsed(window, now)), 0);
}

// NEAR_LIMIT is how much of a window is used when an account is about to
// run into its limit.
export const NEAR_LIMIT = 90;

// nearLimit is the accounts about to run into a limit, or past it, each
// with its fullest window, the fullest first; not those nobody has seen
// lately.
export function nearLimit(accounts: AccountLimits[], now: number): {account: AccountLimits; window: AccountLimitWindow; used: number}[] {
  return sortAccounts(accounts, now).flatMap((account) => {
    const window = account.stale ? undefined : sortWindows(account.windows, now)[0];
    const used = window ? windowUsed(window, now) : 0;
    return window && used >= NEAR_LIMIT ? [{account, window, used}] : [];
  });
}

// sortAccounts puts the accounts closest to a limit first, the stale ones
// last, as of now.
export function sortAccounts(accounts: AccountLimits[], now: number): AccountLimits[] {
  return [...accounts].sort(
    (a, b) => Number(a.stale) - Number(b.stale) || accountUsed(b, now) - accountUsed(a, now) || a.label.localeCompare(b.label) || a.id.localeCompare(b.id),
  );
}

// sortWindows puts the account's fullest windows first, as of now.
export function sortWindows(windows: AccountLimitWindow[], now: number): AccountLimitWindow[] {
  return [...windows].sort((a, b) => windowUsed(b, now) - windowUsed(a, now) || a.id.localeCompare(b.id));
}

// planName is a plan as people write it: "max" is Max, "team" Team.
export function planName(plan: string | undefined): string {
  if (!plan) return "";
  return plan
    .split(/[_\s-]+/)
    .filter(Boolean)
    .map((word) => word[0].toUpperCase() + word.slice(1))
    .join(" ");
}

// A point of a window's line: when, and how much was used then.
export interface LinePoint {
  at: number;
  used: number;
}

// limitLine is a window's samples as a step line from from to now: each
// value holds until the next sample, and drops to 0 at its window's reset
// when that comes first. The sample before from starts the line at from.
export function limitLine(samples: AccountLimitPoint[], from: number, now: number): LinePoint[] {
  const points: LinePoint[] = [];
  const add = (at: number, used: number) => {
    const clamped = Math.max(from, Math.min(now, at));
    const last = points.at(-1);
    if (last && last.at === clamped && last.used === used) return;
    points.push({at: clamped, used});
  };
  samples.forEach((sample, i) => {
    const at = Date.parse(sample.observed_at);
    if (!Number.isFinite(at)) return;
    const until = i + 1 < samples.length ? Date.parse(samples[i + 1].observed_at) : now;
    const used = Math.min(100, Math.max(0, sample.used_percent ?? (sample.status === "rejected" ? 100 : 0)));
    const resets = sample.resets_at ? Date.parse(sample.resets_at) : NaN;
    if (points.length > 0) add(at, points[points.length - 1].used);
    add(at, used);
    if (Number.isFinite(resets) && resets > at && resets < until) {
      add(resets, used);
      add(resets, 0);
      add(until, 0);
    } else {
      add(until, used);
    }
  });
  return points.filter((point) => point.at >= from);
}

// lineAt is the line's value at the time at: the last point at or before it.
export function lineAt(points: LinePoint[], at: number): LinePoint | undefined {
  let found: LinePoint | undefined;
  for (const point of points) {
    if (point.at > at) break;
    found = point;
  }
  return found;
}
