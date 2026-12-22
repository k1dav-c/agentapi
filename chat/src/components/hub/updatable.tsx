"use client";

import {Fragment, useEffect, useState, type ReactNode} from "react";
import {CircleArrowUp, CircleX, LoaderCircle, TriangleAlert} from "lucide-react";
import {toast} from "sonner";
import {CopyCommand} from "@/components/copy-command";
import {Button} from "@/components/ui/button";
import {Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle} from "@/components/ui/dialog";
import {DropdownMenuItem} from "@/components/ui/dropdown-menu";
import {displayName, type HubInstance} from "@/lib/hub";
import {ALLOW_UPDATE_LINE} from "@/lib/hub-update";
import type {CantReason, Updatable, UpdatableAction, UpdatableAnswer, UpdateWhen} from "@/lib/hub-updatable";
import type {InsightsDialog} from "@/lib/insights-dialog";
import {useHubFunnel} from "./use-funnel";

// The parts the hub's two updates share (lib/hub-updatable.ts): Tendyard's
// (update.tsx) and the agent CLI's (agent-update.tsx) each give them an
// Updatable and their own words.

// cancelUpdatable cancels an instance's update that waits for its agent to be
// idle; the change comes back on the event stream, an error as a toast.
export async function cancelUpdatable<U>(updatable: Updatable<U>, root: string, id: string) {
  const answer = await updatable.cancel(root, id);
  if (!answer.ok) toast.error("Couldn't cancel the update", {description: answer.error});
}

export function ItemText({title, note}: {title: string; note?: string}) {
  return (
    <span className="flex min-w-0 flex-col">
      <span>{title}</span>
      {note && <span className="truncate text-xs text-muted-foreground">{note}</span>}
    </span>
  );
}

// UpdatableMenuItem is a row's ⋯ menu item for an update: Cancel while it
// waits for the agent, one under way, else the update (or why it can't,
// in the dialog), with note under it.
export function UpdatableMenuItem<U>({
  instance,
  updatable,
  action,
  noun,
  note,
  onOpen,
  onCancel,
}: {
  instance: HubInstance;
  updatable: Updatable<U>;
  action: UpdatableAction<U>;
  // What the items name: "the update", "the Claude Code update".
  noun: {cancel: string; updating: string; update: string};
  note?: string;
  onOpen: () => void;
  onCancel: () => void;
}) {
  switch (action.kind) {
    case "cancel":
      return (
        <DropdownMenuItem onSelect={onCancel}>
          <CircleX /> <ItemText title={`Cancel ${noun.cancel}`} note="It waits for the task to finish" />
        </DropdownMenuItem>
      );
    case "busy":
      return (
        <DropdownMenuItem disabled>
          <LoaderCircle className="animate-spin" /> <ItemText title={`${noun.updating}…`} note={updatable.badge(action.update, instance).label} />
        </DropdownMenuItem>
      );
    default:
      return (
        <DropdownMenuItem onSelect={onOpen}>
          <CircleArrowUp /> <ItemText title={`${noun.update}…`} note={note} />
        </DropdownMenuItem>
      );
  }
}

export function ErrorAlert({error}: {error: string}) {
  if (!error) return null;
  return (
    <p role="alert" className="flex items-start gap-1.5 text-sm text-destructive">
      <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" /> <span className="min-w-0 [overflow-wrap:anywhere]">{error}</span>
    </p>
  );
}

export const Path = ({children}: {children: ReactNode}) => <code className="font-mono text-[12.5px] [overflow-wrap:anywhere]">{children}</code>;

// hostOf is the instance's machine, in an element of its own, as the rows
// name it.
export function hostOf(instance: HubInstance): ReactNode {
  return instance.hostname ? <span data-hub-host>{instance.hostname}</span> : "its machine";
}

// The props the dialog gives its body.
export interface UpdatableBodyProps {
  sending: boolean;
  error: string;
  onUpdate: (when: UpdateWhen) => void;
  onCancel: () => void;
}

