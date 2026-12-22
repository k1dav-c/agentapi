"use client";

import { useCallback, useEffect, useState, type ReactNode } from "react";
import { Brain, ChevronDown, ClipboardList, Cloud, Hand, Info, LoaderCircle, Shield, ShieldCheck, TriangleAlert, UserRound, UserRoundPlus, Zap } from "lucide-react";
import { toast } from "sonner";
import {useChatActions, useChatSelector} from "./chat-provider";
import { AddAccountDialog } from "./add-account-dialog";
import { Button } from "./ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "./ui/dropdown-menu";
import type { AgentSettings, PermissionMode, ProviderHealth } from "@/lib/chat-api";
import { getErrorMessage } from "@/lib/error-utils";
import { accountChoices, accountIdentity, accountNote, accountSameAs, accountTitle, DEFAULT_ACCOUNT, hasAccounts, modeMeta, modelChange, modelGroups, modelLabel, modelValue, effortsOf, providerLabel, providerSwitchHint } from "@/lib/session-settings";
import { providerHue, providerMonogram } from "@/lib/hub-providers";
import { errorCode, statusOf, track, trackError, type InsightsProps } from "@/lib/insights";
import { providerFailing, providerHealthTitle } from "@/lib/provider-health";
import { OPEN_SETTINGS_EVENT, type SettingsMenu } from "@/lib/slash-commands";
import { cn } from "@/lib/utils";
import {useLoaded} from "@/lib/use-loaded";
import {agentDisplayName} from "@/lib/agents";

const MODE_ICONS: Record<PermissionMode, ReactNode> = {
  bypass: <Zap />,
  auto: <ShieldCheck />,
  ask: <Hand />,
  plan: <ClipboardList />,
};

