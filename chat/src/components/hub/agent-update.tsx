"use client";

import {Fragment, useEffect, useRef, useState} from "react";
import {CircleAlert, CircleArrowUp, CircleCheck, CircleX, Hourglass, LoaderCircle, TriangleAlert} from "lucide-react";
import {toast} from "sonner";
import {CopyCommand} from "@/components/copy-command";
import {Button} from "@/components/ui/button";
import {Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle} from "@/components/ui/dialog";
import {DropdownMenuItem, DropdownMenuSeparator} from "@/components/ui/dropdown-menu";
import {
  agentCLITotals,
  agentConfirmText,
  agentResultsText,
  agentUpdateAction,
  agentUpdateBadge,
  cancelAgentUpdate,
  cliName,
  instanceAgentCLI,
  olderAgents,
  outcomeOf,
  QUEUE_GAP_MS,
  requestAgentUpdate,
  runOneAtATime,
  upToDate,
  waitUntil,
  type AgentCLIUpdate,
  type AgentUpdateAction,
  type AgentUpdateBadge,
  type AgentUpdateOutcome,
  type AgentUpdateWhen,
} from "@/lib/agent-cli";
import {displayName, type HubInstance} from "@/lib/hub";
import {ALLOW_UPDATE_LINE} from "@/lib/hub-update";
import {cn} from "@/lib/utils";

const tones: Record<AgentUpdateBadge["tone"], {icon: typeof LoaderCircle; className: string}> = {
  working: {icon: LoaderCircle, className: "bg-state-working/10 text-state-working"},
  waiting: {icon: Hourglass, className: "bg-muted text-foreground/80"},
  done: {icon: CircleCheck, className: "bg-muted text-foreground/80"},
  fault: {icon: CircleAlert, className: "bg-state-fault/10 text-state-fault"},
};

// AgentUpdateChip is an agent CLI's update under way, or one that failed,
// as UpdateChip is Tendyard's; compact says it shorter on a phone.
export function AgentUpdateChip({update, name, compact = false, className}: {update: AgentCLIUpdate; name: string; compact?: boolean; className?: string}) {
  const badge = agentUpdateBadge(update, name);
  const {icon: Icon, className: tone} = tones[badge.tone];
  return (
    <span className={cn("flex min-w-0 items-center gap-1 rounded-full px-1.5 py-px font-medium", tone, className)} title={badge.title} data-agent-update-state={update.state}>
      <Icon aria-hidden="true" className={cn("size-3 shrink-0", Icon === LoaderCircle && "animate-spin")} />
      <span className="sr-only">{badge.title}</span>
      {compact && (
        <span aria-hidden="true" className="truncate sm:hidden">
          {badge.short}
        </span>
      )}
      <span aria-hidden="true" className={cn("truncate", compact && "hidden sm:block")}>
        {badge.label}
      </span>
    </span>
  );
}

// AgentUpdateStatus is the chip in the bar above an open instance, with
// Cancel while the update waits for the agent to be idle.
export function AgentUpdateStatus({update, name, onCancel}: {update: AgentCLIUpdate; name: string; onCancel: () => void}) {
  return (
    <>
      <span aria-hidden="true" className="text-muted-foreground/40">·</span>
      <AgentUpdateChip update={update} name={name} compact />
      {update.state === "waiting" && (
        <button
          type="button"
          onClick={onCancel}
          aria-label={`Cancel the ${name} update`}
          className="-my-1 shrink-0 rounded-sm px-1 py-1 font-medium text-foreground underline underline-offset-2 outline-none hover:no-underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          Cancel
        </button>
      )}
    </>
  );
}

// cancelAgentFromHub cancels an instance's agent update that waits for the
// agent to be idle; the change comes back on the event stream, an error as
// a toast.
export async function cancelAgentFromHub(root: string, id: string) {
  const answer = await cancelAgentUpdate(root, id);
  if (!answer.ok) toast.error("Couldn't cancel the update", {description: answer.error});
}

