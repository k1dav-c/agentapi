"use client";

// The Usage page's Insights card: which features the chat and this page got
// used for in a range, and which never; how the dialogs ended; how long
// approvals, questions and plans waited for an answer; the errors the
// pages showed and what the instances saw of their agents (GET
// /api/insights), with the range as CSV. Counts only, kept on the hub.

import {useCallback, useState} from "react";
import {Download, Settings} from "lucide-react";
import {downloadFile} from "@/lib/download";
import {getErrorMessage} from "@/lib/error-utils";
import {useHubSetting} from "@/lib/hub-settings";
import {
  dialogLabel,
  errorLabel,
  eventLabel,
  fetchInsights,
  fetchInsightsCSV,
  formatWait,
  insightsRanges,
  share,
  type InsightsBody,
  type InsightsRange,
  type InsightsWait,
} from "@/lib/hub-insights";
import {SERIES_COLORS} from "@/lib/hub-usage";
import {track} from "@/lib/insights";
import {cn} from "@/lib/utils";
import {useLiveRefresh} from "./live";
import {FoldHeading, type Fold} from "./overview-cards";
import {Segmented} from "./trends-card";

// How often the card reads again from a hub that sends no insights event.
const REFRESH_MS = 10 * 60 * 1000;
// How many features the card lists by use, and names unused.
const TOP = 8;
const UNUSED = 12;

// useInsights reads range now and after each of the hub's insights events.
function useInsights(root: string, range: InsightsRange): {body?: InsightsBody; error?: string} {
  const [state, setState] = useState<{body?: InsightsBody; error?: string}>({});
  const load = useCallback(() => {
    fetchInsights(root, range)
      .then((body) => setState({body}))
      .catch((error: unknown) => setState((last) => ({...last, error: getErrorMessage(error)})));
  }, [root, range]);
  useLiveRefresh("insights", load, REFRESH_MS);
  return state;
}

const NOTE = "Which features get used, and where they stick; counts only, kept on this hub";

// InsightsCard reads the insights from the hub at root and shows them;
// onSettings opens the settings' Insights section.
export function InsightsCard({root, fold, onSettings}: {root: string; fold?: Fold; onSettings?: () => void}) {
  const [range, setRange] = useHubSetting("insightsRange");
  const {body, error} = useInsights(root, range);
  if (!body) {
    if (!error) return null;
    return (
      <section className="mt-10" aria-labelledby="hub-insights">
        <FoldHeading id="hub-insights" title="Insights" note={NOTE} fold={fold} headline="" />
        {!fold?.folded && <p className="mt-3 text-sm text-muted-foreground">Couldn&apos;t read the insights: {error}</p>}
      </section>
    );
  }
  return (
    <InsightsView
      body={body}
      range={range}
      fold={fold}
      onRange={(next) => {
        track("hub.insights_range", {variant: next});
        setRange(next);
      }}
      onExport={() => fetchInsightsCSV(root, range)}
      onSettings={onSettings}
    />
  );
}

// The two colors of a phone/desktop split, in both themes.
const splitStyle = (i: number): {className: string; style: React.CSSProperties} => ({
  className: "bg-(--split-light) dark:bg-(--split-dark)",
  style: {"--split-light": SERIES_COLORS.light[i], "--split-dark": SERIES_COLORS.dark[i]} as React.CSSProperties,
});
const PHONE = 1;
const DESKTOP = 0;

// percent says a share, or a dash without a whole.
const percent = (value: number | undefined) => (value === undefined ? "–" : `${value}%`);

