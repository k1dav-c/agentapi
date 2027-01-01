"use client";

// What the Usage page's cards share, their headings, and the AgentAPI
// versions the agents run, for the Maintenance card.

import {ChevronRight} from "lucide-react";
import {Fragment} from "react";
import type {HubInstance} from "@/lib/hub";
import {olderUpdates} from "@/lib/hub-update";
import {parseVersion, unsupportedVersion, versionTotals, type VersionRelation} from "@/lib/hub-version";
import {cn} from "@/lib/utils";
import {AgentVersions} from "./agent-update";
import {UpdateOlder} from "./update";
import {OlderMark} from "./version-tag";

// CardHeading is a card's title, with a note on what it counts.
export function CardHeading({id, title, children}: {id: string; title: string; children: React.ReactNode}) {
  return (
    <h3 id={id} className="flex items-center gap-2 text-[11px] font-semibold tracking-[0.08em] text-muted-foreground uppercase">
      {title}
      <span className="hidden font-normal tracking-normal normal-case text-muted-foreground/70 sm:inline">{children}</span>
    </h3>
  );
}

// Fold is whether a card is folded, and what folds or unfolds it; the
// page keeps it in the browser (overviewFolded).
export interface Fold {
  folded: boolean;
  onToggle: () => void;
}

// FoldHeading is the title of a card that folds: a button that folds it,
// the note, and while it is folded, its headline figure.
export function FoldHeading({
  id,
  title,
  note,
  fold,
  headline,
  children,
}: {
  id: string;
  title: string;
  note: string;
  fold?: Fold;
  headline: string;
  children?: React.ReactNode;
}) {
  if (!fold) {
    return (
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <CardHeading id={id} title={title}>
          {note}
        </CardHeading>
        {children}
      </div>
    );
  }
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
      <h3 id={id} className="flex min-w-0 items-center gap-2 text-[11px] font-semibold tracking-[0.08em] text-muted-foreground uppercase">
        <button
          type="button"
          onClick={fold.onToggle}
          aria-expanded={!fold.folded}
          aria-controls={`${id}-body`}
          className="-ml-1 flex items-center gap-1 rounded px-1 py-0.5 uppercase outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          <ChevronRight aria-hidden="true" className={cn("size-3.5 shrink-0 transition-transform", !fold.folded && "rotate-90")} />
          {title}
        </button>
        <span className="hidden truncate font-normal tracking-normal normal-case text-muted-foreground/70 sm:inline">{note}</span>
      </h3>
      {fold.folded ? <span className="ml-auto text-sm font-semibold tabular-nums">{headline}</span> : children}
    </div>
  );
}

// What a version that isn't older is to the hub's, next to it in the
// Versions card.
const relationNote: Partial<Record<VersionRelation, string>> = {same: "the hub's", newer: "newer than the hub"};

// VersionsBody is the AgentAPI versions of the agents the hub follows: how
// many run each, on which machines, and how many run an older one than the
// hub, with a button that updates those it can and how to update the
// others; then their agents' CLI versions (AgentVersions).
export function VersionsBody({root, instances, hubVersion}: {root: string; instances: HubInstance[]; hubVersion: string}) {
  const totals = versionTotals(instances, hubVersion);
  const release = parseVersion(hubVersion) !== undefined;
  const older = olderUpdates(instances, hubVersion);
  const byHand = older.blocked.length + older.off.length + older.unsupported.length;
  return (
    <div>
      <p className="text-xs text-muted-foreground">
        {release ? `The Tendyard version of each agent; the hub runs v${hubVersion}` : "The hub is a development build, so no version counts as older"}
      </p>
      <div className={cn("mt-4 grid gap-6", release && "md:grid-cols-[auto_minmax(0,1fr)]")}>
        {release && (
          <div className="flex flex-wrap items-end gap-x-8 gap-y-3 md:flex-col md:items-start md:border-r md:pr-8">
            <div>
              <p className="text-xs text-muted-foreground">Older than the hub</p>
              <p className={cn("text-3xl font-semibold tracking-tight tabular-nums", totals.older === 0 && "text-muted-foreground/50")}>{totals.older}</p>
            </div>
            <p className="text-xs text-muted-foreground">
              of {totals.counted} connected {totals.counted === 1 ? "agent" : "agents"}
            </p>
          </div>
        )}
        <table className="w-full text-sm">
          <thead>
            <tr className="text-left text-xs text-muted-foreground">
              <th className="pb-2 font-normal">Version</th>
              <th className="pb-2 font-normal">Machines</th>
              <th className="pb-2 text-right font-normal">Agents</th>
            </tr>
          </thead>
          <tbody>
            {totals.versions.map((count) => (
              <tr key={count.version} className="border-t">
                <td className="py-2 pr-4 whitespace-nowrap">
                  <span className="font-medium tabular-nums">{count.version ? `v${count.version}` : "Not reported"}</span>
                  {count.relation === "older" && <OlderMark unsupported={unsupportedVersion(count.version)} className="ml-2 text-xs" />}
                  {relationNote[count.relation] && <span className="ml-2 text-xs text-muted-foreground">{relationNote[count.relation]}</span>}
                </td>
                <td className="max-w-0 py-2 pr-4 text-xs text-muted-foreground">
                  <span className="block truncate" title={count.machines.join(", ")}>
                    {count.machines.map((name, i) => (
                      <Fragment key={name}>
                        {i > 0 && ", "}
                        <span data-hub-host>{name}</span>
                      </Fragment>
                    ))}
                  </span>
                </td>
                <td className="py-2 text-right tabular-nums">{count.instances}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {totals.older > 0 && (
          <div className="space-y-2 text-xs leading-5 text-muted-foreground md:col-span-2 md:border-t md:pt-4">
            <UpdateOlder root={root} older={older} />
            {byHand > 0 && (
              <p>
                To update: <code className="font-mono text-[12px] text-foreground">sudo agentapi update --restart</code> on each machine (no{" "}
                <code className="font-mono text-[12px] text-foreground">sudo</code> if the binary is yours).
              </p>
            )}
          </div>
        )}
        <AgentVersions root={root} instances={instances} />
      </div>
    </div>
  );
}
