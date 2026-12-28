"use client";

import {useEffect, useState} from "react";
import {CopyCommand} from "@/components/copy-command";
import {getErrorMessage} from "@/lib/error-utils";
import {fetchTasksState, setTasksSwitch, type TasksState} from "@/lib/hub-tasks";
import {Switch} from "../switch";

// TasksSettings is the settings' Tasks section: what a task card keeps, and
// the switches that have the hub keep no new ones and let agents look them
// up (PUT /api/tasks/settings).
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
  // Whether agents may look the cards up: the stream doesn't say.
  const [agents, setAgents] = useState<boolean>();
  const keeps = enabled !== undefined;
  useEffect(() => {
    if (!keeps) return;
    let live = true;
    fetchTasksState(root)
      .then((state) => live && setAgents(state.agents))
      .catch((failure: unknown) => live && setError(getErrorMessage(failure)));
    return () => {
      live = false;
    };
  }, [root, keeps]);
  const change = async (what: Partial<TasksState>) => {
    setBusy(true);
    setError("");
    try {
      const state = await setTasksSwitch(root, what);
      onChanged?.(state.enabled);
      setAgents(state.agents);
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
        <Switch label="Keep task cards" on={enabled ?? false} disabled={busy || enabled === undefined} onChange={(next) => void change({enabled: next})} />
      </label>
      <div className="space-y-3 rounded-xl border p-3">
        <label className="flex items-center justify-between gap-4">
          <span className="min-w-0">
            <span className="block text-sm font-medium">Let agents look tasks up</span>
            <span className="block text-xs text-muted-foreground">
              An agent can then find earlier tasks itself. Every joined machine can read the cards of all the others, so leave it off if one of them shouldn&apos;t.
            </span>
          </span>
          <Switch label="Let agents look tasks up" on={agents ?? false} disabled={busy || agents === undefined} onChange={(next) => void change({agents: next})} />
        </label>
        {agents && (
          <div className="space-y-2 text-xs text-muted-foreground">
            <p>Then add it once on each machine, for the agent you use there, and start the agent again:</p>
            <CopyCommand text="claude mcp add --scope user tendyard -- agentapi mcp" wrap />
            <CopyCommand text="codex mcp add tendyard -- agentapi mcp" wrap />
          </div>
        )}
      </div>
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
          <dd className="text-muted-foreground">On this hub only, until you delete a card. Nothing is sent anywhere else, unless you let agents look tasks up.</dd>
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