// InsightsView is the card of body.
export function InsightsView({
  body,
  range,
  fold,
  onRange,
  onExport,
  onSettings,
}: {
  body: InsightsBody;
  range: InsightsRange;
  fold?: Fold;
  onRange: (range: InsightsRange) => void;
  onExport?: () => Promise<{blob: Blob; name: string}>;
  onSettings?: () => void;
}) {
  const [exporting, setExporting] = useState<string | undefined>();
  const exportCSV = async () => {
    if (!onExport) return;
    setExporting("");
    try {
      const {blob, name} = await onExport();
      downloadFile(name, blob, "text/csv");
      setExporting(undefined);
    } catch (error) {
      setExporting(getErrorMessage(error));
    }
  };
  const days = range.slice(0, -1);
  const pages = body.devices.phone ?? 0;
  const known = pages + (body.devices.desktop ?? 0);
  const chat = (body.framing.framed ?? 0) + (body.framing.standalone ?? 0);
  const top = body.features.slice(0, TOP);
  const most = Math.max(1, ...top.map((f) => f.count));
  const headline = body.enabled ? `${body.total.toLocaleString("en-US")} ${body.total === 1 ? "event" : "events"} in ${days} days` : "Off";

  return (
    <section className="mt-10" aria-labelledby="hub-insights" data-hub-insights>
      <FoldHeading id="hub-insights" title="Insights" note={NOTE} fold={fold} headline={headline}>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Segmented label="Insights range" options={insightsRanges} value={range} onChange={onRange} />
          {onExport && (
            <button
              type="button"
              onClick={() => void exportCSV()}
              disabled={exporting === ""}
              data-insights-csv
              className="flex items-center gap-1.5 rounded-lg border bg-muted/40 px-2.5 py-1 text-xs font-medium text-muted-foreground outline-none transition-colors hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:opacity-60"
            >
              <Download aria-hidden="true" className="size-3.5" />
              Export CSV
            </button>
          )}
        </div>
      </FoldHeading>
      {!fold?.folded && (
        <div id="hub-insights-body" className="mt-3 space-y-5 rounded-2xl border bg-card p-5 shadow-xs">
          {exporting && <p className="text-xs text-destructive">Couldn&apos;t export: {exporting}</p>}
          {!body.enabled && (
            <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-muted-foreground" data-insights-off>
              Insights are off: the hub keeps none, and the pages send none.
              {onSettings && (
                <button
                  type="button"
                  onClick={onSettings}
                  className="inline-flex items-center gap-1 rounded text-foreground underline-offset-4 outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
                >
                  <Settings aria-hidden="true" className="size-3.5" /> Turn them on in Settings
                </button>
              )}
            </p>
          )}
          <dl className="flex flex-wrap gap-x-8 gap-y-3">
            <div>
              <dt className="text-xs text-muted-foreground">Events</dt>
              <dd className="text-3xl font-semibold tracking-tight tabular-nums">{body.total.toLocaleString("en-US")}</dd>
            </div>
            <div title="The pages' events on a phone (narrow or touch) and on a desktop">
              <dt className="text-xs text-muted-foreground">Phone · desktop</dt>
              <dd className="text-xl font-semibold tabular-nums">
                {percent(share(pages, known))} · {percent(share(body.devices.desktop, known))}
              </dd>
            </div>
            <div title="The chat's events in the hub's frame, and on its own page">
              <dt className="text-xs text-muted-foreground">Chat in the hub · on its own</dt>
              <dd className="text-xl font-semibold tabular-nums">
                {percent(share(body.framing.framed, chat))} · {percent(share(body.framing.standalone, chat))}
              </dd>
            </div>
          </dl>

          <div className="grid gap-x-8 gap-y-6 md:grid-cols-2">
            <Panel title="Most used" empty={top.length === 0}>
              <ul className="space-y-2" aria-label="Most used features">
                {top.map((f) => (
                  <li key={`${f.surface} ${f.name}`} data-insights-feature={f.name} className="text-sm">
                    <div className="flex items-baseline gap-2">
                      <span className="min-w-0 truncate" title={f.name}>
                        {eventLabel(f.name)}
                      </span>
                      <span className="text-[11px] text-muted-foreground">{f.surface === "hub" ? "hub" : "chat"}</span>
                      <span className="ml-auto text-xs text-muted-foreground tabular-nums" title={`${f.phone} on a phone, ${f.desktop} on a desktop`}>
                        {f.count.toLocaleString("en-US")}
                      </span>
                    </div>
                    <div className="mt-1 flex h-1.5 overflow-hidden rounded-full bg-muted" style={{width: `${Math.max(4, (f.count / most) * 100)}%`}} aria-hidden="true">
                      <span {...splitStyle(PHONE)} style={{...splitStyle(PHONE).style, width: `${(f.phone / f.count) * 100}%`}} />
                      <span {...splitStyle(DESKTOP)} style={{...splitStyle(DESKTOP).style, width: `${(f.desktop / f.count) * 100}%`}} />
                    </div>
                  </li>
                ))}
              </ul>
              {top.length > 0 && (
                <p className="mt-2 flex items-center gap-3 text-[11px] text-muted-foreground">
                  <Swatch i={PHONE} /> Phone <Swatch i={DESKTOP} /> Desktop
                </p>
              )}
            </Panel>

            <Panel title={`Never used in ${days} days`} empty={body.unused.length === 0} emptyText="Every feature got used.">
              <ul className="flex flex-wrap gap-1.5" aria-label="Features never used">
                {body.unused.slice(0, UNUSED).map((u) => (
                  <li key={`${u.surface} ${u.name}`} title={u.name} className="rounded-full border px-2 py-0.5 text-xs text-muted-foreground">
                    {eventLabel(u.name)}
                  </li>
                ))}
                {body.unused.length > UNUSED && <li className="px-1 py-0.5 text-xs text-muted-foreground">and {body.unused.length - UNUSED} more</li>}
              </ul>
            </Panel>

            <Panel title="Dialogs" empty={body.funnels.length === 0}>
              <table className="w-full text-sm" aria-label="How the dialogs ended">
                <thead>
                  <tr className="text-left text-xs text-muted-foreground">
                    <th className="pb-1 font-normal">Dialog</th>
                    <th className="pb-1 text-right font-normal">Opened</th>
                    <th className="pb-1 text-right font-normal">Done</th>
                    <th className="pb-1 text-right font-normal">Cancelled</th>
                    <th className="pb-1 text-right font-normal">Failed</th>
                  </tr>
                </thead>
                <tbody className="tabular-nums">
                  {body.funnels.map((f) => (
                    <tr key={f.dialog} className="border-t" data-insights-funnel={f.dialog}>
                      <td className="py-1 pr-2">{dialogLabel(f.dialog)}</td>
                      <td className="py-1 text-right">{f.opened}</td>
                      <td className="py-1 text-right">{f.done}</td>
                      <td className="py-1 text-right text-muted-foreground">{f.cancelled}</td>
                      <td className={cn("py-1 text-right", f.failed > 0 ? "text-destructive" : "text-muted-foreground")}>{f.failed}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </Panel>

            <Panel title="Waiting for an answer" empty={body.waits.length === 0}>
              <Waits waits={body.waits} />
            </Panel>

            <Panel title="Top errors" empty={body.errors.length === 0} emptyText="No errors.">
              <CountList
                label="Top errors"
                rows={body.errors.map((e) => ({
                  key: `${e.surface} ${e.name} ${e.variant ?? ""} ${e.error ?? ""}`,
                  name: eventLabel(e.name),
                  detail: [e.surface, e.name.startsWith("dialog.") && e.variant ? dialogLabel(e.variant) : e.variant, errorLabel(e.error)].filter(Boolean).join(" · "),
                  count: e.count,
                }))}
              />
            </Panel>

            <Panel title="Friction" empty={body.friction.length === 0} emptyText="Nothing got in the agents' way.">
              <CountList
                label="Friction"
                rows={body.friction.map((f) => ({
                  key: `${f.name} ${f.variant ?? ""} ${f.error ?? ""}`,
                  name: eventLabel(f.name),
                  detail: [f.variant, errorLabel(f.error)].filter(Boolean).join(" · "),
                  count: f.count,
                }))}
              />
            </Panel>
          </div>
          <p className="text-xs text-muted-foreground">
            {body.from} to {body.to} (UTC). Kept 90 days on this hub; no user, prompt, message, file name, path or title.
          </p>
        </div>
      )}
    </section>
  );
}

function Swatch({i}: {i: number}) {
  const {className, style} = splitStyle(i);
  return <span aria-hidden="true" className={cn("inline-block size-2 rounded-full", className)} style={style} />;
}

// Panel is one of the card's parts, with what it says when it has nothing.
function Panel({title, empty, emptyText = "Nothing yet.", children}: {title: string; empty: boolean; emptyText?: string; children: React.ReactNode}) {
  return (
    <div className="min-w-0">
      <h4 className="mb-2 text-xs font-medium text-muted-foreground">{title}</h4>
      {empty ? <p className="text-sm text-muted-foreground">{emptyText}</p> : children}
    </div>
  );
}

// CountList is a list of names with a detail and a count.
function CountList({label, rows}: {label: string; rows: {key: string; name: string; detail: string; count: number}[]}) {
  return (
    <ul className="divide-y text-sm" aria-label={label}>
      {rows.map((row) => (
        <li key={row.key} className="flex items-baseline gap-2 py-1">
          <span className="min-w-0 truncate">{row.name}</span>
          {row.detail && <span className="min-w-0 truncate text-xs text-muted-foreground">{row.detail}</span>}
          <span className="ml-auto text-xs tabular-nums">×{row.count.toLocaleString("en-US")}</span>
        </li>
      ))}
    </ul>
  );
}

const kindLabels: Record<InsightsWait["kind"], string> = {approval: "Approvals", question: "Questions", plan: "Plans"};
const byLabels: Record<InsightsWait["by"], string> = {all: "All", phone: "Phone", desktop: "Desktop", unknown: "Other"};

// Waits is each kind's p50 and p90, in all and by the device that
// answered.
function Waits({waits}: {waits: InsightsWait[]}) {
  const kinds = (["approval", "question", "plan"] as const).filter((kind) => waits.some((w) => w.kind === kind));
  return (
    <table className="w-full text-sm" aria-label="How long requests waited">
      <thead>
        <tr className="text-left text-xs text-muted-foreground">
          <th className="pb-1 font-normal">Kind</th>
          <th className="pb-1 font-normal">Answered on</th>
          <th className="pb-1 text-right font-normal">Median</th>
          <th className="pb-1 text-right font-normal">p90</th>
          <th className="pb-1 text-right font-normal">Count</th>
        </tr>
      </thead>
      <tbody className="tabular-nums">
        {kinds.flatMap((kind) =>
          waits
            .filter((w) => w.kind === kind)
            .map((w, i) => (
              <tr key={`${kind} ${w.by}`} className={cn(i === 0 && "border-t")} data-insights-wait={`${kind} ${w.by}`}>
                <td className="py-1 pr-2">{i === 0 ? kindLabels[kind] : ""}</td>
                <td className={cn("py-1 pr-2", w.by === "all" ? "" : "text-muted-foreground")}>{byLabels[w.by]}</td>
                <td className="py-1 text-right">{formatWait(w.p50_ms)}</td>
                <td className="py-1 text-right">{formatWait(w.p90_ms)}</td>
                <td className="py-1 text-right text-muted-foreground" title={`${w.approve} approved, ${w.deny} denied, ${w.answer} answered, ${w.cancel} withdrawn`}>
                  {w.count}
                </td>
              </tr>
            )),
        )}
      </tbody>
    </table>
  );
}
