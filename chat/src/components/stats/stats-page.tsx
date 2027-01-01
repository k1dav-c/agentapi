"use client";

import {useCallback, useEffect, useMemo, useState} from "react";
import {Download, LogOut} from "lucide-react";
import {HubMark} from "@/components/hub/brand";
import {Segmented} from "@/components/hub/trends-card";
import {basePath} from "@/components/hub/instance-bar";
import {Button} from "@/components/ui/button";
import {getErrorMessage} from "@/lib/error-utils";
import {ApiError} from "@/lib/http";
import {hubRoot} from "@/lib/hub";
import {createStatsAPI, statsRanges, type Stats, type StatsAPI, type StatsRange} from "@/lib/org-stats";
import {People} from "./people";
import {Overview} from "./overview";

// StatsPage is the collector's page: sign in, then how the organization
// uses Tendyard over a range, and the people.
export function StatsPage() {
  const root = useMemo(() => (typeof window === "undefined" ? "" : hubRoot(basePath, window.location.origin)), []);
  const api = useMemo(() => createStatsAPI(root), [root]);
  const [signedIn, setSignedIn] = useState<boolean>();
  const [stats, setStats] = useState<Stats>();
  const [range, setRange] = useState<StatsRange>("30d");
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    try {
      const body = await api.stats(range);
      setStats(body);
      setSignedIn(true);
      setError("");
    } catch (failed) {
      if (failed instanceof ApiError && failed.status === 401) {
        setSignedIn(false);
        setStats(undefined);
      } else {
        setError(getErrorMessage(failed));
      }
    }
  }, [api, range]);
  useEffect(() => {
    void load();
  }, [load]);

  if (signedIn === false) return <SignIn api={api} onSignedIn={() => void load()} />;
  return (
    <main className="app-frame overflow-y-auto overscroll-contain bg-background">
      <div className="mx-auto w-full max-w-5xl px-4 pt-[max(1.25rem,env(safe-area-inset-top))] pb-16 md:px-10 md:pt-8">
        <header className="flex flex-wrap items-center gap-x-4 gap-y-3">
          <HubMark className="size-8 shrink-0" />
          <div className="min-w-0 flex-1">
            <h1 className="truncate text-2xl font-semibold tracking-tight">{stats?.organization ?? "Statistics"}</h1>
            <p className="text-sm text-muted-foreground">How its people use Tendyard, from those who turned reporting on</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Segmented label="Range" options={statsRanges} value={range} onChange={setRange} />
            <Button asChild variant="outline" size="sm">
              <a href={api.csvURL(range)} download>
                <Download aria-hidden="true" /> CSV
              </a>
            </Button>
            <Button
              variant="ghost"
              size="sm"
              className="text-muted-foreground"
              onClick={() => void api.signOut().then(() => setSignedIn(false), (failed: unknown) => setError(getErrorMessage(failed)))}
            >
              <LogOut aria-hidden="true" /> Sign out
            </Button>
          </div>
        </header>
        {error && (
          <p role="alert" className="mt-6 flex flex-wrap items-center gap-2 text-sm text-destructive">
            {error}
            <Button variant="outline" size="sm" onClick={() => void load()}>
              Try again
            </Button>
          </p>
        )}
        {stats && (
          <>
            <Overview stats={stats} />
            <People api={api} root={root} stats={stats} onChanged={load} />
            <p className="mt-10 text-xs text-muted-foreground">
              Days are UTC; each comes once it is over. Cost is what the tokens cost at API list prices, not a bill. Kept for {stats.keep_days} days. No questions, answers, projects, files or machines are ever
              reported.
            </p>
          </>
        )}
        {!stats && !error && <p className="mt-10 text-sm text-muted-foreground">Loading…</p>}
      </div>
    </main>
  );
}

function SignIn({api, onSignedIn}: {api: StatsAPI; onSignedIn: () => void}) {
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const submit = async (event: React.FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.signIn(token.trim());
      onSignedIn();
    } catch (failed) {
      setError(failed instanceof ApiError && failed.status === 401 ? "That token doesn't open the statistics." : getErrorMessage(failed));
    } finally {
      setBusy(false);
    }
  };
  return (
    <main className="app-frame flex items-center justify-center overflow-y-auto bg-background px-6 py-12">
      <form onSubmit={(event) => void submit(event)} className="w-full max-w-sm">
        <HubMark className="size-8" />
        <h1 className="mt-6 text-2xl font-semibold tracking-tight">Organization statistics</h1>
        <p className="mt-2 text-sm text-muted-foreground">
          Use the token the collector runs with: <code className="rounded bg-muted px-1 py-0.5 font-mono text-[12px] text-foreground">--token</code> or{" "}
          <code className="rounded bg-muted px-1 py-0.5 font-mono text-[12px] text-foreground">AGENTAPI_STATS_TOKEN</code>.
        </p>
        <label htmlFor="stats-token" className="mt-8 block text-sm font-medium">
          Token
        </label>
        <input
          id="stats-token"
          type="password"
          autoFocus
          autoComplete="current-password"
          value={token}
          onChange={(event) => setToken(event.target.value)}
          aria-invalid={error ? true : undefined}
          className="mt-2 h-11 w-full rounded-lg border bg-card px-3.5 font-mono text-base shadow-xs outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/40 aria-invalid:border-destructive sm:text-sm"
        />
        {error && (
          <p role="alert" className="mt-2 text-sm text-destructive">
            {error}
          </p>
        )}
        <Button type="submit" size="lg" className="mt-6 h-11 w-full" disabled={busy || !token.trim()}>
          {busy ? "Signing in…" : "Sign in"}
        </Button>
      </form>
    </main>
  );
}