// ConfirmUpdate ends the confirm step: why the last attempt failed, the
// error of this one, and the two buttons, Update when idle the default.
export function ConfirmUpdate({failed, sending, error, onUpdate}: {failed?: string} & Omit<UpdatableBodyProps, "onCancel">) {
  return (
    <>
      {failed && <p className="text-sm text-muted-foreground [overflow-wrap:anywhere]">The last attempt failed: {failed}</p>}
      <ErrorAlert error={error} />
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
}

// UpdatesOff says that the instance's machine has updates from the hub
// off, and the line that turns them on.
export function UpdatesOff({instance, description}: {instance: HubInstance; description: string}) {
  const host = hostOf(instance);
  return (
    <>
      <DialogHeader>
        <DialogTitle>Updates from the hub are off on {host}</DialogTitle>
        <DialogDescription>{description}</DialogDescription>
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
}

// UpdateUnderWay is the update under way, with Cancel while it waits for
// the agent.
export function UpdateUnderWay({title, detail, cancellable, error, onCancel}: {title: string; detail: string; cancellable: boolean; error: string; onCancel: () => void}) {
  return (
    <>
      <DialogHeader>
        <DialogTitle>{title}</DialogTitle>
        <DialogDescription>{detail}.</DialogDescription>
      </DialogHeader>
      <ErrorAlert error={error} />
      {cancellable && (
        <DialogFooter>
          <Button variant="outline" className="h-10" onClick={onCancel}>
            <CircleX /> Cancel the update
          </Button>
        </DialogFooter>
      )}
    </>
  );
}

// NoUpdate is the dialog of an instance the hub has nothing to offer for.
export function NoUpdate({title, detail}: {title: string; detail: string}) {
  return (
    <DialogHeader>
      <DialogTitle>{title}</DialogTitle>
      <DialogDescription>{detail}</DialogDescription>
    </DialogHeader>
  );
}

// UpdatableDialog confirms an instance's update and sends it, or shows why
// it can't (body, as the summary has it now); upToDate is what a toast says
// when the instance runs the latest release already.
export function UpdatableDialog<U>({
  updatable,
  instance,
  root,
  open,
  onOpenChange,
  upToDate,
  body,
  insights,
}: {
  updatable: Updatable<U>;
  instance: HubInstance;
  root: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  upToDate: (instance: HubInstance) => string;
  body: (props: UpdatableBodyProps) => ReactNode;
  // insights: the dialog's funnel, and what records each answer.
  insights: {dialog: InsightsDialog; onAnswer: (answer: UpdatableAnswer) => void};
}) {
  const funnel = useHubFunnel(insights.dialog, open);
  const close = (next: boolean) => {
    if (!next) funnel.closing();
    onOpenChange(next);
  };
  const [sending, setSending] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    if (open) setError("");
  }, [open]);
  const update = async (when: UpdateWhen) => {
    setSending(true);
    setError("");
    const answer = await updatable.request(root, instance.id, when);
    setSending(false);
    insights.onAnswer(answer);
    if (!answer.ok) {
      funnel.failed(answer);
      setError(answer.error);
      return;
    }
    funnel.done();
    // The chip in its row shows the update from here on.
    onOpenChange(false);
    if (answer.upToDate) toast.info(upToDate(instance));
  };
  const cancel = async () => {
    const answer = await updatable.cancel(root, instance.id);
    if (answer.ok) close(false);
    else setError(answer.error);
  };
  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent
        className="max-h-[90dvh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-lg"
        // The focus starts on Update when idle, not on Update now: Enter
        // shouldn't interrupt a task.
        onOpenAutoFocus={(event) => {
          const idle = (event.currentTarget as HTMLElement).querySelector<HTMLElement>("[data-update-idle]");
          if (!idle) return;
          event.preventDefault();
          idle.focus();
        }}
      >
        {body({sending, error, onUpdate: (when) => void update(when), onCancel: () => void cancel()})}
      </DialogContent>
    </Dialog>
  );
}

// The Versions card's parts for the older ones.

// OlderOffer is the button that starts updating the older ones, and how
// many can and are under way; nothing when neither.
export function OlderOffer({label, progress, onStart}: {label: string; progress: (string | false)[]; onStart?: () => void}) {
  const said = progress.filter(Boolean).join(" ");
  if (!said) return null;
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
      {onStart && (
        <Button size="sm" variant="outline" onClick={onStart}>
          <CircleArrowUp /> {label}
        </Button>
      )}
      <span>{said}</span>
    </div>
  );
}

// ConfirmOlder asks before the hub updates n of them.
export function ConfirmOlder({text, n, sending = false, onConfirm, onCancel}: {text: string; n: number; sending?: boolean; onConfirm: () => void; onCancel: () => void}) {
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
      <span className="text-foreground">{text}</span>
      <span className="flex gap-2">
        <Button size="sm" autoFocus disabled={sending} onClick={onConfirm}>
          {sending ? <LoaderCircle className="animate-spin" /> : <CircleArrowUp />} Update {n}
        </Button>
        <Button size="sm" variant="ghost" disabled={sending} onClick={onCancel}>
          Cancel
        </Button>
      </span>
    </div>
  );
}

// OlderResults says how the updates ended, with each that failed.
export function OlderResults({text, failures}: {text: string; failures: {instance: HubInstance; error: string}[]}) {
  return (
    <div role="status" className="text-foreground">
      <p>{text}</p>
      {failures.length > 0 && (
        <ul className="mt-1 space-y-0.5 text-destructive">
          {failures.map(({instance, error}) => (
            <li key={instance.id} className="[overflow-wrap:anywhere]">
              {displayName(instance)}: {error}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

// CantUpdate says which older ones the hub can't update and why, naming
// their machines; fix says where to look.
export function CantUpdate({reasons, fix}: {reasons: CantReason[]; fix: string}) {
  if (reasons.length === 0) return null;
  return (
    <p>
      Can&apos;t update from here:{" "}
      {reasons.map(({text, hosts}, i) => (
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
      .{fix && ` ${fix}`}
    </p>
  );
}
