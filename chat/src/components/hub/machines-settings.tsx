"use client";

import {useCallback, useEffect, useState} from "react";
import {KeyRound, RefreshCw} from "lucide-react";
import {toast} from "sonner";
import {Button} from "@/components/ui/button";
import {CopyCommand} from "@/components/copy-command";
import {getErrorMessage} from "@/lib/error-utils";
import {newJoinCode, type JoinCode} from "@/lib/hub-join";
import {fetchMachines, machineStateLabel, revokeMachine, sharedSecretNote, type MachineStatus, type MachinesBody} from "@/lib/hub-machine-keys";
import {useLoaded, type Loaded} from "@/lib/use-loaded";
import {cn} from "@/lib/utils";

// MachinesSettings is the Machines section of the hub's settings: which
// machines sign with a key of their own, which still with the shared
// secret, and the revoked ones, with Revoke and a join code for each.
export function MachinesSettings({root, headingRef}: {root: string; headingRef?: React.Ref<HTMLHeadingElement>}) {
  const [machines, load] = useLoaded(useCallback(() => fetchMachines(root), [root]));
  useEffect(() => load(), [load]);
  return (
    <MachinesSettingsView
      machines={machines}
      headingRef={headingRef}
      onReload={load}
      onRevoke={async (name) => {
        try {
          await revokeMachine(root, name);
          load();
        } catch (error) {
          toast.error(`Couldn't revoke ${name}`, {description: getErrorMessage(error)});
        }
      }}
      onNewCode={(machine) => newJoinCode(root, machine)}
    />
  );
}

const dateTime = (at: string | undefined) => (at ? new Date(at).toLocaleString() : undefined);

// MachinesSettingsView draws the section from what was read.
export function MachinesSettingsView({
  machines,
  headingRef,
  onReload,
  onRevoke,
  onNewCode,
}: {
  machines: Loaded<MachinesBody> | null;
  headingRef?: React.Ref<HTMLHeadingElement>;
  onReload: () => void;
  onRevoke: (name: string) => Promise<void>;
  onNewCode: (machine?: string) => Promise<JoinCode>;
}) {
  const [code, setCode] = useState<JoinCode | null>(null);
  const [confirming, setConfirming] = useState<string | null>(null);
  const body = machines?.data;
  const makeCode = async (machine?: string) => {
    try {
      setCode(await onNewCode(machine));
    } catch (error) {
      toast.error("Couldn't make a join code", {description: getErrorMessage(error)});
    }
  };
  return (
    <section aria-labelledby="hub-settings-machines" aria-busy={machines?.state === "loading"} className="space-y-3">
      <div className="flex items-start gap-3">
        <div className="min-w-0 flex-1">
          <h3 id="hub-settings-machines" ref={headingRef} tabIndex={-1} className="text-base font-semibold outline-none">
            Machines
          </h3>
          <p className="text-sm text-muted-foreground">
            Each machine signs its events, its provider sync and its launcher&apos;s token requests with a key of its own. A join code gives a machine its key.
          </p>
        </div>
        <Button type="button" variant="ghost" size="icon" onClick={onReload} aria-label="Read the machines again">
          <RefreshCw />
        </Button>
      </div>
      {machines?.state === "error" && !body && <p className="text-sm text-destructive">Couldn&apos;t read the machines: {getErrorMessage(machines.error)}</p>}
      {body && <p className="text-sm">{sharedSecretNote(body)}</p>}
      {body && body.machines.length > 0 && (
        <ul className="divide-y rounded-lg border">
          {body.machines.map((machine) => (
            <MachineRow
              key={machine.name}
              machine={machine}
              confirming={confirming === machine.name}
              onAsk={() => setConfirming(machine.name)}
              onCancel={() => setConfirming(null)}
              onRevoke={async () => {
                setConfirming(null);
                await onRevoke(machine.name);
              }}
              onNewCode={() => void makeCode(machine.name)}
            />
          ))}
        </ul>
      )}
      <div className="flex justify-end">
        <Button type="button" variant="outline" size="sm" onClick={() => void makeCode()}>
          <KeyRound /> New join code
        </Button>
      </div>
      {code && (
        <div className="space-y-1 rounded-lg border bg-muted/40 p-3 text-sm">
          <p>
            {code.machine ? `A join code for ${code.machine} alone` : "A join code for a new machine, or one on the shared secret"}, until {dateTime(code.expires_at)}. On
            the machine, run <code className="font-mono text-[12px]">agentapi hub join</code> with the flags it joined with, and this in the environment:
          </p>
          <CopyCommand text={`export AGENTAPI_HUB_JOIN_CODE='${code.code}'`} />
        </div>
      )}
    </section>
  );
}

// MachineRow is a machine: its name, state, key's fingerprint and when it
// last signed, with Revoke (asked twice) and a join code for it alone.
function MachineRow({
  machine,
  confirming,
  onAsk,
  onCancel,
  onRevoke,
  onNewCode,
}: {
  machine: MachineStatus;
  confirming: boolean;
  onAsk: () => void;
  onCancel: () => void;
  onRevoke: () => Promise<void>;
  onNewCode: () => void;
}) {
  const details = [
    machine.fingerprint && `key ${machine.fingerprint}`,
    machine.issued_at && `issued ${dateTime(machine.issued_at)}`,
    machine.revoked_at && `revoked ${dateTime(machine.revoked_at)}`,
    machine.last_used && `last signed ${dateTime(machine.last_used)}`,
    machine.usage_reported_at && `usage reported ${dateTime(machine.usage_reported_at)}`,
  ].filter(Boolean);
  return (
    <li className="flex flex-col gap-x-3 gap-y-1 px-3 py-2.5 sm:flex-row sm:items-center sm:py-2">
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm font-medium">
          <span className="min-w-0 [overflow-wrap:anywhere]">{machine.name}</span>
          <span
            className={cn(
              "shrink-0 rounded-full px-2 py-0.5 text-[11px] font-medium whitespace-nowrap",
              machine.state === "own_key" && "bg-state-ready/15 text-state-ready",
              machine.state === "shared_secret" && "bg-state-needs/15 text-state-needs",
              machine.state === "revoked" && "bg-muted text-muted-foreground",
            )}
          >
            {machineStateLabel(machine.state)}
          </span>
        </p>
        {details.length > 0 && <p className="mt-0.5 text-xs text-muted-foreground [overflow-wrap:anywhere]">{details.join(" · ")}</p>}
      </div>
      {confirming ? (
        <div className="flex flex-wrap items-center justify-end gap-1 sm:max-w-1/2">
          <span className="min-w-0 flex-1 basis-40 text-xs [overflow-wrap:anywhere]">Refuse {machine.name} from now on?</span>
          <Button type="button" variant="destructive" size="sm" onClick={() => void onRevoke()}>
            Revoke
          </Button>
          <Button type="button" variant="ghost" size="sm" onClick={onCancel}>
            Cancel
          </Button>
        </div>
      ) : (
        <div className="flex shrink-0 items-center gap-1 max-sm:-ml-3">
          <Button type="button" variant="ghost" size="sm" onClick={onNewCode}>
            Join code
          </Button>
          {machine.state !== "revoked" && (
            <Button type="button" variant="ghost" size="sm" className="text-destructive" onClick={onAsk}>
              Revoke…
            </Button>
          )}
        </div>
      )}
    </li>
  );
}
