"use client";

import {useCallback, useEffect, useMemo, useState} from "react";
import {Building2, TriangleAlert} from "lucide-react";
import {toast} from "sonner";
import {Button} from "@/components/ui/button";
import {getErrorMessage} from "@/lib/error-utils";
import {formatTimeAndDay} from "@/lib/hub-format";
import {createOrgReportAPI, type OrgDay, type OrgReport, type OrgReportAPI, type OrgReportOffer} from "@/lib/org-report";

// OrgSettings is the settings' Organization section: with the link the
// person's organization gave them, the hub shows who would get its daily
// figures, under which name, and the figures themselves; nothing goes
// before it is turned on here. On, it says how the reports go, and turns
// them off, with what went erased or not.
export function OrgSettings({root, api: given, onChanged, headingRef}: {root: string; api?: OrgReportAPI; onChanged?: () => void; headingRef?: React.Ref<HTMLHeadingElement>}) {
  const api = useMemo(() => given ?? createOrgReportAPI(root), [given, root]);
  const [state, setState] = useState<OrgReport>();
  const [link, setLink] = useState("");
  const [offer, setOffer] = useState<OrgReportOffer>();
  const [day, setDay] = useState<OrgDay>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  // run does one thing at a time, and says why it failed.
  const run = useCallback(async (work: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await work();
    } catch (failed) {
      setError(getErrorMessage(failed));
    } finally {
      setBusy(false);
    }
  }, []);
  const read = useCallback(() => run(async () => setState(await api.state())), [api, run]);
  useEffect(() => {
    void read();
  }, [read]);

  const turnOn = () =>
    run(async () => {
      setState(await api.turnOn(link));
      setOffer(undefined);
      setLink("");
      onChanged?.();
    });
  const turnOff = (erase: boolean) =>
    run(async () => {
      setState(await api.turnOff(erase));
      setDay(undefined);
      onChanged?.();
      toast.success(erase ? "Reporting is off, and what was reported is erased" : "Reporting is off");
    });

  return (
    <section aria-labelledby="hub-settings-organization" className="space-y-4">
      <div>
        <h3 id="hub-settings-organization" ref={headingRef} tabIndex={-1} className="text-base font-semibold outline-none">
          Organization
        </h3>
        <p className="text-sm text-muted-foreground">
          Your organization may ask how you use Tendyard. It is off until you turn it on, and you see exactly what would be sent first.
        </p>
      </div>
      {state && !state.enabled && !offer && (
        <form
          className="space-y-2"
          onSubmit={(event) => {
            event.preventDefault();
            void run(async () => setOffer(await api.lookUp(link)));
          }}
        >
          <label htmlFor="org-link" className="block text-sm font-medium">
            The link your organization gave you
          </label>
          <div className="flex flex-col gap-2 sm:flex-row">
            <input
              id="org-link"
              type="text"
              value={link}
              onChange={(event) => setLink(event.target.value)}
              placeholder="https://stats.example.com/join#tds_…"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              className="h-9 min-w-0 flex-1 rounded-md border bg-background px-3 font-mono text-base outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 sm:text-xs"
            />
            <Button type="submit" variant="outline" disabled={busy || !link.trim()}>
              {busy ? "Looking…" : "Look first"}
            </Button>
          </div>
          <p className="text-xs text-muted-foreground">This sends nothing of yours: it only asks whose link it is.</p>
        </form>
      )}
      {state && !state.enabled && offer && (
        <div className="space-y-4 rounded-xl border p-4">
          <p className="flex items-start gap-3 text-sm">
            <Building2 className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
            <span className="min-w-0 [overflow-wrap:anywhere]">
              <strong className="font-semibold">{offer.organization}</strong> would get this hub&apos;s numbers every day, under the name <strong className="font-semibold">{offer.person}</strong>.
              <span className="block text-xs text-muted-foreground">{offer.address}</span>
            </span>
          </p>
          {offer.address.startsWith("http://") && (
            <p className="flex items-start gap-2 text-xs text-state-needs">
              <TriangleAlert className="size-3.5 shrink-0" aria-hidden="true" /> This address isn&apos;t encrypted (http): others on the way could read the numbers and the link&apos;s key.
            </p>
          )}
          <WhatGoes />
          <Payload day={offer.example} title={`See it all: ${offer.example.day}, as it would be sent`} />
          <p className="text-xs text-muted-foreground">It starts with today; nothing from before is sent. You can stop any time, and erase what was sent.</p>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" disabled={busy} onClick={() => void turnOn()}>
              Report to {offer.organization}
            </Button>
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => setOffer(undefined)}>
              Don&apos;t
            </Button>
          </div>
        </div>
      )}
      {state?.enabled && (
        <div className="space-y-4 rounded-xl border p-4">
          <div className="flex items-start gap-3 text-sm">
            <Building2 className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
            <div className="min-w-0 [overflow-wrap:anywhere]">
              <p>
                <strong className="font-semibold">{state.organization}</strong> gets this hub&apos;s numbers every day, under the name <strong className="font-semibold">{state.person}</strong>.
              </p>
              <p className="text-xs text-muted-foreground">{state.address}</p>
              <p className="mt-1 text-xs text-muted-foreground">{reportStatus(state)}</p>
            </div>
          </div>
          {state.error && (
            <p role="alert" className="text-xs text-destructive">
              The last report failed: {state.error}. The hub tries again every half hour.
            </p>
          )}
          <WhatGoes />
          {day ? (
            <Payload day={day} title={`${day.day}, in the form it is sent`} open />
          ) : (
            <Button variant="outline" size="sm" disabled={busy} onClick={() => void run(async () => setDay(await api.day()))}>
              Show yesterday&apos;s numbers
            </Button>
          )}
          <div className="flex flex-wrap gap-2 border-t pt-4">
            <Button size="sm" variant="outline" disabled={busy} onClick={() => void turnOff(false)}>
              Stop
            </Button>
            <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" disabled={busy} onClick={() => void turnOff(true)}>
              Stop and erase what was sent
            </Button>
          </div>
        </div>
      )}
      {error && (
        <p role="alert" className="flex flex-wrap items-center gap-2 text-sm text-destructive">
          <span className="min-w-0 [overflow-wrap:anywhere]">{error}</span>
          {!state && (
            <Button variant="outline" size="sm" onClick={() => void read()}>
              Try again
            </Button>
          )}
        </p>
      )}
    </section>
  );
}

