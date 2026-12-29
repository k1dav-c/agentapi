// The login tokens the hub gives its machines, as Hub settings → Accounts
// shows them (/api/logins): one for Claude Code or Codex, entered once, for
// the machines picked. An agent without a login of its own there runs on it.
// The hub never answers a token.

import type {HubWire} from "./hub";
import {hubLimits} from "./hub-schema";
import {call, jsonInit, type Fetcher} from "./http";

export type HubLogin = HubWire["LoginView"];
export type LoginAgent = HubLogin["agent"];
export type LoginExpiry = HubWire["LoginExpiry"];
export type LoginChange = HubWire["LoginChange"];

export const maxLogins = hubLimits.max_logins;
export const maxLoginName = hubLimits.max_login_name;

const words = {unanswered: "The hub didn't answer.", refused: (status: number) => `The hub answered ${status}.`};
const session: RequestInit = {credentials: "same-origin", cache: "no-store"};

export async function fetchLogins(root: string, fetcher: Fetcher = fetch): Promise<HubLogin[]> {
  const body = (await (await call(fetcher, `${root}/api/logins`, session, words)).json()) as Partial<HubWire["LoginsBody"]>;
  return Array.isArray(body.logins) ? body.logins : [];
}

// saveLogin changes the login id, or adds one without it.
export async function saveLogin(root: string, id: string | undefined, change: LoginChange, fetcher: Fetcher = fetch): Promise<HubLogin> {
  const url = id ? `${root}/api/logins/${encodeURIComponent(id)}` : `${root}/api/logins`;
  return (await (await call(fetcher, url, {...session, ...jsonInit(id ? "PUT" : "POST", change)}, words)).json()) as HubLogin;
}

export async function deleteLogin(root: string, id: string, fetcher: Fetcher = fetch): Promise<void> {
  await call(fetcher, `${root}/api/logins/${encodeURIComponent(id)}`, {...session, method: "DELETE"}, words);
}

const day = 24 * 60 * 60_000;

// daysLeft is how many days after today a token with this last day (UTC)
// works: 0 on the day, negative once it is over; undefined without one.
export function daysLeft(expiresOn: string | undefined, now: number): number | undefined {
  const last = expiresOn ? Date.parse(`${expiresOn}T00:00:00Z`) : NaN;
  return Number.isNaN(last) ? undefined : Math.floor((last - Math.floor(now / day) * day) / day);
}

// remindDays is how long before its last day the hub reminds of a token.
export const remindDays = 5;

// expiringLogins are the logins to remind of now, the soonest first.
export function expiringLogins(logins: readonly LoginExpiry[], now: number): LoginExpiry[] {
  return logins.filter((login) => (daysLeft(login.expires_on, now) ?? Infinity) <= remindDays).sort((a, b) => a.expires_on.localeCompare(b.expires_on));
}

// expiryText says when a token stops working.
export function expiryText(expiresOn: string | undefined, now: number): string {
  const left = daysLeft(expiresOn, now);
  if (left === undefined) return "no expiry date";
  if (left < 0) return "expired";
  if (left === 0) return "expires today";
  if (left === 1) return "expires tomorrow";
  return left <= 60 ? `expires in ${left} days` : `expires on ${expiresOn}`;
}

// yearFrom is the last day of a token made now that works for a year, as
// claude setup-token's does.
export function yearFrom(now: number): string {
  return new Date(now + 365 * day).toISOString().slice(0, 10);
}

// machinesText sums up who gets a login: how many machines, and how many
// took it since the hub started.
export function machinesText(login: HubLogin): string {
  const count = login.machines.length;
  if (count === 0) return "given to no machine";
  const taken = login.machines.filter((machine) => machine.taken_at).length;
  const have = taken === 0 ? "not taken yet" : taken < count ? `taken by ${taken}` : count === 1 ? "taken" : "taken by all";
  return `${count === 1 ? "1 machine" : `${count} machines`}, ${have}`;
}
