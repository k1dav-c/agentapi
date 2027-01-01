"use client";

// The Usage page's Maintenance card: what looks after the fleet, a line
// each that opens in place: the Tendyard and CLI versions the agents run,
// the protocol drift and the insights. A line says at a glance whether it
// wants a look.

import {ChevronRight} from "lucide-react";
import {useMemo} from "react";
import {olderAgents} from "@/lib/agent-cli";
import type {HubDriftEntry, HubInstance} from "@/lib/hub";
import {fetchInsightsCSV} from "@/lib/hub-insights";
import {useHubSetting} from "@/lib/hub-settings";
import {versionTotals} from "@/lib/hub-version";
import {track} from "@/lib/insights";
import {cn} from "@/lib/utils";
import {DriftBody, driftGroups} from "./drift-card";
import {insightsHeadline, InsightsView, useInsights} from "./insights-card";
import {CardHeading, VersionsBody} from "./overview-cards";

// MaintenanceCard is nothing while no agent is connected and the hub has no
// drift or insights to show.
export function MaintenanceCard({
  root,
  instances,
  hubVersion,
  drift,
  onOpen,
  onInsightsSettings,
}: {
  root: string;
  instances: HubInstance[];
  hubVersion: string;
  // drift is the protocol drift the hub kept; undefined from a hub before
  // 6.2.
  drift?: readonly HubDriftEntry[];
  onOpen: (id: string) => void;
  // onInsightsSettings opens the hub settings' Insights section.
  onInsightsSettings?: () => void;
}) {
  const [range, setRange] = useHubSetting("insightsRange");
  const insights = useInsights(root, range);
  const groups = useMemo(() => driftGroups(instances, drift), [instances, drift]);
  const keys = groups.reduce((n, group) => n + group.keys.length, 0);
  const versions = useMemo(() => versionsLine(instances, hubVersion), [instances, hubVersion]);
  if (!versions && groups.length === 0 && !insights.body && !insights.error) return null;
  return (
    <section aria-labelledby="hub-maintenance">
      <CardHeading id="hub-maintenance" title="Maintenance">
        Versions, protocol changes and how the pages are used
      </CardHeading>
      <div className="mt-3 divide-y rounded-2xl border bg-card shadow-xs">
        {versions && (
          <Line id="versions" title="Versions" summary={versions.summary} attention={versions.attention}>
            <VersionsBody root={root} instances={instances} hubVersion={hubVersion} />
          </Line>
        )}
        {groups.length > 0 && (
          <Line id="drift" title="Protocol drift" summary={`${keys} ${keys === 1 ? "thing" : "things"} not understood`} attention>
            <DriftBody groups={groups} instances={instances} onOpen={onOpen} />
          </Line>
        )}
        {(insights.body || insights.error) && (
          <Line id="insights" title="Insights" summary={insights.body ? insightsHeadline(insights.body, range) : "Not available"}>
            {insights.body ? (
              <InsightsView
                body={insights.body}
                range={range}
                onRange={(next) => {
                  track("hub.insights_range", {variant: next});
                  setRange(next);
                }}
                onExport={() => fetchInsightsCSV(root, range)}
                onSettings={onInsightsSettings}
              />
            ) : (
              <p className="text-sm text-muted-foreground">Couldn&apos;t read the insights: {insights.error}</p>
            )}
          </Line>
        )}
      </div>
    </section>
  );
}

// versionsLine says at a glance which agents run something older: than the
// hub, or a CLI older than another agent's. Nothing without a connected
// agent.
function versionsLine(instances: HubInstance[], hubVersion: string): {summary: string; attention: boolean} | undefined {
  const totals = versionTotals(instances, hubVersion);
  if (totals.counted === 0) return undefined;
  const older = olderAgents(instances);
  const clis = older.targets.length + older.updating.length + older.off.length + older.fixed.length;
  const parts = [totals.older > 0 && `${totals.older} of ${totals.counted} older than the hub`, clis > 0 && `${clis} with an older CLI`].filter((part) => part !== false);
  if (parts.length > 0) return {summary: parts.join(" · "), attention: true};
  return {summary: `${totals.counted} ${totals.counted === 1 ? "agent" : "agents"} up to date`, attention: false};
}

// Line is one of the card's parts: its title and where it stands, and its
// details once opened, which the browser remembers. They stay mounted while
// closed: the updates the Versions ask for go on.
function Line({id, title, summary, attention = false, children}: {id: string; title: string; summary: string; attention?: boolean; children: React.ReactNode}) {
  const [opened, setOpened] = useHubSetting("maintenanceOpen");
  const open = opened.has(id);
  const toggle = () => {
    track("hub.card_fold", {variant: open ? "fold" : "unfold"});
    setOpened((last) => {
      const next = new Set(last);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  };
  return (
    <div data-maintenance={id}>
      <h4>
        <button
          type="button"
          onClick={toggle}
          aria-expanded={open}
          aria-controls={`hub-${id}-body`}
          className="flex w-full items-center gap-2 rounded-2xl px-4 py-3.5 text-left text-sm outline-none hover:bg-foreground/[0.02] focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset sm:px-5"
        >
          <ChevronRight aria-hidden="true" className={cn("size-4 shrink-0 text-muted-foreground transition-transform", open && "rotate-90")} />
          <span className="shrink-0 font-medium">{title}</span>
          <span className={cn("ml-auto flex min-w-0 items-center gap-2 text-right text-xs tabular-nums", attention ? "text-state-needs" : "text-muted-foreground")}>
            {attention && <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-state-needs" />}
            <span className="min-w-0">{summary}</span>
          </span>
        </button>
      </h4>
      <div id={`hub-${id}-body`} hidden={!open} className="px-4 pt-1 pb-5 sm:px-5">
        {children}
      </div>
    </div>
  );
}
