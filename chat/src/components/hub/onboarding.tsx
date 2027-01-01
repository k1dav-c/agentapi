"use client";

import {cn} from "@/lib/utils";
import {JoinMachine} from "./join-machine";

// Onboarding shows how to connect the first agents: once per machine.
export function Onboarding({root, onAdd, compact = false}: {root: string; onAdd: () => void; compact?: boolean}) {
  const steps: {title: string; body: string; join?: boolean}[] = [
    {
      title: "Join each machine",
      body: "Once per machine: run the command there, or give the prompt to its agent. It writes the hub into ~/.agentapi/config.yaml, so the agents join on every start.",
      join: true,
    },
    {title: "Restart the agents once", body: "Agents running already show up within a second; ones started before 1.2 join on their next start."},
  ];
  return (
    <div className={cn("hub-rise", compact ? "px-4 py-6" : "")}>
      {compact && (
        <>
          <p className="text-base font-semibold tracking-tight">Connect your first agent</p>
          <p className="mt-1 text-sm text-muted-foreground">Each machine joins once; its agents stay after restarts.</p>
        </>
      )}
      <ol className={cn("space-y-3", compact ? "mt-5" : "mt-8")}>
        {steps.map((step, i) => (
          <li key={step.title} className="flex gap-3.5 rounded-2xl border bg-card p-4 shadow-xs">
            <span className="flex size-7 shrink-0 items-center justify-center rounded-full bg-primary text-xs font-semibold text-primary-foreground tabular-nums">{i + 1}</span>
            <div className="min-w-0 flex-1">
              <p className="text-sm font-semibold">{step.title}</p>
              <p className="mt-0.5 text-sm text-muted-foreground">{step.body}</p>
              {step.join && (
                <div className="mt-4">
                  <JoinMachine root={root} />
                </div>
              )}
            </div>
          </li>
        ))}
      </ol>
      <p className="mt-5 text-sm text-muted-foreground">
        Can&apos;t run <code className="font-mono text-[12.5px]">hub join</code> there?{" "}
        <button type="button" onClick={onAdd} className="font-medium text-foreground underline underline-offset-4 hover:no-underline">
          Add an agent by its URL
        </button>
        .
      </p>
    </div>
  );
}
