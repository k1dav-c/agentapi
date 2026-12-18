"use client";

import {useEffect, useMemo, useState} from "react";
import {Info} from "lucide-react";
import {useChatActions} from "./chat-provider";
import {useChatSuspended} from "./use-chat-activity";
import {driftHeadline, driftKindLabel, groupDrift, type DriftEntry, type DriftGroup} from "@/lib/drift";

// How often the Session tab reads the drift again while it shows.
const POLL_MS = 60_000;

// useDrift reads the protocol drift (GET /drift) while active, and again
// every minute; a failed read (an older server's 404) keeps what was read.
export function useDrift(active: boolean, getDrift: () => Promise<DriftEntry[]>): DriftEntry[] {
  const [entries, setEntries] = useState<DriftEntry[]>([]);
  useEffect(() => {
    if (!active) return;
    let gone = false;
    const load = () =>
      getDrift().then(
        (got) => !gone && setEntries(got),
        () => undefined,
      );
    void load();
    const timer = window.setInterval(load, POLL_MS);
    return () => {
      gone = true;
      window.clearInterval(timer);
    };
  }, [active, getDrift]);
  return entries;
}

// DriftNotice is the Session tab's note of what the agent's CLI sent, or
// its session logs held, that this Tendyard doesn't understand; nothing
// without any. active says the tab shows.
export function DriftNotice({active}: {active: boolean}) {
  const suspended = useChatSuspended();
  const {getDrift} = useChatActions();
  const entries = useDrift(active && !suspended, getDrift);
  const groups = useMemo(() => groupDrift([{id: "", drift: entries}]), [entries]);
  return <DriftNoticeView groups={groups} />;
}

// DriftNoticeView is a quiet line per agent version, with its keys in a
// disclosure.
export function DriftNoticeView({groups}: {groups: DriftGroup[]}) {
  if (groups.length === 0) return null;
  return (
    <div className="mb-6 space-y-2" data-drift-notice>
      {groups.map((group) => (
        <details key={`${group.agent} ${group.version}`} className="group/drift rounded-lg border border-dashed px-3 py-2 text-sm text-muted-foreground">
          <summary className="flex cursor-pointer list-none items-start gap-1.5 outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden">
            <Info aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
            <span className="min-w-0">{driftHeadline(group)}</span>
          </summary>
          <p className="mt-2 text-xs">
            The CLI may have changed its protocol. Tendyard skips what it doesn&apos;t understand; a newer Tendyard may read it.
          </p>
          <ul className="mt-2 space-y-1 text-xs">
            {group.keys.map((key) => (
              <li key={`${key.kind} ${key.key}`} className="flex items-baseline gap-2" data-drift-key>
                <span className="w-24 shrink-0 text-muted-foreground/80">{driftKindLabel(key.kind)}</span>
                <code className="min-w-0 font-mono text-[11.5px] text-foreground [overflow-wrap:anywhere]">{key.key}</code>
                <span className="ml-auto shrink-0 tabular-nums" title={`Seen ${key.count} times, last ${new Date(key.lastSeen).toLocaleString()}`}>
                  ×{key.count}
                </span>
              </li>
            ))}
          </ul>
        </details>
      ))}
    </div>
  );
}