function ItemText({title, note}: {title: string; note?: string}) {
  return (
    <span className="flex min-w-0 flex-col">
      <span>{title}</span>
      {note && <span className="truncate text-xs text-muted-foreground">{note}</span>}
    </span>
  );
}

// AgentUpdateMenuItems are a row's ⋯ menu items for its agent's CLI: the
// update (or why it can't, in the dialog), Cancel while it waits for the
// agent, or one under way. None for an agent Tendyard can't update.
// separate puts a separator first, where Tendyard's update has none.
export function AgentUpdateMenuItems({instance, separate = false, onOpen, onCancel}: {instance: HubInstance; separate?: boolean; onOpen: () => void; onCancel: () => void}) {
  const action = agentUpdateAction(instance);
  if (!action) return null;
  return (
    <>
      {separate && <DropdownMenuSeparator />}
      <AgentUpdateItem instance={instance} action={action} onOpen={onOpen} onCancel={onCancel} />
    </>
  );
}

function AgentUpdateItem({instance, action, onOpen, onCancel}: {instance: HubInstance; action: AgentUpdateAction; onOpen: () => void; onCancel: () => void}) {
  const name = cliName(instance.agent_type);
  switch (action.kind) {
    case "cancel":
      return (
        <DropdownMenuItem onSelect={onCancel}>
          <CircleX /> <ItemText title={`Cancel the ${name} update`} note="It waits for the task to finish" />
        </DropdownMenuItem>
      );
    case "busy":
      return (
        <DropdownMenuItem disabled>
          <LoaderCircle className="animate-spin" /> <ItemText title={`Updating ${name}…`} note={agentUpdateBadge(action.update, name).label} />
        </DropdownMenuItem>
      );
    default:
      return (
        <DropdownMenuItem onSelect={onOpen}>
          <CircleArrowUp />{" "}
          <ItemText title={`Update ${name}…`} note={action.kind === "off" ? "Off on this machine" : action.failed ? "The last attempt failed" : instanceAgentCLI(instance)?.version} />
        </DropdownMenuItem>
      );
  }
}

const Path = ({children}: {children: React.ReactNode}) => <code className="font-mono text-[12.5px] [overflow-wrap:anywhere]">{children}</code>;

