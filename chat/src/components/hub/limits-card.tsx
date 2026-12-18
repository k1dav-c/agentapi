"use client";

// The overview's Limits card: every subscription account the agents run
// on, side by side, with each of its usage limits as a bar (GET
// /api/accounts/limits), the closest to full first. Opening an account
// shows each window's line over the last 14 days (GET
// /api/accounts/limits/{id}).

import {useCallback, useEffect, useId, useMemo, useState} from "react";
import {ChevronRight} from "lucide-react";
import {AgentMark} from "@/components/agent-mark";
import {knownAgentName} from "@/lib/agents";
import {formatAge} from "@/lib/format";
import {
  accountUsed,
  fetchAccountLimits,
  fetchLimitHistory,
  HISTORY_DAYS,
  limitLine,
  lineAt,
  planName,
  sortAccounts,
  sortWindows,
  windowReset,
  windowTone,
  windowUsed,
  type AccountLimitHistory,
  type AccountLimits,
  type AccountLimitWindow,
  type LinePoint,
} from "@/lib/hub-limits";
import {formatResetIn, USAGE_TONE_FILL, type UsageTone} from "@/lib/usage";
import {cn} from "@/lib/utils";
import {useHubTime} from "./clock";
import {FoldHeading, type Fold} from "./overview-cards";

// How often the card reads the limits again while it shows.
const REFRESH_MS = 60 * 1000;

// The stroke of a window's line in each tone, as its bar's fill.
const TONE_STROKE: Record<UsageTone, string> = {
  ok: "stroke-foreground/60",
  warning: "stroke-status-warning",
  danger: "stroke-destructive",
};

