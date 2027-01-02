"use client";

import {ChevronRight, Gauge} from "lucide-react";
import {Button} from "@/components/ui/button";
import {instanceState, type HubBackup, type HubInstance} from "@/lib/hub";
import {useHubSetting} from "@/lib/hub-settings";
import {inboxOf} from "@/lib/hub-inbox";
import {nearLimit} from "@/lib/hub-limits";
import type {LoginExpiry} from "@/lib/hub-logins";
import {formatResetIn} from "@/lib/usage";
import {cn} from "@/lib/utils";
import {Assign} from "./assign";
import {BackupWarning} from "./backup-warning";
import {Creature} from "./creature";
import {useHubTime} from "./clock";
import {Inbox, type InboxProps} from "./inbox";
import {useAccountLimits} from "./limits-card";
import {LoginWarning} from "./login-warning";
import {Onboarding} from "./onboarding";
import {PageFrame} from "./page-frame";

// InboxPage is the hub's home: a task to hand out, what waits for you and
// what finished since you last looked. What the agents used is on Usage; a
// line here says when an account nears a limit.
export function InboxPage({
  instances,
  backup,
  logins,
  onAccounts,
  onUsage,
  onAdd,
  ...inbox
}: Omit<InboxProps, "instances"> & {
  instances: HubInstance[];
  // backup is how the hub's snapshots of its database go, shown when they
  // fail.
  backup?: HubBackup;
  // logins are the login tokens with a last day, reminded of before it.
  logins?: LoginExpiry[];
  onAccounts: () => void;
  onUsage: () => void;
  onAdd: () => void;
}) {
  const [compact, setCompact] = useHubSetting("compactInbox");
  if (instances.length === 0) {
    return (
      <PageFrame title="Connect your first agent" note="Each machine joins once. Its agents show up here and stay after restarts.">
        <BackupWarning backup={backup} />
        <Onboarding root={inbox.root} onAdd={onAdd} />
      </PageFrame>
    );
  }
  const {waiting, finished} = inboxOf(instances);
  const count = (state: string) => instances.filter((instance) => instanceState(instance) === state).length;
  const working = count("working");
  const note = [
    waiting.length > 0 && `${waiting.length} ${waiting.length === 1 ? "needs" : "need"} you`,
    finished.length > 0 && `${finished.length} finished`,
    working > 0 && `${working} working`,
    `${instances.length} ${instances.length === 1 ? "agent" : "agents"} in all`,
  ]
    .filter(Boolean)
    .join(" · ");
  return (
    <PageFrame
      title="Inbox"
      note={note}
      actions={
        <div className="flex items-center gap-1">
        <Button variant="outline" size="sm" aria-pressed={compact} onClick={() => setCompact(!compact)}>Compact</Button>
        <Button variant="ghost" size="sm" className="shrink-0 text-muted-foreground md:hidden" onClick={onUsage}>
          <Gauge className="size-4" aria-hidden="true" /> Usage
        </Button>
        </div>
      }
    >
      <BackupWarning backup={backup} />
      <Assign root={inbox.root} instances={instances} onOpen={inbox.onOpen} />
      <LimitLine root={inbox.root} onUsage={onUsage} />
      <LoginWarning logins={logins} onOpen={onAccounts} />
      <Inbox compact={compact} instances={instances} {...inbox} />
      {waiting.length + finished.length === 0 && !(compact && working) && (
        <div className="mt-14 flex flex-col items-center text-center">
          <Creature mood="asleep" className="size-20" />
          <p className="mt-4 text-sm text-muted-foreground">Nothing waits for you.</p>
        </div>
      )}
    </PageFrame>
  );
}

// The time to the minute: what the line shows changes no faster.
const minute = (now: number) => Math.floor(now / 60_000) * 60_000;

// LimitLine says which account is about to run into a usage limit, and how
// many more are; Usage has them all. Nothing while none is.
function LimitLine({root, onUsage}: {root: string; onUsage: () => void}) {
  const {accounts} = useAccountLimits(root);
  const now = useHubTime(minute) || Date.now();
  const near = nearLimit(accounts ?? [], now);
  if (near.length === 0) return null;
  const [{account, window, used}] = near;
  const reset = formatResetIn(window.resets_at, now);
  return (
    <button
      type="button"
      onClick={onUsage}
      className="mt-3 flex min-h-10 w-full items-center gap-2.5 rounded-xl border border-status-warning/30 bg-status-warning/8 px-3.5 py-2 text-left text-sm outline-none transition-colors hover:bg-status-warning/14 focus-visible:ring-[3px] focus-visible:ring-ring/50"
      data-limit-line
    >
      <Gauge className={cn("size-4 shrink-0", used >= 100 ? "text-destructive" : "text-status-warning")} aria-hidden="true" />
      <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
        <span className="font-medium">{account.label}</span> {used >= 100 ? "reached its limit" : `has used ${Math.floor(used)}% of its limit`} ({window.label}
        {reset && `, resets ${reset}`}){near.length > 1 && `, and ${near.length - 1} more near ${near.length === 2 ? "its" : "their"} limit`}
      </span>
      <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
    </button>
  );
}