// AgentUpdateDialogBody is what the agent update's dialog says of an
// instance, as its summary has it now: the confirm step, that its machine
// has updates off, or the update under way.
export function AgentUpdateDialogBody({
  instance,
  sending = false,
  error = "",
  onUpdate,
  onCancel,
}: {
  instance: HubInstance;
  sending?: boolean;
  error?: string;
  onUpdate: (when: AgentUpdateWhen) => void;
  onCancel: () => void;
}) {
  const action = agentUpdateAction(instance);
  const name = cliName(instance.agent_type);
  const version = instanceAgentCLI(instance)?.version;
  const host = instance.hostname ? <span data-hub-host>{instance.hostname}</span> : "its machine";
  const alert = error && (
    <p role="alert" className="flex items-start gap-1.5 text-sm text-destructive">
      <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" /> <span className="min-w-0 [overflow-wrap:anywhere]">{error}</span>
    </p>
  );
  switch (action?.kind) {
    case "update":
      return (
        <>
          <DialogHeader>
            <DialogTitle>
              Update {name} on {displayName(instance)}?
            </DialogTitle>
            <DialogDescription>
              It installs the latest {name} release on {host} and restarts the agent into it on the same session.{version && ` It runs ${version}.`}
            </DialogDescription>
          </DialogHeader>
          <p className="flex items-start gap-2 text-sm">
            <Hourglass className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
            <span>The restart waits for the current task to finish, and for any approval or question to be answered.</span>
          </p>
          {action.failed && <p className="text-sm text-muted-foreground [overflow-wrap:anywhere]">The last attempt failed: {action.failed}</p>}
          {alert}
          <p className="text-xs text-muted-foreground">Update now doesn&apos;t wait: it interrupts the running task.</p>
          <DialogFooter className="gap-2 sm:space-x-0">
            <Button variant="outline" className="h-10" disabled={sending} onClick={() => onUpdate("now")}>
              Update now
            </Button>
            <Button className="h-10" data-update-idle disabled={sending} onClick={() => onUpdate("idle")}>
              {sending ? <LoaderCircle className="animate-spin" /> : <CircleArrowUp />} Update when idle
            </Button>
          </DialogFooter>
        </>
      );
    case "off":
      return (
        <>
          <DialogHeader>
            <DialogTitle>Updates from the hub are off on {host}</DialogTitle>
            <DialogDescription>An instance updates its agent from the hub only on a machine that allows updates, as it does Tendyard.</DialogDescription>
          </DialogHeader>
          <div className="text-sm">
            <p>
              To allow them, add this line to <Path>~/.agentapi/config.yaml</Path> on {host}, or run <Path>agentapi hub join</Path> again with{" "}
              <Path>--allow-update</Path>:
            </p>
            <CopyCommand text={ALLOW_UPDATE_LINE} />
            <p className="mt-3 text-muted-foreground">
              Its instances read it when they start: restart them once with <Path>agentapi restart --all</Path>.
            </p>
          </div>
        </>
      );
    case "cancel":
    case "busy":
      return (
        <>
          <DialogHeader>
            <DialogTitle>Updating {name}</DialogTitle>
            <DialogDescription>{agentUpdateBadge(action.update, name).title}.</DialogDescription>
          </DialogHeader>
          {alert}
          {action.kind === "cancel" && (
            <DialogFooter>
              <Button variant="outline" className="h-10" onClick={onCancel}>
                <CircleX /> Cancel the update
              </Button>
            </DialogFooter>
          )}
        </>
      );
    default:
      return (
        <DialogHeader>
          <DialogTitle>Update {name}</DialogTitle>
          <DialogDescription>The hub isn&apos;t connected to it right now, or Tendyard can&apos;t update its agent.</DialogDescription>
        </DialogHeader>
      );
  }
}

// AgentUpdateDialog confirms an instance's agent update and sends it, or
// shows why it can't.
export function AgentUpdateDialog({instance, root, open, onOpenChange}: {instance: HubInstance; root: string; open: boolean; onOpenChange: (open: boolean) => void}) {
  const [sending, setSending] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    if (open) setError("");
  }, [open]);
  const update = async (when: AgentUpdateWhen) => {
    setSending(true);
    setError("");
    const answer = await requestAgentUpdate(root, instance.id, when);
    setSending(false);
    if (!answer.ok) {
      setError(answer.error);
      return;
    }
    // The chip in its row shows the update from here on.
    onOpenChange(false);
    if (upToDate(answer.cli?.update)) toast.info(`${displayName(instance)} runs the latest ${cliName(instance.agent_type)} already`);
  };
  const cancel = async () => {
    const answer = await cancelAgentUpdate(root, instance.id);
    if (answer.ok) onOpenChange(false);
    else setError(answer.error);
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="max-h-[90dvh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-lg"
        // The focus starts on Update when idle: Enter shouldn't interrupt a
        // task.
        onOpenAutoFocus={(event) => {
          const idle = (event.currentTarget as HTMLElement).querySelector<HTMLElement>("[data-update-idle]");
          if (!idle) return;
          event.preventDefault();
          idle.focus();
        }}
      >
        <AgentUpdateDialogBody instance={instance} sending={sending} error={error} onUpdate={(when) => void update(when)} onCancel={() => void cancel()} />
      </DialogContent>
    </Dialog>
  );
}

// How long the Versions card waits for one agent's CLI to install before
// it goes on.
const INSTALL_TIMEOUT_MS = 10 * 60_000;

// The queue under way: which agent of how many.
interface Progress {
  index: number;
  total: number;
  instance: HubInstance;
}