// useAccountLimits reads the accounts' limits now, every REFRESH_MS, and
// when the page comes back into view.
export function useAccountLimits(root: string): {accounts?: AccountLimits[]; error?: string} {
  const [state, setState] = useState<{accounts?: AccountLimits[]; error?: string}>({});
  const load = useCallback(async () => {
    try {
      setState({accounts: await fetchAccountLimits(root)});
    } catch (error) {
      setState((last) => ({...last, error: error instanceof Error ? error.message : String(error)}));
    }
  }, [root]);
  useEffect(() => {
    void load();
    const timer = setInterval(() => void load(), REFRESH_MS);
    const onVisible = () => {
      if (document.visibilityState === "visible") void load();
    };
    window.addEventListener("focus", onVisible);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      clearInterval(timer);
      window.removeEventListener("focus", onVisible);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [load]);
  return state;
}

// The time to the minute: what the card shows changes no faster.
const minute = (now: number) => Math.floor(now / 60_000) * 60_000;

// LimitsCard reads the accounts' limits from the hub at root and shows
// them; nothing while no agent reports any.
export function LimitsCard({root, fold}: {root: string; fold?: Fold}) {
  const {accounts, error} = useAccountLimits(root);
  const now = useHubTime(minute);
  if (!accounts) {
    if (!error) return null;
    return (
      <section className="mt-10" aria-labelledby="hub-limits">
        <FoldHeading id="hub-limits" title="Limits" note="Each account's usage limits" fold={fold} headline="" />
        {!fold?.folded && <p className="mt-3 text-sm text-muted-foreground">Couldn&apos;t read the usage limits: {error}</p>}
      </section>
    );
  }
  return <LimitsView root={root} accounts={accounts} now={now || Date.now()} fold={fold} />;
}

// LimitsView is the card of accounts as of now.
export function LimitsView({root, accounts, now, fold}: {root: string; accounts: AccountLimits[]; now: number; fold?: Fold}) {
  const sorted = useMemo(() => sortAccounts(accounts, now), [accounts, now]);
  if (sorted.length === 0) return null;
  const fresh = sorted.filter((account) => !account.stale);
  const fullest = Math.round(Math.max(0, ...fresh.map((account) => accountUsed(account, now))));
  const note = `${sorted.length} ${sorted.length === 1 ? "account" : "accounts"}, the closest to a limit first`;
  return (
    <section className="mt-10" aria-labelledby="hub-limits" data-hub-limits>
      <FoldHeading id="hub-limits" title="Limits" note={note} fold={fold} headline={fresh.length > 0 ? `${fullest}% at most` : ""} />
      {!fold?.folded && (
        <ul id="hub-limits-body" className="mt-3 divide-y rounded-2xl border bg-card shadow-xs">
          {sorted.map((account) => (
            <AccountRow key={account.id} root={root} account={account} now={now} />
          ))}
        </ul>
      )}
    </section>
  );
}

// Who says which agents use the account: "3 agents on 2 machines", or on
// the one machine by name, with the Tendyard accounts it runs as.
function Who({account}: {account: AccountLimits}) {
  const agents = account.instances.length;
  const machines = account.machines.length;
  const names = account.names.length > 0 && !(account.names.length === 1 && account.names[0] === "default") ? `as ${account.names.join(", ")}` : "";
  if (agents === 0 && !names) return null;
  return (
    <span className="truncate">
      {agents > 0 && `${agents} ${agents === 1 ? "agent" : "agents"}`}
      {agents > 0 && machines > 1 && ` on ${machines} machines`}
      {agents > 0 && machines === 1 && (
        <>
          {" on "}
          <span data-hub-host>{account.machines[0]}</span>
        </>
      )}
      {agents > 0 && names && " · "}
      {names}
    </span>
  );
}

function AccountRow({root, account, now}: {root: string; account: AccountLimits; now: number}) {
  const [open, setOpen] = useState(false);
  const bodyId = useId();
  const windows = sortWindows(account.windows, now);
  const agent = knownAgentName(account.agent) ?? account.agent;
  const plan = planName(account.plan);
  const seen = account.observed_at ?? account.last_seen;
  const instances = account.instances.map((instance) => `${instance.name || instance.id}${instance.hostname ? ` (${instance.hostname})` : ""}`).join(", ");
  return (
    <li className={cn("px-4 py-3", account.stale && "opacity-60")} data-limits-account={account.id} data-stale={account.stale || undefined}>
      <button
        type="button"
        onClick={() => setOpen((value) => !value)}
        aria-expanded={open}
        aria-controls={bodyId}
        className="-mx-1 flex w-[calc(100%+0.5rem)] min-w-0 flex-wrap items-center gap-x-2 gap-y-1 rounded-lg px-1 py-0.5 text-left outline-none hover:bg-muted/40 focus-visible:ring-[3px] focus-visible:ring-ring/50"
        title={instances ? `Used by ${instances}` : undefined}
      >
        <ChevronRight aria-hidden="true" className={cn("size-3.5 shrink-0 text-muted-foreground motion-safe:transition-transform", open && "rotate-90")} />
        <AgentMark agentType={account.agent} className="size-3.5" />
        <span className="min-w-0 truncate text-sm font-medium" data-limits-label>
          {account.label}
        </span>
        <span className="sr-only">{agent}</span>
        {plan && <span className="shrink-0 rounded-md border px-1.5 py-px text-[11px] text-muted-foreground">{plan}</span>}
        {account.organization && account.organization !== account.label && (
          <span className="hidden min-w-0 truncate text-xs text-muted-foreground sm:inline">{account.organization}</span>
        )}
        <span className="ml-auto flex min-w-0 items-center gap-2 text-xs text-muted-foreground">
          <Who account={account} />
          {account.stale && seen && <span className="shrink-0">last seen {formatAge(seen, now)} ago</span>}
        </span>
      </button>
      <div className="mt-2 grid gap-x-6 gap-y-2.5 sm:grid-cols-2 lg:grid-cols-3">
        {windows.map((window) => (
          <WindowBar key={window.id} window={window} now={now} />
        ))}
      </div>
      {open && <AccountHistory id={bodyId} root={root} account={account} windows={windows} now={now} />}
    </li>
  );
}

function WindowBar({window, now}: {window: AccountLimitWindow; now: number}) {
  const used = windowUsed(window, now);
  const tone = windowTone(window, now);
  const reset = windowReset(window, now);
  const resetIn = formatResetIn(window.resets_at, now);
  const shown = reset ? "reset" : window.used_percent !== undefined ? `${Math.round(used)}%` : window.status === "rejected" ? "reached" : "";
  return (
    <div className="grid min-w-0 gap-1" data-limits-window={window.id}>
      <div className="flex items-baseline justify-between gap-3 text-xs">
        <span className="min-w-0 truncate">{window.label}</span>
        <span className={cn("shrink-0 tabular-nums", tone !== "ok" && "font-medium", tone === "danger" && "text-destructive")}>{shown}</span>
      </div>
      <div
        className="h-1.5 overflow-hidden rounded-full bg-muted"
        role="meter"
        aria-label={window.label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(used)}
        aria-valuetext={reset ? "reset" : `${Math.round(used)}% used`}
      >
        <div className={cn("h-full rounded-full motion-safe:transition-[width]", USAGE_TONE_FILL[tone])} style={{width: `${Math.max(used > 0 ? 2 : 0, used)}%`}} />
      </div>
      {resetIn && !reset && (
        <span className="text-[11px] text-muted-foreground" title={window.resets_at ? new Date(window.resets_at).toLocaleString() : undefined}>
          resets {resetIn}
        </span>
      )}
    </div>
  );
}

// AccountHistory reads the account's samples once opened, and draws each
// window's line over the last HISTORY_DAYS days.
function AccountHistory({id, root, account, windows, now}: {id: string; root: string; account: AccountLimits; windows: AccountLimitWindow[]; now: number}) {
  const [state, setState] = useState<{history?: AccountLimitHistory; error?: string}>({});
  useEffect(() => {
    let live = true;
    fetchLimitHistory(root, account.id)
      .then((history) => live && setState({history}))
      .catch((error: unknown) => live && setState({error: error instanceof Error ? error.message : String(error)}));
    return () => {
      live = false;
    };
  }, [root, account.id]);
  return (
    <div id={id} className="mt-3 grid gap-x-6 gap-y-3 border-t pt-3 sm:grid-cols-2 lg:grid-cols-3">
      {state.error && <p className="text-sm text-muted-foreground">Couldn&apos;t read the history: {state.error}</p>}
      {!state.history && !state.error && <p className="text-xs text-muted-foreground">Reading the last {HISTORY_DAYS} days…</p>}
      {state.history &&
        windows.map((window) => {
          const samples = state.history?.windows.find((w) => w.id === window.id)?.samples ?? [];
          return <Sparkline key={window.id} window={window} samples={samples} now={now} />;
        })}
    </div>
  );
}

// The sparkline's drawing box.
const WIDTH = 240;
const HEIGHT = 40;

function formatPointTime(at: number): string {
  return new Date(at).toLocaleString(undefined, {month: "short", day: "numeric", hour: "numeric", minute: "2-digit"});
}

// Sparkline is a window's used share over the last HISTORY_DAYS days, as a
// step line from 0 to 100%, with the value under the pointer.
export function Sparkline({
  window,
  samples,
  now,
}: {
  window: AccountLimitWindow;
  samples: AccountLimitHistory["windows"][number]["samples"];
  now: number;
}) {
  const from = now - HISTORY_DAYS * 24 * 60 * 60 * 1000;
  const points = useMemo(() => limitLine(samples, from, now), [samples, from, now]);
  const [hover, setHover] = useState<LinePoint | undefined>();
  const x = (at: number) => ((at - from) / (now - from)) * WIDTH;
  const y = (used: number) => HEIGHT - 1 - (used / 100) * (HEIGHT - 2);
  const path = points.map((point, i) => `${i === 0 ? "M" : "L"}${x(point.at).toFixed(1)},${y(point.used).toFixed(1)}`).join(" ");
  const tone = windowTone(window, now);
  const peak = Math.round(Math.max(0, ...points.map((point) => point.used)));
  const shown = hover ?? points.at(-1);
  const label = `${window.label} over the last ${HISTORY_DAYS} days: at most ${peak}% used`;
  return (
    <figure className="grid min-w-0 gap-1" data-limits-sparkline={window.id}>
      <figcaption className="flex items-baseline justify-between gap-3 text-xs">
        <span className="min-w-0 truncate text-muted-foreground">{window.label}</span>
        <span className="shrink-0 text-muted-foreground tabular-nums">
          {shown ? `${hover ? formatPointTime(hover.at) : "now"} · ${Math.round(shown.used)}%` : "no samples"}
        </span>
      </figcaption>
      <svg
        viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
        preserveAspectRatio="none"
        className="h-10 w-full overflow-visible"
        role="img"
        aria-label={label}
        onPointerMove={(event) => {
          const box = event.currentTarget.getBoundingClientRect();
          if (box.width <= 0) return;
          const at = from + ((event.clientX - box.left) / box.width) * (now - from);
          const point = lineAt(points, at);
          setHover(point && {at, used: point.used});
        }}
        onPointerLeave={() => setHover(undefined)}
      >
        {/* 100% and 0%, recessive. */}
        <line x1={0} x2={WIDTH} y1={y(100)} y2={y(100)} className="stroke-border" strokeDasharray="2 3" vectorEffect="non-scaling-stroke" />
        <line x1={0} x2={WIDTH} y1={y(0)} y2={y(0)} className="stroke-border" vectorEffect="non-scaling-stroke" />
        {path && <path d={path} fill="none" strokeWidth={2} strokeLinejoin="round" className={TONE_STROKE[tone]} vectorEffect="non-scaling-stroke" />}
        {hover && <line x1={x(hover.at)} x2={x(hover.at)} y1={0} y2={HEIGHT} className="stroke-foreground/40" vectorEffect="non-scaling-stroke" />}
      </svg>
    </figure>
  );
}
