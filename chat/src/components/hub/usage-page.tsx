"use client";

import {useMemo} from "react";
import type {HubDriftEntry, HubInstance} from "@/lib/hub";
import {providerName} from "@/lib/hub-providers";
import {useHubSetting} from "@/lib/hub-settings";
import {currentSpend} from "@/lib/hub-spend";
import {track} from "@/lib/insights";
import {usesOtherProviders} from "@/lib/provider-usage";
import {LimitsCard} from "./limits-card";
import {MaintenanceCard} from "./maintenance-card";
import type {Fold} from "./overview-cards";
import {PageFrame} from "./page-frame";
import {UsageCard} from "./usage-card";
import {useHubProviders} from "./use-hub-providers";
import {useMachineUsage} from "./use-machine-usage";
import {WorkCard} from "./work-card";

// useProviderNames is the names of the hub's model providers by their IDs,
// for the Spend & tokens card: read when wanted (an agent used a provider besides
// its own). Until the hub answers, or if it doesn't, the card shows IDs.
function useProviderNames(root: string, wanted: boolean): ReadonlyMap<string, string> | undefined {
  const providers = useHubProviders(root, wanted).loaded?.data?.providers;
  return useMemo(() => providers && new Map(providers.map((provider) => [provider.id, providerName(provider)])), [providers]);
}

// UsagePage is what the agents used: how close each account is to its
// limits, what they spent and on what, how much they worked, and what looks
// after the fleet.
export function UsagePage({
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
  // The cards folded, by key; the browser keeps them.
  const [folded, setFolded] = useHubSetting("overviewFolded");
  const fold = (key: string): Fold => ({
    folded: folded.has(key),
    onToggle: () => {
      track("hub.card_fold", {variant: folded.has(key) ? "unfold" : "fold"});
      setFolded((previous) => {
        const next = new Set(previous);
        if (!next.delete(key)) next.add(key);
        return next;
      });
    },
  });
  const machineUsage = useMachineUsage(root);
  const providerNames = useProviderNames(root, instances.some((instance) => usesOtherProviders(currentSpend(instance)?.providers)));
  return (
    <PageFrame title="Usage" note="Limits, spend and work of every agent.">
      {/* Two columns once each has the room of a card. */}
      <div className="gap-8 @min-[82rem]:columns-2 [&>section]:mt-0 [&>section]:mb-10 [&>section]:break-inside-avoid">
        <LimitsCard root={root} fold={fold("limits")} />
        <UsageCard root={root} instances={instances} machineUsage={machineUsage} onOpen={onOpen} fold={fold("usage")} providerNames={providerNames} />
        <WorkCard root={root} instances={instances} onOpen={onOpen} fold={fold("work")} />
        <MaintenanceCard root={root} instances={instances} hubVersion={hubVersion} drift={drift} onOpen={onOpen} onInsightsSettings={onInsightsSettings} />
      </div>
    </PageFrame>
  );
}