// AgentVersions is the Versions card's part for the agents' CLIs: each
// agent type's versions with how many run each, and a button that updates
// those on an older version than the newest the hub saw of their type,
// one at a time (the installers download from npm and GitHub, which limit
// the rate), then what failed; and which it can't update, and why.
// timing is the queue's gap and how often it looks at the stream's
// summaries (tests make them short).
export function AgentVersions({root, instances, timing = {gapMs: QUEUE_GAP_MS, pollMs: 1000}}: {root: string; instances: HubInstance[]; timing?: {gapMs: number; pollMs: number}}) {
  const totals = agentCLITotals(instances);
  const older = olderAgents(instances);
  const targets = older.targets;
  const [confirming, setConfirming] = useState(false);
  const [progress, setProgress] = useState<Progress>();
  const [outcomes, setOutcomes] = useState<AgentUpdateOutcome[]>();
  // The latest instances, which the queue reads as the stream changes them.
  const latest = useRef(instances);
  useEffect(() => {
    latest.current = instances;
  }, [instances]);
  // stop: Stop after this one; gone: the card went away.
  const stop = useRef(false);
  const gone = useRef(false);
  useEffect(() => {
    gone.current = false;
    return () => void (gone.current = true);
  }, []);
  if (totals.length === 0) return null;

  const updateOne = async (instance: HubInstance): Promise<AgentUpdateOutcome> => {
    const answer = await requestAgentUpdate(root, instance.id, "idle");
    if (!answer.ok) return {instance, result: "failed", error: answer.error};
    const since = answer.cli?.update?.at ?? "";
    let ended = outcomeOf(instance, answer.cli);
    // Until its CLI installed, as the hub's stream tells.
    await waitUntil(
      () => {
        const seen = latest.current.find((each) => each.id === instance.id);
        ended ??= seen && outcomeOf(instance, instanceAgentCLI(seen), since);
        return !!ended || !seen || seen.connection !== "connected" || gone.current;
      },
      {intervalMs: timing.pollMs, timeoutMs: INSTALL_TIMEOUT_MS},
    );
    return ended ?? {instance, result: "failed", error: "The hub lost it before its update ended."};
  };
  const run = async () => {
    const queue = [...targets];
    setConfirming(false);
    setOutcomes(undefined);
    stop.current = false;
    const results = await runOneAtATime(queue, updateOne, {
      onStart: (instance, index) => setProgress({index, total: queue.length, instance}),
      gapMs: timing.gapMs,
      stopped: () => stop.current || gone.current,
    });
    if (gone.current) return;
    setProgress(undefined);
    setOutcomes(results);
  };
  const failed = outcomes?.filter((outcome) => outcome.result === "failed") ?? [];
  const cant = [
    older.off.length > 0 && {text: `${older.off.length} ${older.off.length === 1 ? "has" : "have"} updates from the hub off`, hosts: machines(older.off)},
    older.fixed.length > 0 && {text: `${older.fixed.length} ${older.fixed.length === 1 ? "runs a CLI" : "run CLIs"} Tendyard can't update`, hosts: machines(older.fixed)},
  ].filter((reason) => reason !== false);
  return (
    <div className="space-y-3 md:col-span-2 md:border-t md:pt-4" data-agent-versions>
      <p className="text-xs text-muted-foreground">The CLI of each agent, by type; older is older than the newest the hub sees of that type</p>
      <table className="w-full text-sm">
        <thead>
          <tr className="text-left text-xs text-muted-foreground">
            <th className="pb-2 font-normal">Agent</th>
            <th className="pb-2 font-normal">Version</th>
            <th className="pb-2 font-normal max-sm:hidden">Machines</th>
            <th className="pb-2 text-right font-normal">Agents</th>
          </tr>
        </thead>
        <tbody>
          {totals.flatMap((type) =>
            type.versions.map((count, i) => (
              <tr key={`${type.agentType} ${count.version}`} className={cn(i === 0 && "border-t")} data-agent-type={type.agentType}>
                <td className="py-2 pr-4 align-top whitespace-nowrap">{i === 0 ? type.name : ""}</td>
                <td className="py-2 pr-4 whitespace-nowrap">
                  <span className="font-medium tabular-nums">{count.version || "Not reported"}</span>
                  {count.older && <span className="ml-2 rounded-full bg-muted px-1.5 py-px text-xs font-medium text-foreground/80">older</span>}
                  {!count.older && count.version && count.version === type.newest && type.versions.length > 1 && <span className="ml-2 text-xs text-muted-foreground">newest</span>}
                </td>
                <td className="max-w-0 py-2 pr-4 text-xs text-muted-foreground max-sm:hidden">
                  <span className="block truncate" title={count.machines.join(", ")}>
                    {count.machines.map((name, j) => (
                      <Fragment key={name}>
                        {j > 0 && ", "}
                        <span data-hub-host>{name}</span>
                      </Fragment>
                    ))}
                  </span>
                </td>
                <td className="py-2 text-right tabular-nums">{count.instances}</td>
              </tr>
            )),
          )}
        </tbody>
      </table>
      <div className="space-y-2 text-xs leading-5 text-muted-foreground">
        {progress ? (
          <div role="status" className="flex flex-wrap items-center gap-x-3 gap-y-2 text-foreground">
            <LoaderCircle className="size-4 animate-spin text-state-working" aria-hidden="true" />
            <span>
              Updating {progress.index + 1} of {progress.total}: {displayName(progress.instance)} ({cliName(progress.instance.agent_type)}), one at a time
            </span>
            <Button size="sm" variant="ghost" onClick={() => (stop.current = true)}>
              Stop after this one
            </Button>
          </div>
        ) : confirming && targets.length > 0 ? (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <span className="text-foreground">{agentConfirmText(targets)}</span>
            <span className="flex gap-2">
              <Button size="sm" autoFocus onClick={() => void run()}>
                <CircleArrowUp /> Update {targets.length}
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setConfirming(false)}>
                Cancel
              </Button>
            </span>
          </div>
        ) : (
          (targets.length > 0 || older.updating.length > 0) && (
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
              {targets.length > 0 && (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    setOutcomes(undefined);
                    setConfirming(true);
                  }}
                >
                  <CircleArrowUp /> Update the older agents
                </Button>
              )}
              <span>
                {[
                  targets.length > 0 && `${targets.length} can update from here, one at a time; each restarts once its task ends.`,
                  older.updating.length > 0 && `${older.updating.length} updating now.`,
                ]
                  .filter(Boolean)
                  .join(" ")}
              </span>
            </div>
          )
        )}
        {outcomes && (
          <div role="status" className="text-foreground">
            <p>{agentResultsText(outcomes) || "Nothing was updated."}</p>
            {failed.length > 0 && (
              <ul className="mt-1 space-y-0.5 text-destructive">
                {failed.map((outcome) => (
                  <li key={outcome.instance.id} className="[overflow-wrap:anywhere]">
                    {displayName(outcome.instance)}: {outcome.result === "failed" && outcome.error}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
        {cant.length > 0 && (
          <p>
            Can&apos;t update from here:{" "}
            {cant.map(({text, hosts}, i) => (
              <Fragment key={text}>
                {i > 0 && "; "}
                {text}
                {hosts.length > 0 && (
                  <>
                    {" ("}
                    {hosts.map((host, j) => (
                      <Fragment key={host}>
                        {j > 0 && ", "}
                        <span data-hub-host>{host}</span>
                      </Fragment>
                    ))}
                    {")"}
                  </>
                )}
              </Fragment>
            ))}
            .{older.off.length > 0 && " The ⋯ menu of each agent says how to allow updates."}
          </p>
        )}
      </div>
    </div>
  );
}

// machines names the hosts of instances, each once, sorted.
function machines(instances: HubInstance[]): string[] {
  return [...new Set(instances.map((instance) => instance.hostname ?? "").filter(Boolean))].sort((a, b) => a.localeCompare(b));
}