// The agent's permission mode, model and reasoning effort in the composer's
// toolbar (native agents with the settings capability). Each opens a menu
// that switches it; the values come from GET /settings when it opens. The
// model menu has the agent's own models, then those of the model providers
// it can switch to (Claude Code, Codex), and the accounts it can run on
// when there is more than one (agentapi account add), with Add account…,
// which creates another (AddAccountDialog).
export function SessionSettings({ className }: { className?: string }) {
  const features = useChatSelector((chat) => chat.features);
  const agentSettings = useChatSelector((chat) => chat.agentSettings);
  const agentType = useChatSelector((chat) => chat.agentType);
  // The agent works on a turn, which an account switch waits for; while it
  // waits for a login the status says running too, but no turn runs.
  const busy = useChatSelector((chat) => chat.serverStatus === "running" && chat.loginRequired === null);
  const awaitingLogin = useChatSelector((chat) => chat.loginRequired !== null);
  const {getSettings, updateSettings, createAccount} = useChatActions();
  // The Add account dialog is open.
  const [adding, setAdding] = useState(false);
  // The menu that is open, also when a slash command opened it.
  const [openMenu, setOpenMenu] = useState<SettingsMenu | null>(null);
  // The choices (GET /settings), and what changing a setting returned; the
  // last ones show while they are read again.
  const [choices, load, setChoices] = useLoaded(useCallback(async () => (await getSettings()).options, [getSettings]));
  const options = choices?.data ?? null;
  const loading = choices?.state === "loading";
  const loadError = choices?.state === "error" ? getErrorMessage(choices.error) : "";
  const [saving, setSaving] = useState(false);
  // The provider being switched to, while the switch runs: Codex starts
  // again, which takes seconds.
  const [switching, setSwitching] = useState<string | null>(null);
  const enabled = features.settings && agentSettings !== null;

  // The names of the models (the settings carry ids) and whether the agent
  // has permission modes come with the choices, and so does who an account
  // is signed in as, once its login is done.
  useEffect(() => {
    if (enabled) load();
  }, [enabled, awaitingLogin, load]);

  // /model, /effort and /mode without a value open the menu.
  useEffect(() => {
    if (!enabled) return;
    const onOpen = (event: Event) => {
      setOpenMenu((event as CustomEvent<SettingsMenu>).detail);
      load();
    };
    window.addEventListener(OPEN_SETTINGS_EVENT, onOpen);
    return () => window.removeEventListener(OPEN_SETTINGS_EVENT, onOpen);
  }, [enabled, load]);

  if (!enabled || !agentSettings) return null;

  // The choices can change with the agent (a restart, a new login), so
  // they are asked for again whenever a menu opens; the last ones show
  // meanwhile.
  const onOpenChange = (menu: SettingsMenu) => (open: boolean) => {
    setOpenMenu(open ? menu : null);
    if (open) load();
  };

  const apply = async (change: AgentSettings) => {
    setSaving(true);
    const to = change.account
      ? `the ${accountTitle(options, change.account)} account`
      : change.provider
        ? providerLabel(options, change.provider) || "the agent's own provider"
        : null;
    setSwitching(to);
    const variant = settingChanged(change);
    try {
      const answer = await updateSettings(change);
      setChoices(answer.options);
      track("settings.change", {variant, result: "done"});
      if (change.account) toast.success(`Now on the ${accountTitle(answer.options, answer.settings.account ?? change.account)} account`, { description: "Same conversation, same session." });
      else if (to) toast.success(`Now on ${modelLabel(answer.options, answer.settings.model ?? "", answer.settings.provider)}`, { description: `via ${to}` });
    } catch (error) {
      track("settings.change", {variant, result: "error", error: errorCode(statusOf(error))});
      trackError(errorCode(statusOf(error)));
      toast.error(to ? `Couldn't switch to ${to}` : "Couldn't change the setting", { description: getErrorMessage(error) });
    } finally {
      setSaving(false);
      setSwitching(null);
    }
  };

  // Switches to an account the dialog created: the agent starts again on
  // it and waits for its login. A refusal goes back to the dialog.
  const switchToNew = async (name: string) => {
    setSaving(true);
    setSwitching("the new account");
    try {
      const answer = await updateSettings({ account: name });
      setChoices(answer.options);
      track("settings.change", {variant: "account", result: "done"});
    } catch (error) {
      track("settings.change", {variant: "account", result: "error", error: errorCode(statusOf(error))});
      throw error;
    } finally {
      setSaving(false);
      setSwitching(null);
    }
  };

  const mode = agentSettings.permission_mode;
  const meta = modeMeta(mode);
  // Pi has no permission modes: its trigger shows once the options say so.
  const showMode = mode !== undefined || (options?.permission_modes.length ?? 0) > 0;
  const provider = agentSettings.provider;
  const efforts = effortsOf(options, agentSettings.model, provider);
  // The name of the provider the agent runs on, empty on its own.
  const onProvider = providerLabel(options, provider);
  const groups = modelGroups(options);
  const accounts = accountChoices(options);
  const account = agentSettings.account;
  // The account the agent runs on, shown unless it is the default one.
  const onAccount = account && account !== DEFAULT_ACCOUNT ? accountTitle(options, account) : "";
  const status = (
    <>
      {loading && !options && <DropdownMenuItem disabled><LoaderCircle className="animate-spin" />Loading…</DropdownMenuItem>}
      {loadError && (
        <DropdownMenuItem onSelect={(event) => { event.preventDefault(); load(); }} className="text-destructive">
          Couldn&apos;t load the choices: {loadError}. Tap to try again.
        </DropdownMenuItem>
      )}
    </>
  );

  return (
    <div className={cn("flex min-w-0 items-center gap-1", className)} data-session-settings>
      {showMode && (
        <DropdownMenu open={openMenu === "mode"} onOpenChange={onOpenChange("mode")}>
          <DropdownMenuTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={saving}
              className="h-9 min-w-0 shrink-0 gap-1 rounded-full px-2.5 text-xs text-muted-foreground hover:text-foreground"
              title={`Permission mode: ${meta.label}. ${meta.description}`}
            >
              {saving ? <LoaderCircle className="animate-spin" /> : (mode && MODE_ICONS[mode]) || <Shield />}
              <span className="max-[380px]:sr-only">{meta.label}</span>
              <ChevronDown className="size-3 opacity-60" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" side="top" collisionPadding={8} className="max-h-[70dvh] w-72 overflow-y-auto">
            <DropdownMenuLabel className="text-xs font-medium text-muted-foreground">Permission mode</DropdownMenuLabel>
            {status}
            {options && (
              <DropdownMenuRadioGroup value={mode ?? ""} onValueChange={(value) => void apply({ permission_mode: value as PermissionMode })}>
                {options.permission_modes.map((value) => {
                  const item = modeMeta(value);
                  return (
                    <DropdownMenuRadioItem key={value} value={value} className="min-h-11 items-start">
                      <span className="grid">
                        <span className="flex items-center gap-1.5">{MODE_ICONS[value] ?? <Shield />}{item.label}</span>
                        <span className="text-[11px] text-muted-foreground">{item.description}</span>
                      </span>
                    </DropdownMenuRadioItem>
                  );
                })}
              </DropdownMenuRadioGroup>
            )}
            {options && !mode && (
              <p className="px-2 py-1.5 text-[11px] text-muted-foreground">
                The agent runs in a mode of its own; pick one to switch.
              </p>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      )}

      {agentSettings.model && (
        <DropdownMenu open={openMenu === "model"} onOpenChange={onOpenChange("model")}>
          <DropdownMenuTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={saving}
              className="h-9 min-w-0 shrink gap-1 rounded-full px-2.5 text-xs text-muted-foreground hover:text-foreground"
              title={onProvider ? `Model on ${onProvider}, and reasoning effort` : "Model and reasoning effort"}
            >
              {switching ? <LoaderCircle className="animate-spin" /> : onProvider ? <Cloud /> : <Brain />}
              <span className="min-w-0 truncate" aria-live="polite">
                {switching ? (
                  <>Switching to {switching}…</>
                ) : (
                  <>
                    {modelLabel(options, agentSettings.model, provider)}
                    {onProvider && <span className="opacity-70 max-sm:hidden"> · {onProvider}</span>}
                    {onAccount && <span className="opacity-70 max-sm:hidden"> · {onAccount}</span>}
                    {agentSettings.effort && <span className="opacity-70"> · {agentSettings.effort}</span>}
                  </>
                )}
              </span>
              <ChevronDown className="size-3 shrink-0 opacity-60" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" side="top" collisionPadding={8} className="max-h-[70dvh] w-72 overflow-y-auto">
            <DropdownMenuLabel className="text-xs font-medium text-muted-foreground">Model</DropdownMenuLabel>
            {status}
            {awaitingLogin && hasAccounts(options) && options?.models.length === 0 && (
              <p className="mx-1 mb-0.5 flex items-start gap-1.5 rounded-md bg-muted/60 px-2 py-1.5 text-[11px] leading-4 text-muted-foreground" data-login-wait-hint>
                <Info className="mt-px size-3 shrink-0" aria-hidden="true" />
                The agent waits for a login: sign in to change the model, or switch the account.
              </p>
            )}
            {options && (
              <DropdownMenuRadioGroup
                value={modelValue(provider, agentSettings.model)}
                onValueChange={(value) => void apply(modelChange(value, provider))}
              >
                {groups.map((group) => (
                  <div key={group.provider} role="group" aria-label={group.label || "The agent's own models"}>
                    {group.label && (
                      <>
                        <DropdownMenuSeparator />
                        <DropdownMenuLabel className="flex items-center gap-2 py-2">
                          <span
                            aria-hidden="true"
                            style={{ "--hue": providerHue(group.provider) } as React.CSSProperties}
                            className="grid size-6 shrink-0 place-items-center rounded-md bg-[oklch(0.94_0.04_var(--hue))] text-[9px] font-semibold text-[oklch(0.42_0.12_var(--hue))] dark:bg-[oklch(0.32_0.06_var(--hue))] dark:text-[oklch(0.88_0.08_var(--hue))]"
                          >
                            {providerMonogram(group.label)}
                          </span>
                          <span className="grid min-w-0 flex-1 leading-tight">
                            <span className="truncate text-xs font-medium text-foreground">{group.label}</span>
                            {group.host && <span className="truncate font-mono text-[10px] font-normal text-muted-foreground">{group.host}</span>}
                          </span>
                          {group.health && providerFailing(group.health) && <ProviderFailing label={group.label} health={group.health} />}
                          {group.origin === "hub" && (
                            <span className="shrink-0 rounded-full border px-1.5 text-[10px] font-normal text-muted-foreground" title="Kept on the hub">
                              hub
                            </span>
                          )}
                        </DropdownMenuLabel>
                      </>
                    )}
                    {group.models.map((model) => (
                      <DropdownMenuRadioItem
                        key={model.id}
                        value={modelValue(group.provider, model.id)}
                        className={cn("min-h-11 items-start", group.label && "min-h-9 items-center font-mono text-[13px]")}
                      >
                        <span className="grid min-w-0">
                          <span className="truncate">{model.name || model.id}</span>
                          {model.description && <span className="text-[11px] text-muted-foreground">{model.description}</span>}
                        </span>
                      </DropdownMenuRadioItem>
                    ))}
                  </div>
                ))}
              </DropdownMenuRadioGroup>
            )}
            {groups.length > 1 && (
              <p className="mx-1 mt-1 mb-0.5 flex items-start gap-1.5 rounded-md bg-muted/60 px-2 py-1.5 text-[11px] leading-4 text-muted-foreground">
                <Info className="mt-px size-3 shrink-0" aria-hidden="true" />
                {providerSwitchHint(agentType)}
              </p>
            )}
            {efforts.length > 0 && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuLabel className="text-xs font-medium text-muted-foreground">Reasoning effort</DropdownMenuLabel>
                <DropdownMenuRadioGroup value={agentSettings.effort ?? ""} onValueChange={(value) => void apply({ effort: value })}>
                  {efforts.map((effort) => (
                    <DropdownMenuRadioItem key={effort} value={effort} className="min-h-10">
                      {effort}
                    </DropdownMenuRadioItem>
                  ))}
                </DropdownMenuRadioGroup>
              </>
            )}
            {hasAccounts(options) && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuLabel className="text-xs font-medium text-muted-foreground">Account</DropdownMenuLabel>
                {accounts.length > 0 && (
                  <DropdownMenuRadioGroup value={account ?? DEFAULT_ACCOUNT} onValueChange={(value) => void apply({ account: value })}>
                    {accounts.map((option) => {
                      const note = accountNote(option, Date.now());
                      const identity = accountIdentity(option);
                      const sameAs = accountSameAs(option);
                      return (
                        <DropdownMenuRadioItem key={option.name} value={option.name} className="min-h-10 items-start" data-account={option.name}>
                          <span className="grid min-w-0">
                            <span className="flex items-center gap-1.5 truncate"><UserRound className="size-3.5" />{option.title || option.name}</span>
                            {identity && <span className="truncate text-[11px] text-muted-foreground" title={identity} data-account-identity>{identity}</span>}
                            {sameAs && <span className="text-[11px] text-amber-700 dark:text-amber-400" data-account-same-as>{sameAs}</span>}
                            {note && <span className={cn("text-[11px] text-muted-foreground", !option.signed_in && "text-amber-700 dark:text-amber-400")}>{note}</span>}
                          </span>
                        </DropdownMenuRadioItem>
                      );
                    })}
                  </DropdownMenuRadioGroup>
                )}
                <DropdownMenuItem onSelect={() => setAdding(true)} className="min-h-10" data-add-account-item>
                  <UserRoundPlus className="size-3.5" />
                  Add account…
                </DropdownMenuItem>
                {accounts.length > 0 && (
                  <p className="mx-1 mt-1 mb-0.5 flex items-start gap-1.5 rounded-md bg-muted/60 px-2 py-1.5 text-[11px] leading-4 text-muted-foreground">
                    <Info className="mt-px size-3 shrink-0" aria-hidden="true" />
                    Switching account restarts the agent on this session.
                  </p>
                )}
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
      <AddAccountDialog
        open={adding}
        onOpenChange={setAdding}
        agentName={agentDisplayName(agentType, "the agent")}
        busy={busy}
        onCreate={async () => {
          const created = await createAccount();
          // The menu lists it from now on.
          load();
          return created;
        }}
        onSwitch={switchToNew}
      />
    </div>
  );
}

// settingChanged is the setting a change from the menus is, for the
// insights: a model of another provider is a provider switch.
export function settingChanged(change: AgentSettings): NonNullable<InsightsProps<"settings.change">["variant"]> {
  if (change.account) return "account";
  if (change.provider) return "provider";
  if (change.model) return "model";
  if (change.effort) return "effort";
  return "permission_mode";
}

// ProviderFailing marks a provider of the model menu whose recent calls
// fail, with how many, and the last error, in its tooltip.
function ProviderFailing({ label, health }: { label: string; health: ProviderHealth }) {
  const title = providerHealthTitle(health, Date.now());
  return (
    <span role="img" aria-label={`${label} is failing. ${title}`} title={title} className="shrink-0 text-amber-600 dark:text-amber-400" data-provider-failing>
      <TriangleAlert className="size-3.5" />
    </span>
  );
}
