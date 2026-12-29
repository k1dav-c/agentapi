"use client";

import {TriangleAlert} from "lucide-react";
import {formatAge} from "@/lib/format";
import type {HubBackup} from "@/lib/hub";
import {useHubTime} from "./clock";

// BackupWarning says the hub's snapshots of its database fail, since
// when and why; nothing while they succeed. The hub tries again on its own.
export function BackupWarning({backup}: {backup: HubBackup | undefined}) {
  const since = backup?.failing_since;
  const ago = useHubTime((now) => (since ? formatAge(since, now) : ""));
  if (!backup?.error) return null;
  return (
    <p
      role="status"
      className="mt-4 flex min-w-0 items-start gap-1.5 text-sm text-amber-700 dark:text-amber-400"
      title={`The hub tries again on its own. ${backup.last ? `The last snapshot is from ${new Date(backup.last).toLocaleString()}.` : "It has no snapshot yet."}`}
      data-backup-warning
    >
      <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <span className="min-w-0">
        The hub&apos;s database isn&apos;t backed up{ago && ago !== "now" ? ` (failing for ${ago})` : ""}: <span className="break-words">{backup.error}</span>
      </span>
    </p>
  );
}
