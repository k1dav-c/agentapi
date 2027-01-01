"use client";

import {useEffect, useRef, useState} from "react";
import {Check, ChevronRight, CircleAlert, CircleCheck, CircleX, Eye, EyeOff, LoaderCircle, Plug} from "lucide-react";
import {Button} from "@/components/ui/button";
import {Kbd} from "@/components/ui/kbd";
import {getErrorMessage} from "@/lib/error-utils";
import type {createHubAPI} from "@/lib/hub-api";
import {
  checkFailureText,
  draftOf,
  draftProblem,
  parseModelIDs,
  providerHue,
  providerMonogram,
  providerName,
  toggleModel,
  type Provider,
  type ProviderDraft,
  type ProviderModel,
} from "@/lib/hub-providers";
import {cn} from "@/lib/utils";
import {fieldClass} from "./styles";

// The settings' provider editor, with its connection check, and the tile
// a provider is drawn with.

// The answer of a connection check: the models the provider listed and how
// fast, or why it failed; checking while it runs.
type Check =
  | {state: "checking"}
  | {state: "ok"; models: ProviderModel[]; latency: number}
  | {state: "failed"; reason: string};

// ProviderEditor edits a provider, or a new one without provider. Its ID is
// fixed once it is added: the hub keeps a key by ID, and sessions name the
// provider by it. The key is write-only: empty keeps the one it has. Check
// connection asks the provider for its models from the hub, with the key
// typed or kept, and offers them to pick. ⌘/Ctrl+Enter saves.
export function ProviderEditor({
  api,
  provider,
  others,
  saving,
  onSave,
  onCancel,
}: {
  api: ReturnType<typeof createHubAPI>;
  provider?: Provider;
  others: readonly string[];
  saving: boolean;
  onSave: (draft: ProviderDraft) => void;
  onCancel: () => void;
}) {
  const [draft, setDraft] = useState(() => draftOf(provider));
  const [check, setCheck] = useState<Check | null>(null);
  const checkGeneration = useRef(0);
  const [showKey, setShowKey] = useState(false);
  const [advanced, setAdvanced] = useState(() => !!provider?.anthropic_base_url);
  // A change of the URL or the key makes the last check stale, including one
  // whose request has not answered yet.
  const set = (change: Partial<ProviderDraft>) => {
    setDraft((current) => ({...current, ...change}));
    if ("baseURL" in change || "anthropicBaseURL" in change || "key" in change || "removeKey" in change) {
      checkGeneration.current++;
      setCheck(null);
    }
  };
  // A problem shows once the user tried to save.
  const [tried, setTried] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  useEffect(() => {
    const checks = checkGeneration;
    form.current?.scrollIntoView({block: "nearest"});
    return () => {
      checks.current++;
    };
  }, []);
  const problem = draftProblem(draft, others);
  const submit = () => {
    setTried(true);
    if (problem || saving) return;
    onSave(draft);
  };
  const runCheck = async () => {
    const generation = ++checkGeneration.current;
    setCheck({state: "checking"});
    const key = draft.removeKey ? "" : draft.key.trim();
    try {
      const result = await api.checkProvider({
        id: provider?.id ?? draft.id.trim(),
        base_url: draft.baseURL.trim(),
        anthropic_base_url: draft.anthropicBaseURL.trim(),
        // Without a key typed, the hub checks with the one it keeps only at
        // unchanged endpoints.
        ...(key || draft.removeKey || !provider?.has_key ? {api_key: key} : {}),
      });
      if (checkGeneration.current === generation) setCheck({state: "ok", models: result.models, latency: result.latency_ms});
    } catch (error) {
      if (checkGeneration.current === generation) setCheck({state: "failed", reason: getErrorMessage(error)});
    }
  };
  const picked = new Set(parseModelIDs(draft.models));
  const isNew = !provider;
  const canCheck = /^https?:\/\/[^/?#]/i.test(draft.baseURL.trim()) && check?.state !== "checking";
  return (
    <form
      ref={form}
      aria-label={isNew ? "New provider" : `Edit ${providerName(provider)}`}
      className="space-y-5"
      onSubmit={(event) => {
        event.preventDefault();
        submit();
      }}
      onKeyDown={(event) => {
        if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
          event.preventDefault();
          submit();
        }
      }}
    >
      <div className="flex items-center gap-3">
        <ProviderTile provider={{id: draft.id.trim() || "new", name: draft.name.trim() || draft.id.trim() || "New"}} className="size-9 rounded-lg text-xs" />
        <div className="min-w-0">
          <p className="truncate text-sm font-semibold">{isNew ? "New provider" : providerName(provider)}</p>
          <p className="text-xs text-muted-foreground">{isNew ? "An OpenAI- or Anthropic-compatible endpoint" : "Changes reach every machine within a minute"}</p>
        </div>
      </div>

      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="ID" hint={isNew ? "Lowercase, - and _" : "Fixed once added"}>
          <input
            autoFocus={isNew}
            value={draft.id}
            disabled={!isNew}
            maxLength={63}
            onChange={(event) => set({id: event.target.value})}
            placeholder="gateway"
            spellCheck={false}
            autoCapitalize="off"
            aria-label="ID"
            className={cn(fieldClass, "font-mono disabled:opacity-60")}
          />
        </Field>
        <Field label="Name" hint="Optional">
          <input
            autoFocus={!isNew}
            value={draft.name}
            onChange={(event) => set({name: event.target.value})}
            placeholder={draft.id || "LiteLLM gateway"}
            aria-label="Name"
            className={fieldClass}
          />
        </Field>
      </div>

      <div className="space-y-3">
        <Field label="Base URL" note="Codex calls <base URL>/responses; Claude Code calls it without /v1, plus /v1/messages.">
          <input
            type="url"
            value={draft.baseURL}
            onChange={(event) => set({baseURL: event.target.value})}
            placeholder="https://gateway.example.com/v1"
            spellCheck={false}
            aria-label="Base URL"
            className={cn(fieldClass, "font-mono")}
          />
        </Field>
        <div className="space-y-1.5">
          <Field label="API key" hint={provider?.has_key ? undefined : "Optional"}>
            <span className="relative block">
              <input
                type={showKey ? "text" : "password"}
                autoComplete="new-password"
                value={draft.key}
                disabled={draft.removeKey}
                onChange={(event) => set({key: event.target.value})}
                placeholder={draft.removeKey ? "Removed on save" : provider?.has_key ? "Kept · type to replace" : "None"}
                spellCheck={false}
                aria-label="API key"
                className={cn(fieldClass, "pr-11 font-mono disabled:opacity-60")}
              />
              <button
                type="button"
                aria-label={showKey ? "Hide the key" : "Show the key"}
                aria-pressed={showKey}
                disabled={!draft.key}
                onClick={() => setShowKey((shown) => !shown)}
                className="absolute inset-y-0 right-1 my-auto grid size-9 place-items-center rounded-md text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/40 disabled:opacity-30"
              >
                {showKey ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
              </button>
            </span>
          </Field>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs text-muted-foreground">Sent to every joined machine; it can&apos;t be read back here.</p>
            {provider?.has_key && (
              <label className="flex items-center gap-2 text-xs">
                <input
                  type="checkbox"
                  checked={draft.removeKey}
                  onChange={(event) => set({removeKey: event.target.checked, key: ""})}
                  className="size-3.5 accent-destructive"
                />
                Remove the key
              </label>
            )}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" variant="outline" size="sm" className="h-9" disabled={!canCheck} onClick={() => void runCheck()}>
            {check?.state === "checking" ? <LoaderCircle className="animate-spin" /> : <Plug />}
            Check connection
          </Button>
          <CheckStatus check={check} />
        </div>
      </div>

      <Field label="Models" hint="Optional" note="One ID per line or comma-separated. Empty offers what the provider lists at <base URL>/models.">
        <textarea
          value={draft.models}
          onChange={(event) => set({models: event.target.value})}
          rows={3}
          placeholder={"Kimi-K3-NVFP4\nGLM-5"}
          spellCheck={false}
          aria-label="Models"
          className={cn(fieldClass, "h-auto min-h-20 resize-y py-2.5 font-mono leading-6")}
        />
      </Field>
      {check?.state === "ok" && check.models.length > 0 && (
        <div className="-mt-2 space-y-2 rounded-xl bg-muted/50 p-3">
          <p className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
            <span>Tap to offer only some of them; none picked offers them all.</span>
            {picked.size > 0 && (
              <button type="button" className="shrink-0 font-medium text-foreground underline-offset-2 hover:underline" onClick={() => set({models: ""})}>
                Offer all
              </button>
            )}
          </p>
          <div role="group" aria-label="The provider's models" className="flex max-h-40 flex-wrap gap-1.5 overflow-y-auto">
            {check.models.map((model) => {
              const on = picked.has(model.id);
              return (
                <button
                  key={model.id}
                  type="button"
                  aria-pressed={on}
                  onClick={() => set({models: toggleModel(draft.models, model.id)})}
                  className={cn(
                    "inline-flex h-7 items-center gap-1 rounded-full border px-2.5 font-mono text-xs transition-colors outline-none focus-visible:ring-[3px] focus-visible:ring-ring/40",
                    on ? "border-primary bg-primary text-primary-foreground" : "bg-background hover:border-foreground/40",
                  )}
                >
                  {on && <Check className="size-3" aria-hidden="true" />}
                  {model.name || model.id}
                </button>
              );
            })}
          </div>
        </div>
      )}

      <div className="rounded-xl border border-dashed">
        <button
          type="button"
          aria-expanded={advanced}
          onClick={() => setAdvanced((open) => !open)}
          className="flex w-full items-center gap-2 rounded-xl px-3 py-2.5 text-left text-xs font-medium text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/40"
        >
          <ChevronRight className={cn("size-3.5 transition-transform", advanced && "rotate-90")} aria-hidden="true" />
          Advanced
          {!advanced && draft.anthropicBaseURL && <span className="ml-auto font-mono font-normal">Anthropic URL set</span>}
        </button>
        {advanced && (
          <div className="px-3 pb-3">
            <Field label="Anthropic base URL" hint="Optional" note="For Claude Code, when its endpoint isn't the base URL without /v1.">
              <input
                type="url"
                value={draft.anthropicBaseURL}
                onChange={(event) => set({anthropicBaseURL: event.target.value})}
                placeholder={draft.baseURL.trim().replace(/\/+$/, "").replace(/\/v1$/, "") || "https://gateway.example.com"}
                spellCheck={false}
                aria-label="Anthropic base URL"
                className={cn(fieldClass, "font-mono")}
              />
            </Field>
          </div>
        )}
      </div>

      {tried && problem && (
        <p role="alert" className="flex items-center gap-2 text-sm text-destructive">
          <CircleAlert className="size-4 shrink-0" aria-hidden="true" />
          {problem}
        </p>
      )}
      <div className="flex items-center justify-end gap-2 border-t pt-4">
        <span className="mr-auto hidden text-xs text-muted-foreground sm:inline">
          <span className="inline-flex items-center gap-1 whitespace-nowrap">
            <Kbd small>⌘/Ctrl</Kbd>
            <Kbd small>Enter</Kbd>
            saves
          </span>
        </span>
        <Button
          type="button"
          variant="ghost"
          className="h-9"
          onClick={() => {
            checkGeneration.current++;
            onCancel();
          }}
        >
          Cancel
        </Button>
        <Button type="submit" className="h-9 min-w-20" disabled={saving || (tried && !!problem)}>
          {saving && <LoaderCircle className="animate-spin" />}
          {isNew ? "Add provider" : "Save"}
        </Button>
      </div>
    </form>
  );
}

// CheckStatus is the answer of the last connection check, announced.
function CheckStatus({check}: {check: Check | null}) {
  return (
    <p role="status" aria-live="polite" className="min-w-0 flex-1 text-xs">
      {check?.state === "checking" && <span className="text-muted-foreground">Asking the provider from the hub…</span>}
      {check?.state === "ok" && (
        <span className="inline-flex items-center gap-1.5 font-medium text-emerald-700 dark:text-emerald-400">
          <CircleCheck className="size-3.5 shrink-0" aria-hidden="true" />
          Reached in {check.latency} ms · {check.models.length === 1 ? "1 model" : `${check.models.length} models`}
        </span>
      )}
      {check?.state === "failed" && (
        <span className="inline-flex min-w-0 items-start gap-1.5 text-destructive">
          <CircleX className="mt-px size-3.5 shrink-0" aria-hidden="true" />
          <span className="line-clamp-2 break-words" title={check.reason}>
            {checkFailureText(check.reason)}
          </span>
        </span>
      )}
    </p>
  );
}

// Field is a labeled field, with a hint beside the label and a note under
// it.
function Field({label, hint, note, children}: {label: string; hint?: string; note?: string; children: React.ReactNode}) {
  return (
    <label className="block space-y-1.5">
      <span className="flex items-baseline justify-between gap-2 text-sm font-medium">
        {label}
        {hint && <span className="text-xs font-normal text-muted-foreground">{hint}</span>}
      </span>
      {children}
      {note && <span className="block text-xs text-muted-foreground">{note}</span>}
    </label>
  );
}

// ProviderTile is a provider's monogram, in a hue of its own.
export function ProviderTile({provider, className}: {provider: {id: string; name?: string}; className?: string}) {
  const hue = providerHue(provider.id);
  return (
    <span
      aria-hidden="true"
      style={{"--hue": hue} as React.CSSProperties}
      className={cn(
        "grid size-10 shrink-0 place-items-center rounded-xl text-[13px] font-semibold tracking-tight",
        "bg-[oklch(0.94_0.04_var(--hue))] text-[oklch(0.42_0.12_var(--hue))] ring-1 ring-[oklch(0.42_0.12_var(--hue)/0.12)] ring-inset",
        "dark:bg-[oklch(0.32_0.06_var(--hue))] dark:text-[oklch(0.88_0.08_var(--hue))] dark:ring-[oklch(0.88_0.08_var(--hue)/0.12)]",
        className,
      )}
    >
      {providerMonogram(providerName(provider))}
    </span>
  );
}

