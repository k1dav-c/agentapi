"use client";

import {ChevronRight, KeyRound} from "lucide-react";
import {expiringLogins, expiryText, type LoginExpiry} from "@/lib/hub-logins";
import {useHubTime} from "./clock";

// The time to the hour: what the line shows changes with the day.
const hour = (now: number) => Math.floor(now / 3_600_000) * 3_600_000;

// LoginWarning reminds of the hub's login tokens that stop working within
// days, or have: the agents that run on one lose their login. It opens the
// settings, where the token is replaced; nothing while none is about to.
export function LoginWarning({logins, onOpen}: {logins: readonly LoginExpiry[] | undefined; onOpen: () => void}) {
  const now = useHubTime(hour) || Date.now();
  const [first, ...more] = expiringLogins(logins ?? [], now);
  if (!first) return null;
  return (
    <button
      type="button"
      onClick={onOpen}
      className="mt-3 flex min-h-10 w-full items-center gap-2.5 rounded-xl border border-status-warning/30 bg-status-warning/8 px-3.5 py-2 text-left text-sm outline-none transition-colors hover:bg-status-warning/14 focus-visible:ring-[3px] focus-visible:ring-ring/50"
      data-login-warning
    >
      <KeyRound className="size-4 shrink-0 text-status-warning" aria-hidden="true" />
      <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
        The login token <span className="font-medium">{first.name}</span> {expiryText(first.expires_on, now).replace(/^expired$/, "has expired")}
        {more.length > 0 && `, and ${more.length} more`}. Replace it to keep its agents logged in.
      </span>
      <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
    </button>
  );
}
