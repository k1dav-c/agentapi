"use client";

import {useState} from "react";
import {Hourglass, TriangleAlert} from "lucide-react";
import {CopyCommand} from "@/components/copy-command";
import {DialogDescription, DialogHeader, DialogTitle} from "@/components/ui/dialog";
import {DropdownMenuSeparator} from "@/components/ui/dropdown-menu";
import {displayName, instanceState, type HubInstance} from "@/lib/hub";
import {instanceVersion, versionRelation} from "@/lib/hub-version";
import {errorCode, track} from "@/lib/insights";
import {
  STATE_DB_LINE,
  cantUpdate,
  confirmText,
  requestUpdates,
  resultsText,
  startsFresh,
  tendyard,
  updateAction,
  updateBadge,
  upToDateText,
  type OlderUpdates,
  type UpdateAction,
  type UpdateResults,
  type UpdateWhen,
} from "@/lib/hub-update";
import {
  CantUpdate,
  ConfirmOlder,
  ConfirmUpdate,
  NoUpdate,
  OlderOffer,
  OlderResults,
  Path,
  UpdatableDialog,
  UpdatableMenuItem,
  UpdateUnderWay,
  UpdatesOff,
  cancelUpdatable,
  hostOf,
} from "./updatable";

// Tendyard's own update from the hub: its words for the parts the agent
// CLI's update shares (updatable.tsx).

// cancelFromHub cancels an instance's update that waits for its agent to be
// idle; the change comes back on the event stream, an error as a toast.
export function cancelFromHub(root: string, id: string) {
  return cancelUpdatable(tendyard, root, id);
}

const notes: Partial<Record<UpdateAction["kind"], string>> = {blocked: "Needs a one-time setup", off: "Off on this machine"};

// UpdateMenuItems are a row's ⋯ menu items for its update: the update (or
// why it can't, in a dialog), Cancel while it waits for the agent, or one
// under way. None for an instance whose summary doesn't say: one the hub
// doesn't follow now, or an AgentAPI from before updates from the hub.
export function UpdateMenuItems({instance, onOpen, onCancel}: {instance: HubInstance; onOpen: () => void; onCancel: () => void}) {
  const action = updateAction(instance);
  if (!action) return null;
  return (
    <>
      <DropdownMenuSeparator />
      <UpdatableMenuItem
        instance={instance}
        updatable={tendyard}
        action={action}
        noun={{cancel: "the update", updating: "Updating", update: "Update Tendyard"}}
        note={action.kind === "update" && action.failed ? "The last attempt failed" : notes[action.kind]}
        onOpen={onOpen}
        onCancel={onCancel}
      />
    </>
  );
}

// What the agent does now that the update waits for.
function busyWith(instance: HubInstance): string {
  switch (instanceState(instance)) {
    case "working":
      return `${displayName(instance)} is working now. `;
    case "needs-you":
    case "muted":
      return `${displayName(instance)} waits for your answer. `;
    default:
      return "";
  }
}