// reportStatus says how far the reports are. A day goes once it is over, in
// UTC.
export function reportStatus(state: OrgReport, now = Date.now()): string {
  if (!state.sent_through || !state.sent_at) return `Since ${state.since}; the first report goes once that day is over (UTC).`;
  return `Since ${state.since} · sent through ${state.sent_through}, ${formatTimeAndDay(state.sent_at, now)}`;
}

function WhatGoes() {
  return (
    <dl className="space-y-2 text-sm">
      <div>
        <dt className="font-medium">What is sent</dt>
        <dd className="text-muted-foreground">
          For each day: cost and tokens by agent and model, how long the agents worked, how many tasks were done, failed or hit a limit, and how often each feature was used, on a phone or a desktop.
        </dd>
      </div>
      <div>
        <dt className="font-medium">What is never sent</dt>
        <dd className="text-muted-foreground">Your questions and the answers, projects, repositories, files, machines&apos; names, accounts, emails, keys. A model of a provider you set up is only “other”.</dd>
      </div>
    </dl>
  );
}

function Payload({day, title, open}: {day: OrgDay; title: string; open?: boolean}) {
  return (
    <details open={open} className="rounded-lg border bg-muted/30">
      <summary className="cursor-pointer rounded-lg px-3 py-2 text-sm font-medium outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50">{title}</summary>
      <pre tabIndex={0} aria-label="The report" className="max-h-64 overflow-auto border-t p-3 font-mono text-[11px] leading-relaxed">
        {JSON.stringify(day, null, 2)}
      </pre>
    </details>
  );
}
