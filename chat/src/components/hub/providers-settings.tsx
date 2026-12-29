"use client";

import {useEffect, useMemo, useRef, useState} from "react";
import {Activity, Bot, Cloud, LoaderCircle, LockKeyhole, Pencil, Plus, Server, ShieldCheck, Sparkles, Trash2} from "lucide-react";
import {Button} from "@/components/ui/button";
import type {HubInstance} from "@/lib/hub";
import {
  changeOf,
  keptChange,
  maxProviders,
  providerEndpoint,
  providerModelsText,
  providerName,
  withPriceChoice,
  type Provider,
  type ProviderDraft,
} from "@/lib/hub-providers";
import {providerPeriod, providerTitle, providerTotals, type ProviderTotal} from "@/lib/hub-spend";
import {providerHealthTotals, type ProviderHealthTotal} from "@/lib/provider-health";
import {cn} from "@/lib/utils";
import {ProviderEditor, ProviderTile} from "./provider-editor";
import {PricesNote, ProviderPrices, RefreshPrices} from "./provider-prices";
import {ProviderHealthLine} from "./provider-health";
import {useProviders} from "./use-providers";

// What the editor edits: a provider by its ID, or a new one (null).
type Editing = {id: string | null};

// ProvidersSettings is the Providers section of the hub's settings: the
// model providers kept on the hub, which the AgentAPIs that report to it
// get, keys included. It reads them when it first shows. Each change saves
// the whole list (PUT /api/providers); the list shows the hub's answer, and
// a refused change keeps the editor open with a toast. editor tells the
// dialog whether the editor is open, and closes it: Escape closes the
// editor first, and a click outside doesn't lose what it holds. Each
// provider says what the instances' agents used it for, once some report it.
export function ProvidersSettings({
  root,
  instances,
  editor,
  headingRef,
}: {
  root: string;
  instances?: HubInstance[];
  editor: React.RefObject<{open: boolean; cancel: () => void} | null>;
  headingRef?: React.Ref<HTMLHeadingElement>;
}) {
  const {api, snapshot, loadError, saving, save, refreshing, refreshPrices} = useProviders(root);
  const usage = useMemo(() => providerTotals(instances ?? []), [instances]);
  const health = useMemo(() => providerHealthTotals(instances ?? []), [instances]);
  const [editing, setEditing] = useState<Editing | null>(null);
  const [deleting, setDeleting] = useState<string | null>(null);
  // A save may close only the operation that started it, not an editor or
  // confirmation opened while its request was under way.
  const operation = useRef(0);

  // Closed with the dialog, it leaves no editor open behind.
  useEffect(
    () => () => {
      editor.current = null;
    },
    [editor],
  );
  useEffect(() => {
    editor.current = {
      open: editing !== null || deleting !== null,
      cancel: () => {
        operation.current++;
        setEditing(null);
        setDeleting(null);
      },
    };
  });

  const list = snapshot?.providers ?? [];
  // commit saves draft in place of previous, or after the others.
  const commit = async (draft: ProviderDraft, previous: Provider | undefined) => {
    const started = operation.current;
    const change = changeOf(draft, previous);
    const next = previous ? list.map((each) => (each.id === previous.id ? change : keptChange(each))) : [...list.map(keptChange), change];
    if ((await save(next)) && operation.current === started) setEditing(null);
  };
  // choosePrice saves a model's price choice, the rest as it is.
  const choosePrice = (provider: Provider, model: string, choice: string | undefined) =>
    save(list.map((each) => (each.id === provider.id ? withPriceChoice(each, model, choice) : keptChange(each))));
  const remove = async (provider: Provider) => {
    const started = operation.current;
    if ((await save(list.filter((each) => each.id !== provider.id).map(keptChange))) && operation.current === started) setDeleting(null);
  };

  const full = list.length >= maxProviders;
  const adding = editing?.id === null;
  const startAdding = () => {
    operation.current++;
    setDeleting(null);
    setEditing({id: null});
  };
  const cancelEditing = () => {
    operation.current++;
    setEditing(null);
  };
  return (
    <section aria-labelledby="hub-settings-providers" className="space-y-4">
      <div className="flex flex-wrap items-start justify-end gap-x-3 gap-y-2 sm:flex-nowrap">
        <div className="min-w-0 flex-1 max-sm:basis-full">
          <h3 id="hub-settings-providers" ref={headingRef} tabIndex={-1} className="flex items-baseline gap-2 text-base font-semibold outline-none">
            Providers
            {list.length > 0 && (
              <span className="text-xs font-normal text-muted-foreground tabular-nums">
                {list.length}/{maxProviders}
              </span>
            )}
          </h3>
          <p className="text-sm text-pretty text-muted-foreground">
            Gateways your Claude Code and Codex sessions can switch to. Every machine joined to this hub gets them within a minute.
          </p>
        </div>
        {list.length > 0 && snapshot?.prices?.enabled && <RefreshPrices refreshing={refreshing} onRefresh={() => void refreshPrices()} />}
        {list.length > 0 && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="h-9 shrink-0"
            disabled={full || adding || saving}
            title={full ? `The hub keeps at most ${maxProviders}` : undefined}
            onClick={startAdding}
          >
            <Plus /> Add
          </Button>
        )}
      </div>

      {snapshot === undefined &&
        (loadError ? (
          <p role="alert" className="text-sm text-destructive">
            Couldn&apos;t read the providers: {loadError}
          </p>
        ) : (
          <div aria-busy="true" aria-label="Loading the providers" className="space-y-2">
            {[0, 1].map((each) => (
              <div key={each} className="h-[76px] animate-pulse rounded-2xl border bg-muted/40" />
            ))}
          </div>
        ))}

      {snapshot !== undefined && list.length === 0 && !adding && (
        <div className="relative overflow-hidden rounded-2xl border border-dashed px-6 py-9 text-center">
          <div aria-hidden="true" className="mx-auto mb-4 flex w-fit items-center gap-2 text-muted-foreground">
            <span className="grid size-9 place-items-center rounded-xl border bg-card shadow-xs">
              <Bot className="size-4" />
            </span>
            <span className="h-px w-8 bg-gradient-to-r from-border to-foreground/30" />
            <span className="grid size-11 place-items-center rounded-2xl bg-foreground text-background shadow-sm">
              <Cloud className="size-5" />
            </span>
            <span className="h-px w-8 bg-gradient-to-l from-border to-foreground/30" />
            <span className="grid size-9 place-items-center rounded-xl border bg-card shadow-xs">
              <Server className="size-4" />
            </span>
          </div>
          <p className="text-sm font-medium">No providers yet</p>
          <p className="mx-auto mt-1 max-w-sm text-sm text-pretty text-muted-foreground">
            Add a LiteLLM, vLLM or other OpenAI- or Anthropic-compatible gateway once, and every session on every machine can switch to its models.
          </p>
          <Button type="button" size="sm" className="mt-5 h-9" onClick={startAdding}>
            <Plus /> Add a provider
          </Button>
        </div>
      )}

      {list.length > 0 && (
        <ul aria-label="Providers" className="space-y-2">
          {list.map((provider) =>
            editing?.id === provider.id ? (
              <li key={provider.id} className="rounded-2xl border bg-card p-4 shadow-xs ring-1 ring-ring/10">
                <ProviderEditor
                  api={api}
                  provider={provider}
                  others={list.filter((each) => each.id !== provider.id).map((each) => each.id)}
                  saving={saving}
                  onSave={(draft) => void commit(draft, provider)}
                  onCancel={cancelEditing}
                />
              </li>
            ) : deleting === provider.id ? (
              <li
                key={provider.id}
                role="group"
                aria-label={`Delete ${providerName(provider)}`}
                className="flex items-center gap-3 rounded-2xl border border-destructive/30 bg-destructive/5 py-3 pr-3 pl-4"
              >
                <Trash2 className="size-4 shrink-0 text-destructive" aria-hidden="true" />
                <p className="min-w-0 flex-1 text-sm">
                  Delete <span className="font-medium">{providerName(provider)}</span>
                  {provider.has_key && " and its key"}? Sessions on it go back to their own provider when they start again.
                </p>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="h-8 shrink-0"
                  onClick={() => {
                    operation.current++;
                    setDeleting(null);
                  }}
                >
                  Cancel
                </Button>
                <Button autoFocus type="button" variant="destructive" size="sm" className="h-8 shrink-0" disabled={saving} onClick={() => void remove(provider)}>
                  {saving && <LoaderCircle className="animate-spin" />}
                  Delete
                </Button>
              </li>
            ) : (
              <ProviderRow
                key={provider.id}
                provider={provider}
                usage={usage.counted > 0 ? (usage.providers.find((total) => total.provider === provider.id) ?? null) : undefined}
                prices={
                  snapshot?.prices?.enabled && (
                    <ProviderPrices api={api} provider={provider} saving={saving} onChoose={(model, choice) => choosePrice(provider, model, choice)} />
                  )
                }
                health={health.get(provider.id)}
                onEdit={() => {
                  operation.current++;
                  setDeleting(null);
                  setEditing({id: provider.id});
                }}
                onDelete={() => {
                  operation.current++;
                  setDeleting(provider.id);
                }}
              />
            ),
          )}
        </ul>
      )}

      {adding && (
        <div className="rounded-2xl border bg-card p-4 shadow-xs ring-1 ring-ring/10">
          <ProviderEditor api={api} others={list.map((each) => each.id)} saving={saving} onSave={(draft) => void commit(draft, undefined)} onCancel={cancelEditing} />
        </div>
      )}

      {list.length > 0 && snapshot?.prices?.enabled && <PricesNote status={snapshot.prices} />}
      {list.length > 0 && (
        <p className="flex gap-2 text-xs leading-5 text-pretty text-muted-foreground">
          <ShieldCheck className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
          <span>
            Keys travel sealed with the hub&apos;s secret, and every joined machine gets them; an agent running on a provider calls it through Tendyard&apos;s local proxy and never sees its key. A provider with
            the same ID in a machine&apos;s <code className="font-mono">~/.agentapi/config.yaml</code> wins there.
          </span>
        </p>
      )}
    </section>
  );
}

