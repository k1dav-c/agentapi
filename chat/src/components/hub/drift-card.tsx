"use client";

import {Fragment} from "react";
import {Unplug} from "lucide-react";
import {AgentMark} from "@/components/agent-mark";
import {displayName, type HubDriftEntry, type HubInstance} from "@/lib/hub";
import {agentLabel, driftKindLabel, fleetDrift, keptDrift, isLogKind} from "@/lib/drift";
import {FoldHeading, type Fold} from "./overview-cards";

// How many instances a key names before "and n more".
const NAMED = 3;

// DriftCard is the protocol drift of every agent the hub follows: by agent
// and CLI version, what their CLIs sent or their session logs held that
// this Tendyard doesn't understand, and which agents see each, which open
// them. kept is the drift the hub kept for 30 days, across restarts (the
// stream's drift event); a hub before 6.2 sends none, and the card shows the
// instances' summaries'. Nothing without any.
export function DriftCard({
  instances,
  kept,
  onOpen,
  fold,
}: {
  instances: HubInstance[];
  kept?: readonly HubDriftEntry[];
  onOpen: (id: string) => void;
  fold?: Fold;
}) {
  const groups = kept ? keptDrift(kept) : fleetDrift(instances);
  if (groups.length === 0) return null;
  const byID = new Map(instances.map((instance) => [instance.id, instance]));
  const keys = groups.reduce((n, group) => n + group.keys.length, 0);
  const affected = new Set(groups.flatMap((group) => group.instances)).size;
  return (
    <section className="mt-10" aria-labelledby="hub-drift" data-hub-drift>
      <FoldHeading
        id="hub-drift"
        title="Protocol drift"
        note="What the agents' CLIs sent that this Tendyard doesn't understand"
        fold={fold}
        headline={`${keys} ${keys === 1 ? "key" : "keys"}`}
      />
      {!fold?.folded && (
        <div id="hub-drift-body" className="mt-3 space-y-5 rounded-2xl border bg-card p-5 shadow-xs">
          <p className="text-xs text-muted-foreground">
            {affected} {affected === 1 ? "agent sees" : "agents see"} it. A CLI that changed its protocol shows here first; Tendyard skips what it
            doesn&apos;t understand, and a newer release may read it.
          </p>
          {groups.map((group) => (
            <div key={`${group.agent} ${group.version}`} data-drift-group={`${group.agent} ${group.version}`}>
              <p className="flex items-center gap-2 text-sm">
                <AgentMark agentType={group.agent} className="size-3.5 shrink-0" />
                <span className="font-medium">{agentLabel(group.agent)}</span>
                <span className="font-mono text-xs text-muted-foreground tabular-nums">{group.version || "version unknown"}</span>
                <span className="ml-auto text-xs text-muted-foreground tabular-nums">
                  {group.instances.length} {group.instances.length === 1 ? "agent" : "agents"}
                </span>
              </p>
              <table className="mt-2 w-full table-fixed text-sm">
                <colgroup>
                  <col className="w-20 sm:w-28" />
                  <col />
                  <col className="w-1/4 sm:w-[34%]" />
                  <col className="w-12" />
                </colgroup>
                <thead className="sr-only">
                  <tr>
                    <th>Kind</th>
                    <th>Key</th>
                    <th>Seen by</th>
                    <th>Times</th>
                  </tr>
                </thead>
                <tbody>
                  {group.keys.map((key) => {
                    const named = key.instances.slice(0, NAMED);
                    const more = key.instances.length - named.length;
                    return (
                      <tr key={`${key.kind} ${key.key}`} className="border-t align-baseline" data-drift-key>
                        <td className="py-1.5 pr-3 text-xs whitespace-nowrap text-muted-foreground" title={isLogKind(key.kind) ? "In the session logs" : "From the CLI"}>
                          {driftKindLabel(key.kind)}
                        </td>
                        <td className="max-w-0 py-1.5 pr-3">
                          <code className="block truncate font-mono text-[12px]" title={key.key}>
                            {key.key}
                          </code>
                        </td>
                        <td className="max-w-0 py-1.5 pr-3 text-xs text-muted-foreground">
                          <span className="block truncate">
                            {named.map((id, i) => {
                              const instance = byID.get(id);
                              return (
                                <Fragment key={id}>
                                  {i > 0 && ", "}
                                  <button
                                    type="button"
                                    onClick={() => onOpen(id)}
                                    className="rounded text-foreground underline-offset-4 outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
                                  >
                                    {instance ? displayName(instance) : id}
                                  </button>
                                </Fragment>
                              );
                            })}
                            {more > 0 && ` and ${more} more`}
                          </span>
                        </td>
                        <td className="py-1.5 text-right text-xs text-muted-foreground tabular-nums" title={`Seen ${key.count} times, last ${new Date(key.lastSeen).toLocaleString()}`}>
                          ×{key.count}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}

// driftTitle says what a row's DriftMark means.
export function driftTitle(count: number): string {
  return `Protocol drift: its agent sent ${count} ${count === 1 ? "thing" : "things"} this Tendyard doesn't understand`;
}

// DriftMark is the mark of a row whose agent has protocol drift (count
// keys); the Usage page's Protocol drift card says what.
export function DriftMark({count}: {count: number}) {
  return (
    <span className="flex shrink-0 items-center text-state-needs/80" title={driftTitle(count)} data-drift-mark={count}>
      <Unplug aria-hidden="true" className="size-3" />
    </span>
  );
}
