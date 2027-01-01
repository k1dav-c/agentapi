"use client";

import {useMemo} from "react";
import type {HubDriftEntry, HubInstance} from "@/lib/hub";
import {providerName} from "@/lib/hub-providers";
import {useHubSetting} from "@/lib/hub-settings";
import {currentSpend} from "@/lib/hub-spend";
import {track} from "@/lib/insights";
import {usesOtherProviders} from "@/lib/provider-usage";
import {ActivityCard} from "./activity-card";
import {DriftCard} from "./drift-card";
import {InsightsCard} from "./insights-card";
import {LimitsCard} from "./limits-card";
import {ProvidersCard, SpendCard, TokensCard, VersionsCard, WorkCard, type Fold} from "./overview-cards";
import {PageFrame} from "./page-frame";
import {TrendsCard} from "./trends-card";
import {useHubProviders} from "./use-hub-providers";
import {useMachineUsage} from "./use-machine-usage";

// useProviderNames is the names of the hub's model providers by their IDs,
// for the Providers card: read when wanted (an agent used a provider besides
// its own). Until the hub answers, or if it doesn't, the card shows IDs.
function useProviderNames(root: string, wanted: boolean): ReadonlyMap<string, string> | undefined {
  const providers = useHubProviders(root, wanted).loaded?.data?.providers;
  return useMemo(() => providers && new Map(providers.map((provider) => [provider.id, providerName(provider)])), [providers]);
}

// UsagePage is what the agents used: how close each account is to its
// limits, what they spent and on what, and how much they worked. Below it,
// what looks after the fleet: protocol drift, the insights, the versions.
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
        <SpendCard instances={instances} onOpen={onOpen} fold={fold("spend")} machineUsage={machineUsage} />
        <TokensCard instances={instances} onOpen={onOpen} fold={fold("tokens")} machineUsage={machineUsage} />
        <ProvidersCard instances={instances} names={providerNames} fold={fold("providers")} />
        <WorkCard instances={instances} onOpen={onOpen} fold={fold("work")} />
        <ActivityCard root={root} fold={fold("activity")} />
        <TrendsCard root={root} fold={fold("trends")} providerNames={providerNames} />
        <DriftCard instances={instances} kept={drift} onOpen={onOpen} fold={fold("drift")} />
        <InsightsCard root={root} fold={fold("insights")} onSettings={onInsightsSettings} />

        <VersionsCard root={root} instances={instances} hubVersion={hubVersion} />
      </div>
    </PageFrame>
  );
}
