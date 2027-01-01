"use client";

import {useEffect, useState} from "react";
import {getErrorMessage} from "@/lib/error-utils";
import {fetchInsights, setInsightsSwitch} from "@/lib/hub-insights";
import {Switch} from "./switch";

// InsightsSettings is the settings' Insights section: what the insights
// keep, and the switch that turns them off (PUT /api/insights/settings).
// enabled is the switch as the hub's stream said; undefined until it does,
// when the section reads the summary instead. onChanged hears the hub's
// answer to a change.
export function InsightsSettings({
  root,
  enabled,
  onChanged,
  headingRef,
}: {
  root: string;
  enabled: boolean | undefined;
  onChanged?: (enabled: boolean) => void;
  headingRef?: React.Ref<HTMLHeadingElement>;
}) {
  const [read, setRead] = useState<boolean | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    if (enabled !== undefined) return;
    let live = true;
    fetchInsights(root, "7d")
      .then((body) => live && setRead(body.enabled))
      .catch((failure: unknown) => live && setError(getErrorMessage(failure)));
    return () => {
      live = false;
    };
  }, [root, enabled]);
  const change = async (next: boolean) => {
    setBusy(true);
    setError("");
    try {
      const state = await setInsightsSwitch(root, next);
      setRead(state.enabled);
      onChanged?.(state.enabled);
    } catch (failure) {
      setError(getErrorMessage(failure));
    } finally {
      setBusy(false);
    }
  };
  return <InsightsSettingsView enabled={enabled ?? read} busy={busy} error={error} headingRef={headingRef} onChange={(next) => void change(next)} />;
}

// InsightsSettingsView draws the section: enabled undefined is not known
// yet.
export function InsightsSettingsView({
  enabled,
  busy,
  error,
  headingRef,
  onChange,
}: {
  enabled: boolean | undefined;
  busy: boolean;
  error: string;
  headingRef?: React.Ref<HTMLHeadingElement>;
  onChange: (enabled: boolean) => void;
}) {
  const on = enabled ?? true;
  return (
    <section aria-labelledby="hub-settings-insights" className="space-y-3">
      <div>
        <h3 id="hub-settings-insights" ref={headingRef} tabIndex={-1} className="text-base font-semibold outline-none">
          Insights
        </h3>
        <p className="text-sm text-muted-foreground">
          Which features of the chat and this page get used, and where they get stuck, for the Usage page&apos;s Insights card.
        </p>
      </div>
      <label className="flex items-center justify-between gap-4 rounded-xl border p-3">
        <span className="min-w-0">
          <span className="block text-sm font-medium">Keep insights</span>
          <span className="block text-xs text-muted-foreground">Off, the hub and its instances drop them, and pages stop sending.</span>
        </span>
        <Switch label="Keep insights" on={on} disabled={busy || enabled === undefined} onChange={onChange} />
      </label>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <dl className="space-y-2 text-sm">
        <div>
          <dt className="font-medium">What it keeps</dt>
          <dd className="text-muted-foreground">Counts of the features used and of the friction met (errors, limit stops, failed turns, restarts), by day, device (phone or desktop) and frame.</dd>
        </div>
        <div>
          <dt className="font-medium">What it never keeps</dt>
          <dd className="text-muted-foreground">
            Who you are, prompts, messages, file names, paths, repositories, titles, addresses or tokens.
          </dd>
        </div>
        <div>
          <dt className="font-medium">Where</dt>
          <dd className="text-muted-foreground">On this hub only, for 90 days. Nothing is sent anywhere else, unless you turn on reporting to your organization (the Organization tab).</dd>
        </div>
      </dl>
    </section>
  );
}
