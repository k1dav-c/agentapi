"use client";

import {useMemo, useState, type ReactNode} from "react";
import {Bars} from "@/components/hub/trends-card";
import {Button} from "@/components/ui/button";
import {formatTokens, formatUSD} from "@/lib/format";
import {eventLabel} from "@/lib/hub-insights";
import {formatWork} from "@/lib/hub-work";
import {agentLabel, modelLabel, spendStack, taskCount, type Stats, type StatsFeature} from "@/lib/org-stats";

// The features shown before Show all.
const FEATURES = 12;

// Overview is everyone's figures of the range: the totals, the spend each
// day, which features are used and by how many, and the agents and models.
export function Overview({stats}: {stats: Stats}) {
  const stack = useMemo(() => spendStack(stats), [stats]);
  const reporting = stats.people.filter((person) => person.reported_at).length;
  return (
    <>
      <section aria-label="Totals" className="mt-8 rounded-2xl border bg-card p-5 shadow-xs">
        <dl className="flex flex-wrap gap-x-10 gap-y-4">
          <Figure label="Active people" value={`${stats.active}`} note={`${reporting} of ${stats.people.length} report`} />
          <Figure label="Cost" value={formatUSD(stats.usd)} note={`${formatTokens(stats.tokens)} tokens`} />
          <Figure label="Tasks" value={taskCount(stats).toLocaleString("en-US")} note={`${stats.completed} done · ${stats.failed} failed · ${stats.limited} hit a limit`} />
          <Figure label="Agents worked" value={formatWork(stats.work_seconds)} note={`${stats.handed_out} tasks handed out from the hub`} />
        </dl>
        <h2 className="mt-6 text-sm font-medium">Cost each day</h2>
        <Bars stack={stack} measure="usd" />
      </section>
      <Features stats={stats} />
      <section aria-label="Agents and models" className="mt-10 grid gap-6 md:grid-cols-2">
        <Split title="Agents" rows={stats.agents.map((row) => ({...row, name: agentLabel(row.key)}))} />
        <Split title="Models" rows={stats.models.map((row) => ({...row, name: modelLabel(row.key)}))} tokens />
      </section>
    </>
  );
}

function Figure({label, value, note}: {label: string; value: string; note: string}) {
  return (
    <div>
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="text-3xl font-semibold tracking-tight">{value}</dd>
      <dd className="text-xs text-muted-foreground">{note}</dd>
    </div>
  );
}

export function Heading({children, note}: {children: ReactNode; note?: string}) {
  return (
    <div>
      <h2 className="text-lg font-semibold tracking-tight">{children}</h2>
      {note && <p className="text-sm text-muted-foreground">{note}</p>}
    </div>
  );
}

const where = (surface: string) => (surface === "hub" ? "hub" : "chat");

function Features({stats}: {stats: Stats}) {
  const [all, setAll] = useState(false);
  const shown = all ? stats.features : stats.features.slice(0, FEATURES);
  // Of those active: who did nothing used no feature either.
  const people = Math.max(stats.active, 1);
  return (
    <section className="mt-10" aria-label="Features">
      <Heading note="How many of the active people used each, and how often">What people use</Heading>
      <div className="mt-3 rounded-2xl border bg-card p-5 shadow-xs">
        {stats.features.length === 0 ? (
          <p className="text-sm text-muted-foreground">Nothing used in this range.</p>
        ) : (
          <table className="w-full text-sm">
            <thead className="text-left text-xs text-muted-foreground">
              <tr>
                <th className="pb-2 font-normal">Feature</th>
                <th className="pb-2 font-normal max-sm:hidden">
                  <span className="sr-only">Share of the people</span>
                </th>
                <th className="pr-3 pb-2 font-normal">People</th>
                <th className="pb-2 text-right font-normal">Times</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((feature) => (
                <FeatureRow key={`${feature.surface} ${feature.name}`} feature={feature} people={people} />
              ))}
            </tbody>
          </table>
        )}
        {stats.features.length > FEATURES && (
          <Button variant="ghost" size="sm" className="mt-2 -ml-2 text-muted-foreground" onClick={() => setAll(!all)}>
            {all ? "Show fewer" : `Show all ${stats.features.length}`}
          </Button>
        )}
        {stats.unused.length > 0 && (
          <details className="mt-3 border-t pt-3 text-sm">
            <summary className="cursor-pointer text-muted-foreground">Used by nobody: {stats.unused.length}</summary>
            <p className="mt-2 text-muted-foreground">{stats.unused.map((f) => `${eventLabel(f.name)} (${where(f.surface)})`).join(" · ")}</p>
          </details>
        )}
      </div>
    </section>
  );
}

function FeatureRow({feature, people}: {feature: StatsFeature; people: number}) {
  return (
    <tr>
      <td className="py-1.5 pr-3 sm:w-[45%]">
        {eventLabel(feature.name)} <span className="text-xs text-muted-foreground">{where(feature.surface)}</span>
      </td>
      <td className="w-[30%] py-1.5 pr-3 max-sm:hidden">
        <span aria-hidden="true" className="block h-2 rounded-r-[4px] bg-[#2a78d6] dark:bg-[#3987e5]" style={{width: `${(feature.people / people) * 100}%`}} />
      </td>
      <td className="py-1.5 pr-3 tabular-nums">{feature.people}</td>
      <td className="py-1.5 text-right tabular-nums">{feature.count.toLocaleString("en-US")}</td>
    </tr>
  );
}

export function Split({title, rows, tokens}: {title: string; rows: (Stats["agents"][number] & {name: string})[]; tokens?: boolean}) {
  return (
    <div>
      <Heading>{title}</Heading>
      <div className="mt-3 rounded-2xl border bg-card p-5 shadow-xs">
        {rows.length === 0 ? (
          <p className="text-sm text-muted-foreground">Nothing in this range.</p>
        ) : (
          <table className="w-full text-sm">
            <thead className="text-right text-xs text-muted-foreground">
              <tr>
                <th className="pb-2 text-left font-normal">{title.slice(0, -1)}</th>
                <th className="pb-2 font-normal">People</th>
                <th className="pb-2 font-normal">{tokens ? "Tokens" : "Worked"}</th>
                <th className="pb-2 font-normal">Cost</th>
              </tr>
            </thead>
            <tbody className="text-right tabular-nums">
              {rows.map((row) => (
                <tr key={row.key}>
                  <td className="py-1 pr-2 text-left [overflow-wrap:anywhere]">{row.name}</td>
                  <td className="w-16 py-1">{row.people}</td>
                  <td className="w-20 py-1">{tokens ? formatTokens(row.tokens) : formatWork(row.work_seconds)}</td>
                  <td className="w-20 py-1">{formatUSD(row.usd)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </div>
  );
}