// UpdateDialogBody is what the update dialog says of an instance, as its
// summary has it now: the confirm step, the setup its machine needs, that
// its machine has updates off, or the update under way.
export function UpdateDialogBody({
  instance,
  hubVersion,
  sending = false,
  error = "",
  onUpdate,
  onCancel,
}: {
  instance: HubInstance;
  hubVersion: string;
  sending?: boolean;
  error?: string;
  onUpdate: (when: UpdateWhen) => void;
  onCancel: () => void;
}) {
  const action = updateAction(instance);
  const name = displayName(instance);
  const host = hostOf(instance);
  switch (action?.kind) {
    case "update": {
      const version = instanceVersion(instance);
      const older = versionRelation(version, hubVersion) === "older";
      return (
        <>
          <DialogHeader>
            <DialogTitle>Update {name}?</DialogTitle>
            <DialogDescription>
              It installs the latest Tendyard release on {host} and restarts into it.
              {version && (older ? ` It runs v${version}; the hub runs v${hubVersion}.` : ` It runs v${version}.`)}
            </DialogDescription>
          </DialogHeader>
          <p className="flex items-start gap-2 text-sm">
            <Hourglass className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
            <span>{busyWith(instance)}The update waits for the current task to finish, and for any approval or question to be answered.</span>
          </p>
          {startsFresh(instance.summary?.update) ? (
            <div className="rounded-lg border border-state-needs/35 bg-state-needs/6 p-3 text-sm">
              <p className="flex items-start gap-2">
                <TriangleAlert className="mt-0.5 size-4 shrink-0 text-state-needs" aria-hidden="true" />
                <span>
                  It runs without a state DB, so the conversation starts fresh after the restart. To keep conversations across restarts, add this line to{" "}
                  <Path>~/.agentapi/config.yaml</Path> on {host}:
                </span>
              </p>
              <CopyCommand text={STATE_DB_LINE} />
            </div>
          ) : (
            !instance.summary?.update?.keeps_conversation && (
              <div className="rounded-lg border p-3 text-sm">
                <p className="text-muted-foreground">
                  It runs without a state DB: the agent resumes its session after the restart, but queued messages and the settings chosen in the chat
                  start fresh. To keep them too, add this line to <Path>~/.agentapi/config.yaml</Path> on {host}:
                </p>
                <CopyCommand text={STATE_DB_LINE} />
              </div>
            )
          )}
          <ConfirmUpdate failed={action.failed} sending={sending} error={error} onUpdate={onUpdate} />
        </>
      );
    }
    case "blocked":
      return (
        <>
          <DialogHeader>
            <DialogTitle>{instance.hostname ? <span data-hub-host>{instance.hostname}</span> : "Its machine"} needs a one-time setup</DialogTitle>
            <DialogDescription className="[overflow-wrap:anywhere]">{action.reason || "This instance can't replace its binary."}</DialogDescription>
          </DialogHeader>
          {action.command && (
            <div className="text-sm">
              <p>Run this on {host} once. It needs sudo, which the hub never uses:</p>
              <CopyCommand text={action.command} wrap />
              <p className="mt-3 text-muted-foreground">Then update {name} from here.</p>
            </div>
          )}
        </>
      );
    case "off":
      return <UpdatesOff instance={instance} description="An instance takes updates from the hub only on a machine that allows them." />;
    case "cancel":
    case "busy":
      return <UpdateUnderWay title={`Updating ${name}`} detail={updateBadge(action.update).title} cancellable={action.kind === "cancel"} error={error} onCancel={onCancel} />;
    default:
      return <NoUpdate title={`Update ${name}`} detail="The hub isn't connected to it right now." />;
  }
}

// UpdateDialog confirms an instance's update and sends it, or shows why the
// instance can't update and what to run on its machine.
export function UpdateDialog({
  instance,
  hubVersion,
  root,
  open,
  onOpenChange,
}: {
  instance: HubInstance;
  hubVersion: string;
  root: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <UpdatableDialog
      updatable={tendyard}
      instance={instance}
      root={root}
      open={open}
      onOpenChange={onOpenChange}
      upToDate={upToDateText}
      insights={{
        dialog: "hub_update",
        onAnswer: (answer) => track("hub.update", answer.ok ? {variant: "one", result: "done"} : {variant: "one", result: "error", error: errorCode(answer.status)}),
      }}
      body={(props) => <UpdateDialogBody instance={instance} hubVersion={hubVersion} {...props} />}
    />
  );
}

// UpdateOlder is the Versions card's part for the agents older than the
// hub: a button that asks those it can update to update once each one's
// task ends, after a confirm step, then what they answered; and which it
// can't update, and why.
export function UpdateOlder({root, older}: {root: string; older: OlderUpdates}) {
  const [confirming, setConfirming] = useState(false);
  const [sending, setSending] = useState(false);
  const [results, setResults] = useState<UpdateResults>();
  const targets = older.targets;
  const total = targets.length + older.updating.length + older.blocked.length + older.off.length + older.unsupported.length;
  const send = async () => {
    setSending(true);
    const results = await requestUpdates(root, targets);
    const refused = results.refused[0];
    track("hub.update", refused ? {variant: "all", result: "error", error: errorCode(refused.status)} : {variant: "all", result: "done"});
    setResults(results);
    setSending(false);
    setConfirming(false);
  };
  return (
    <>
      {confirming && targets.length > 0 ? (
        <ConfirmOlder text={confirmText(targets)} n={targets.length} sending={sending} onConfirm={() => void send()} onCancel={() => setConfirming(false)} />
      ) : (
        <OlderOffer
          label="Update the older ones"
          progress={[
            targets.length > 0 && `${targets.length} of ${total} can update from here; each waits for its task to finish.`,
            older.updating.length > 0 && `${older.updating.length} updating now.`,
          ]}
          onStart={
            targets.length > 0
              ? () => {
                  setResults(undefined);
                  setConfirming(true);
                }
              : undefined
          }
        />
      )}
      {results && <OlderResults text={resultsText(results)} failures={results.refused} />}
      <CantUpdate {...cantUpdate(older)} />
    </>
  );
}
