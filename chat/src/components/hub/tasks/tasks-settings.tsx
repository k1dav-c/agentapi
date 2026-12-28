"use client";

import {useState} from "react";
import {getErrorMessage} from "@/lib/error-utils";
import {setTasksSwitch} from "@/lib/hub-tasks";
import {Switch} from "../switch";

// TasksSettings is the settings' Tasks section: what a task card keeps, and
// the switch that has the hub keep no new ones (PUT /api/tasks/settings).
// enabled is the switch as the hub's stream said; undefined from a hub that
// has no cards.
export function TasksSettings({
  root,
  enabled,
  onChanged,
  headingRef,
}: {
  root: string;
  enabled: boolean | undefined;
  onChanged?: (enabled: boolean) => void;
  headingRef?: React.Ref<HTMLHeadingElement>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const change = async (next: boolean) => {
    setBusy(true);
    setError("");
    try {
      onChanged?.(await setTasksSwitch(root, next));
    } catch (failure) {
      setError(getErrorMessage(failure));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section aria-labelledby="hub-settings-tasks" className="space-y-3">
      <div>
        <h3 id="hub-settings-tasks" ref={headingRef} tabIndex={-1} className="text-base font-semibold outline-none">
          Tasks
        </h3>
        <p className="text-sm text-muted-foreground">A card for each task your agents worked on, for the Tasks page: it stays after the agent is gone.</p>
      </div>
      <label className="flex items-center justify-between gap-4 rounded-xl border p-3">
        <span className="min-w-0">
          <span className="block text-sm font-medium">Keep task cards</span>
          <span className="block text-xs text-muted-foreground">Off, the hub keeps no new ones and the agents stop sending them. The ones it has stay.</span>
        </span>
        <Switch label="Keep task cards" on={enabled ?? false} disabled={busy || enabled === undefined} onChange={(next) => void change(next)} />
      </label>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <dl className="space-y-2 text-sm">
        <div>
          <dt className="font-medium">What it keeps</dt>
          <dd className="text-muted-foreground">
            Your message (its first 1 KiB), the agent&apos;s last reply (up to 64 KiB), errors, cost, times, the agent, its machine and directory, and your review.
          </dd>
        </div>
        <div>
          <dt className="font-medium">Where</dt>
          <dd className="text-muted-foreground">On this hub only, until you delete a card. Nothing is sent anywhere else.</dd>
        </div>
        <div>
          <dt className="font-medium">Deleting</dt>
          <dd className="text-muted-foreground">
            Empties the card; only when it was deleted stays. The hub&apos;s daily backups taken before still have it, for about a month.
          </dd>
        </div>
      </dl>
    </section>
  );
}