// ProviderRow is a provider in the list: who it is, where it runs, its
// models, whether it has a key, what the agents used it for (usage: null
// for nothing in the last 7 days, none while no agent reports it), how it
// answered them in the last hour (health, once they called it) and the
// prices of its models (prices, while the hub looks them up).
// Its buttons show on hover and focus where there is a pointer, always on a
// touch screen.
function ProviderRow({
  provider,
  usage,
  prices,
  health,
  onEdit,
  onDelete,
}: {
  provider: Provider;
  usage?: ProviderTotal | null;
  prices?: React.ReactNode;
  health?: ProviderHealthTotal;
  onEdit: () => void;
  onDelete: () => void;
}) {
  const models = provider.models ?? [];
  const shown = models.slice(0, 3);
  return (
    <li
      data-provider={provider.id}
      className="group relative flex items-center gap-3 rounded-2xl border bg-card py-3 pr-2 pl-3 transition-[border-color,box-shadow] hover:border-foreground/15 hover:shadow-xs"
    >
      <ProviderTile provider={provider} />
      <div className="min-w-0 flex-1 space-y-1">
        <p className="flex min-w-0 items-center gap-2">
          <span className="truncate text-sm font-medium">{providerName(provider)}</span>
          <KeyBadge hasKey={provider.has_key} />
        </p>
        <p className="flex min-w-0 items-center gap-1.5 font-mono text-xs text-muted-foreground">
          {provider.name && (
            <>
              <span className="shrink-0">{provider.id}</span>
              <span aria-hidden="true" className="opacity-50">
                ·
              </span>
            </>
          )}
          <span className="truncate" title={provider.base_url}>
            {providerEndpoint(provider.base_url)}
          </span>
        </p>
        <div className="flex min-w-0 flex-wrap items-center gap-1" aria-label={providerModelsText(provider)}>
          {shown.length === 0 ? (
            <span className="inline-flex items-center gap-1 text-xs text-muted-foreground">
              <Sparkles className="size-3" aria-hidden="true" />
              Its models, as it lists them
            </span>
          ) : (
            <>
              {shown.map((model) => (
                <span key={model.id} className="max-w-40 truncate rounded-full border bg-background px-2 py-px font-mono text-[11px]">
                  {model.name || model.id}
                </span>
              ))}
              {models.length > shown.length && <span className="text-[11px] text-muted-foreground tabular-nums">+{models.length - shown.length}</span>}
            </>
          )}
        </div>
        {usage !== undefined && <ProviderUsage usage={usage} />}
        {health && <ProviderHealthLine health={health} />}
        {prices}
      </div>
      <div className="flex shrink-0 items-center transition-opacity [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-focus-within:opacity-100 [@media(hover:hover)]:group-hover:opacity-100">
        <IconButton label={`Edit ${providerName(provider)}`} onClick={onEdit}>
          <Pencil />
        </IconButton>
        <IconButton label={`Delete ${providerName(provider)}`} className="hover:text-destructive" onClick={onDelete}>
          <Trash2 />
        </IconButton>
      </div>
    </li>
  );
}

