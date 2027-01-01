"use client";

import {useState} from "react";
import {ChevronRight, Copy, KeyRound, Pencil, Trash2, UserPlus} from "lucide-react";
import {toast} from "sonner";
import {Button} from "@/components/ui/button";
import {Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle} from "@/components/ui/dialog";
import {copyText} from "@/lib/clipboard";
import {getErrorMessage} from "@/lib/error-utils";
import {formatTokens, formatUSD} from "@/lib/format";
import {eventLabel} from "@/lib/hub-insights";
import {formatWork} from "@/lib/hub-work";
import {agentLabel, modelLabel, personLink, taskCount, type Stats, type StatsAPI, type StatsPerson, type StatsPersonKey} from "@/lib/org-stats";
import {cn} from "@/lib/utils";
import {Heading} from "./overview";

// The features a person's row lists.
const FEATURES = 8;

// People is everyone who may report: what each did in the range, and
// adding one, giving one a new link and removing one.
export function People({api, root, stats, onChanged}: {api: StatsAPI; root: string; stats: Stats; onChanged: () => Promise<void>}) {
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [given, setGiven] = useState<StatsPersonKey>();
  const [removing, setRemoving] = useState<StatsPerson>();
  const [renaming, setRenaming] = useState<{id: string; name: string}>();
  const [open, setOpen] = useState<string>();

  const run = async (what: string, work: () => Promise<void>) => {
    setBusy(true);
    try {
      await work();
      await onChanged();
    } catch (error) {
      toast.error(what, {description: getErrorMessage(error)});
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="mt-10" aria-label="People">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <Heading note="Each turns reporting on in their own hub, with the link you give them">People</Heading>
        <form
          className="flex gap-2 max-sm:w-full"
          onSubmit={(event) => {
            event.preventDefault();
            void run("Couldn't add the person", async () => {
              setGiven(await api.addPerson(name));
              setName("");
            });
          }}
        >
          <input
            aria-label="Name"
            placeholder="Name"
            value={name}
            maxLength={60}
            onChange={(event) => setName(event.target.value)}
            className="h-9 min-w-0 flex-1 rounded-md border bg-background px-3 text-base outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 sm:text-sm"
          />
          <Button type="submit" size="sm" className="h-9" disabled={busy || !name.trim()}>
            <UserPlus aria-hidden="true" /> Add
          </Button>
        </form>
      </div>
      <div className="mt-3 overflow-x-auto rounded-2xl border bg-card shadow-xs">
        {stats.people.length === 0 ? (
          <p className="p-5 text-sm text-muted-foreground">Nobody yet. Add a person, and give them the link that comes up.</p>
        ) : (
          <table className="w-full min-w-[36rem] text-sm">
            <thead className="border-b text-right text-xs text-muted-foreground">
              <tr>
                <th className="py-2.5 pl-4 text-left font-normal">Name</th>
                <th className="px-2 font-normal">Active days</th>
                <th className="px-2 font-normal">Tasks</th>
                <th className="px-2 font-normal">Worked</th>
                <th className="px-2 font-normal">Tokens</th>
                <th className="py-2.5 pr-4 pl-2 font-normal">Cost</th>
              </tr>
            </thead>
            {stats.people.map((person) => {
              const shown = open === person.id;
              return (
                <tbody key={person.id} className="border-b last:border-b-0">
                  <tr className="text-right tabular-nums">
                    <td className="py-1 pl-2 text-left">
                      <button
                        type="button"
                        aria-expanded={shown}
                        onClick={() => setOpen(shown ? undefined : person.id)}
                        className="flex w-full items-center gap-1.5 rounded-md px-1.5 py-1.5 text-left outline-none hover:bg-muted/50 focus-visible:ring-[3px] focus-visible:ring-ring/50"
                      >
                        <ChevronRight aria-hidden="true" className={cn("size-3.5 shrink-0 text-muted-foreground transition-transform motion-reduce:transition-none", shown && "rotate-90")} />
                        <span className="font-medium">{person.name}</span>
                        {!person.reported_at && <span className="text-xs text-muted-foreground">not reporting</span>}
                      </button>
                    </td>
                    <td className="px-2">{person.active_days}</td>
                    <td className="px-2">{taskCount(person)}</td>
                    <td className="px-2">{formatWork(person.work_seconds)}</td>
                    <td className="px-2">{formatTokens(person.tokens)}</td>
                    <td className="pr-4 pl-2">{formatUSD(person.usd)}</td>
                  </tr>
                  {shown && (
                    <tr>
                      <td colSpan={6} className="px-4 pb-4 pl-9">
                        <Details person={person} />
                        <div className="mt-4 flex flex-wrap gap-2">
                          <Button
                            variant="outline"
                            size="sm"
                            disabled={busy}
                            title="The link before stops working"
                            onClick={() => void run("Couldn't make a new link", async () => setGiven(await api.newKey(person.id)))}
                          >
                            <KeyRound aria-hidden="true" /> New link
                          </Button>
                          <Button variant="outline" size="sm" disabled={busy} onClick={() => setRenaming({id: person.id, name: person.name})}>
                            <Pencil aria-hidden="true" /> Rename
                          </Button>
                          <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive" disabled={busy} onClick={() => setRemoving(person)}>
                            <Trash2 aria-hidden="true" /> Remove…
                          </Button>
                        </div>
                      </td>
                    </tr>
                  )}
                </tbody>
              );
            })}
          </table>
        )}
      </div>
      <LinkDialog root={root} given={given} onClose={() => setGiven(undefined)} />
      <Dialog open={renaming !== undefined} onOpenChange={(next) => !next && setRenaming(undefined)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Rename</DialogTitle>
            <DialogDescription>Their hub shows the name too. Their link and figures stay.</DialogDescription>
          </DialogHeader>
          <form
            className="flex gap-2"
            onSubmit={(event) => {
              event.preventDefault();
              if (!renaming) return;
              void run("Couldn't rename the person", async () => {
                await api.rename(renaming.id, renaming.name);
                setRenaming(undefined);
              });
            }}
          >
            <input
              aria-label="New name"
              value={renaming?.name ?? ""}
              maxLength={60}
              onChange={(event) => setRenaming(renaming && {...renaming, name: event.target.value})}
              className="h-9 min-w-0 flex-1 rounded-md border bg-background px-3 text-base outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 sm:text-sm"
            />
            <Button type="submit" className="h-9" disabled={busy || !renaming?.name.trim()}>
              Save
            </Button>
          </form>
        </DialogContent>
      </Dialog>
      <Dialog open={removing !== undefined} onOpenChange={(next) => !next && setRemoving(undefined)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Remove {removing?.name}?</DialogTitle>
            <DialogDescription>Everything they reported is erased, and their link stops working.</DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setRemoving(undefined)}>
              Cancel
            </Button>
            <Button
              variant="destructive"
              disabled={busy}
              onClick={() => {
                const person = removing;
                if (!person) return;
                void run("Couldn't remove the person", async () => {
                  await api.remove(person.id);
                  setRemoving(undefined);
                });
              }}
            >
              Remove and erase
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </section>
  );
}

function Details({person}: {person: StatsPerson}) {
  if (person.active_days === 0) return <p className="text-sm text-muted-foreground">{person.reported_at ? "Nothing in this range." : "Their hub hasn't reported. They turn it on with their link."}</p>;
  const pages = person.phone + person.desktop;
  const rows: [string, string][] = [
    ["Tasks", `${person.completed} done · ${person.failed} failed · ${person.limited} hit a limit · ${person.handed_out} handed out from the hub`],
    ["Agents", person.agents.map((row) => `${agentLabel(row.key)} ${formatWork(row.work_seconds)}`).join(" · ")],
    ["Models", person.models.map((row) => `${modelLabel(row.key)} ${formatUSD(row.usd)}`).join(" · ")],
    ["Uses most", person.features.slice(0, FEATURES).map((row) => `${eventLabel(row.name)} ${row.count}`).join(" · ")],
    ["Where", pages > 0 ? `${Math.round((person.phone / pages) * 100)}% on a phone` : ""],
  ];
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-sm">
      {rows.map(([label, value]) => (
        <div key={label} className="contents">
          <dt className="text-muted-foreground">{label}</dt>
          <dd>{value || "–"}</dd>
        </div>
      ))}
    </dl>
  );
}

// LinkDialog shows a person's link, which the collector says only once.
function LinkDialog({root, given, onClose}: {root: string; given?: StatsPersonKey; onClose: () => void}) {
  const link = given ? personLink(root, given.key) : "";
  return (
    <Dialog open={given !== undefined} onOpenChange={(next) => !next && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{given?.name}&apos;s link</DialogTitle>
          <DialogDescription>
            Give it to {given?.name} alone: it shows once. They paste it in Hub settings → Organization, see what their hub would report, and turn it on.
          </DialogDescription>
        </DialogHeader>
        <p className="rounded-lg border bg-muted/40 p-3 font-mono text-xs select-all [overflow-wrap:anywhere]" data-person-link>
          {link}
        </p>
        <p className="text-xs text-muted-foreground">Their hub must reach this address without a sign-in page in front of it.</p>
        <Button
          onClick={() =>
            void copyText(link).then(
              () => toast.success("Link copied"),
              (error: unknown) => toast.error("Couldn't copy it", {description: getErrorMessage(error)}),
            )
          }
        >
          <Copy aria-hidden="true" /> Copy the link
        </Button>
      </DialogContent>
    </Dialog>
  );
}