// ProviderUsage is a provider's tokens and their cost in the last 24 hours
// and 7 days, of the agents that report them, each scope once.
function ProviderUsage({usage}: {usage: ProviderTotal | null}) {
  return (
    <p className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground tabular-nums" title={usage ? providerTitle(usage) : undefined} data-provider-usage>
      <Activity className="size-3 shrink-0" aria-hidden="true" />
      <span className="truncate">
        {usage ? `24h ${providerPeriod(usage.day, usage.dayTokens)} · 7d ${providerPeriod(usage.week, usage.weekTokens)}` : "No calls in the last 7 days"}
      </span>
    </p>
  );
}

// KeyBadge says whether a provider has a key, which the hub doesn't show.
function KeyBadge({hasKey}: {hasKey: boolean}) {
  return hasKey ? (
    <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-emerald-500/10 px-1.5 py-px text-[11px] font-medium text-emerald-700 dark:text-emerald-400">
      <LockKeyhole className="size-3" aria-hidden="true" />
      Key
    </span>
  ) : (
    <span className="inline-flex shrink-0 items-center rounded-full border border-dashed px-1.5 py-px text-[11px] text-muted-foreground">No key</span>
  );
}

function IconButton({label, className, ...props}: React.ComponentProps<typeof Button> & {label: string}) {
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon"
      aria-label={label}
      title={label}
      className={cn("size-9 rounded-full text-muted-foreground hover:text-foreground disabled:opacity-30", className)}
      {...props}
    />
  );
}
