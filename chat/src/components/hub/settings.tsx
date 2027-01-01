"use client";

import {useEffect, useRef, useState} from "react";
import * as TabsPrimitive from "@radix-ui/react-tabs";
import {Building2, ChartNoAxesColumn, Cloud, Github, KeyRound, ListTodo, LogOut, MonitorX, Smartphone, Star, UserRound} from "lucide-react";
import {Button} from "@/components/ui/button";
import {Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle} from "@/components/ui/dialog";
import type {HubInstance} from "@/lib/hub";
import type {Favorite} from "@/lib/hub-favorites";
import {useDialogFunnel} from "@/lib/insights-dialog";
import {track} from "@/lib/insights";
import {AccountsSettings} from "./accounts-settings";
import {FavoritesSettings} from "./favorites-settings";
import {InsightsSettings} from "./insights-settings";
import {GitHubSettings} from "./github-settings";
import {MachinesSettings} from "./machines-settings";
import {OrgSettings} from "./org-settings";
import {ProvidersSettings} from "./providers-settings";
import {PushSettings} from "./push-settings";
import {TasksSettings} from "./tasks/tasks-settings";
import {SignOutEverywhereDialog} from "./sign-out-everywhere";
import type {HubPushState} from "./use-push";

// The sections of the hub's settings, each a tab of the dialog; opening it
// at one shows that one.
export type SettingsSection = "favorites" | "providers" | "accounts" | "github" | "machines" | "devices" | "insights" | "tasks" | "organization";

const sections: {id: SettingsSection; label: string; icon: React.ReactNode}[] = [
  {id: "favorites", label: "Favorites", icon: <Star />},
  {id: "providers", label: "Providers", icon: <Cloud />},
  {id: "accounts", label: "Accounts", icon: <UserRound />},
  {id: "github", label: "GitHub", icon: <Github />},
  {id: "machines", label: "Machines", icon: <KeyRound />},
  {id: "devices", label: "Push", icon: <Smartphone />},
  {id: "insights", label: "Insights", icon: <ChartNoAxesColumn />},
  {id: "tasks", label: "Tasks", icon: <ListTodo />},
  {id: "organization", label: "Organization", icon: <Building2 />},
];

// An editor of a section: whether it is open, and what closes it.
type Editor = {open: boolean; cancel: () => void};

// HubSettings is the dialog of the settings kept on the hub, which every
// browser signed in to it shares: the favorites, the model providers the
// AgentAPIs that report to it get, the machines' login tokens, the hub's GitHub App, the machines'
// keys, and the switches of the insights and the task cards (insights and
// tasks, as the stream said; a change goes to onInsightsChanged and
// onTasksChanged). section is the
// one it opens at; null is closed. activeJobs is how many jobs at work push
// with the app's tokens; instances, the agents whose use of each provider
// the Providers section shows; push, the devices the hub pushes to, with
// groups, the hub's group names they may follow. onSignOut signs this
// browser out; onSignOutEverywhere, after a confirmation, every browser.
export function HubSettings({
  root,
  section,
  onClose,
  favorites,
  onFavoritesSaved,
  activeJobs,
  instances,
  push,
  groups = [],
  onSignOut,
  onSignOutEverywhere,
  insights,
  onInsightsChanged,
  tasks,
  onTasksChanged,
}: {
  root: string;
  section: SettingsSection | null;
  onClose: () => void;
  favorites: Favorite[] | undefined;
  onFavoritesSaved: (favorites: Favorite[]) => void;
  activeJobs?: number;
  instances?: HubInstance[];
  push?: HubPushState;
  groups?: string[];
  onSignOut?: () => void;
  onSignOutEverywhere?: () => Promise<void>;
  insights?: boolean;
  onInsightsChanged?: (enabled: boolean) => void;
  tasks?: boolean;
  onTasksChanged?: (enabled: boolean) => void;
}) {
  const [confirmingRevoke, setConfirmingRevoke] = useState(false);
  // The dialog's funnel: done once a setting saved from it.
  const funnel = useDialogFunnel("hub_settings", section !== null);
  // The favorites', the providers' and the accounts' editors: Escape closes the one of the
  // section shown.
  const editors = {
    favorites: useRef<Editor | null>(null),
    providers: useRef<Editor | null>(null),
    accounts: useRef<Editor | null>(null),
  };
  const headings = useRef<Partial<Record<SettingsSection, HTMLHeadingElement | null>>>({});
  const scroller = useRef<HTMLDivElement>(null);
  const [shown, setShown] = useState<SettingsSection>(section ?? "favorites");
  // The Providers and GitHub sections read the hub: only once they show,
  // again each time the dialog opens.
  const [seen, setSeen] = useState<ReadonlySet<SettingsSection>>(new Set(section ? [section] : []));
  const show = (next: SettingsSection) => {
    setShown(next);
    setSeen((all) => (all.has(next) ? all : new Set([...all, next])));
  };
  // Opened, or at another section: that one, before the dialog draws.
  const [asked, setAsked] = useState(section);
  if (section !== asked) {
    setAsked(section);
    if (section) show(section);
    else setSeen(new Set());
  }
  // The tab shown, each time it changes while the dialog is open.
  const opened = section !== null;
  useEffect(() => {
    if (scroller.current) scroller.current.scrollTop = 0;
    if (opened) track("hub.settings_tab", {variant: shown});
  }, [opened, shown]);
  return (
    <Dialog open={section !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        // A phone's whole screen; the title, the tabs and × stay while a
        // section scrolls.
        className="flex max-h-[90dvh] flex-col gap-0 overflow-hidden p-0 max-sm:top-0 max-sm:left-0 max-sm:h-dvh max-sm:max-h-none max-sm:max-w-none max-sm:translate-x-0 max-sm:translate-y-0 max-sm:border-0 max-sm:[&>[data-slot=dialog-close]]:top-[max(1rem,env(safe-area-inset-top))] sm:max-w-3xl"
        onOpenAutoFocus={(event) => {
          const heading = section ? headings.current[section] : null;
          if (!heading) return;
          event.preventDefault();
          heading.focus({preventScroll: true});
        }}
        // Escape closes the editor first, then the dialog; a click outside
        // leaves an open editor be.
        onEscapeKeyDown={(event) => {
          const editor = shown === "favorites" || shown === "providers" || shown === "accounts" ? editors[shown].current : null;
          if (!editor?.open) return;
          event.preventDefault();
          editor.cancel();
        }}
        onInteractOutside={(event) => {
          if (Object.values(editors).some((editor) => editor.current?.open)) event.preventDefault();
        }}
      >
        <TabsPrimitive.Root value={shown} onValueChange={(value) => show(value as SettingsSection)} className="flex min-h-0 min-w-0 flex-col max-sm:flex-1">
          <div className="shrink-0 space-y-4 px-4 pt-[max(1rem,env(safe-area-inset-top))] pb-3 sm:px-6 sm:pt-6">
            <DialogHeader className="text-left">
              <DialogTitle>Hub settings</DialogTitle>
              <DialogDescription className="max-sm:sr-only">Kept on the hub: every browser signed in to it has the same.</DialogDescription>
            </DialogHeader>
            <TabsPrimitive.List aria-label="Settings" className="relative flex gap-1 rounded-xl bg-muted p-1">
              {sections.map(({id, label, icon}) => (
                <TabsPrimitive.Trigger
                  key={id}
                  value={id}
                  className="inline-flex h-8 flex-1 items-center sm:flex-auto justify-center gap-1.5 rounded-lg text-sm font-medium text-muted-foreground outline-none transition-[color,background-color,box-shadow] duration-200 hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/40 data-[state=active]:bg-background data-[state=active]:text-foreground data-[state=active]:shadow-sm dark:data-[state=active]:bg-input/40 [&_svg]:size-3.5"
                >
                  {/* Nine tabs fit a phone by their icons, a wider dialog by their labels. */}
                  <span className="contents sm:hidden">{icon}</span>
                  <span className="max-sm:sr-only">{label}</span>
                </TabsPrimitive.Trigger>
              ))}
            </TabsPrimitive.List>
          </div>
          <div ref={scroller} className="min-h-0 space-y-5 overflow-y-auto overscroll-contain px-4 pt-2 pb-[max(1rem,env(safe-area-inset-bottom))] max-sm:flex-1 sm:px-6 sm:pb-6" data-settings-scroll>
            {/* They stay mounted: a half-written favorite outlives a look at GitHub. */}
            <TabsPrimitive.Content value="favorites" forceMount className="outline-none data-[state=inactive]:hidden">
              <FavoritesSettings
                root={root}
                favorites={favorites}
                onSaved={(saved) => {
                  funnel.done();
                  onFavoritesSaved(saved);
                }}
                editor={editors.favorites}
                headingRef={(heading) => {
                  headings.current.favorites = heading;
                }}
              />
            </TabsPrimitive.Content>
            <TabsPrimitive.Content value="providers" forceMount className="outline-none data-[state=inactive]:hidden">
              {seen.has("providers") && (
                <ProvidersSettings
                  root={root}
                  instances={instances}
                  editor={editors.providers}
                  headingRef={(heading) => {
                    headings.current.providers = heading;
                  }}
                />
              )}
            </TabsPrimitive.Content>
            <TabsPrimitive.Content value="accounts" forceMount className="outline-none data-[state=inactive]:hidden">
              {seen.has("accounts") && (
                <AccountsSettings
                  root={root}
                  editor={editors.accounts}
                  onSaved={funnel.done}
                  headingRef={(heading) => {
                    headings.current.accounts = heading;
                  }}
                />
              )}
            </TabsPrimitive.Content>
            <TabsPrimitive.Content value="github" forceMount className="outline-none data-[state=inactive]:hidden">
              {seen.has("github") && (
                <GitHubSettings
                  root={root}
                  activeJobs={activeJobs}
                  headingRef={(heading) => {
                    headings.current.github = heading;
                  }}
                />
              )}
            </TabsPrimitive.Content>
            <TabsPrimitive.Content value="machines" forceMount className="outline-none data-[state=inactive]:hidden">
              {seen.has("machines") && (
                <MachinesSettings
                  root={root}
                  headingRef={(heading) => {
                    headings.current.machines = heading;
                  }}
                />
              )}
            </TabsPrimitive.Content>
            <TabsPrimitive.Content value="devices" forceMount className="outline-none data-[state=inactive]:hidden">
              {seen.has("devices") && push && (
                <PushSettings
                  push={push}
                  groups={groups}
                  headingRef={(heading) => {
                    headings.current.devices = heading;
                  }}
                />
              )}
            </TabsPrimitive.Content>
            <TabsPrimitive.Content value="insights" forceMount className="outline-none data-[state=inactive]:hidden">
              {seen.has("insights") && (
                <InsightsSettings
                  root={root}
                  enabled={insights}
                  onChanged={(enabled) => {
                    funnel.done();
                    onInsightsChanged?.(enabled);
                  }}
                  headingRef={(heading) => {
                    headings.current.insights = heading;
                  }}
                />
              )}
            </TabsPrimitive.Content>
            <TabsPrimitive.Content value="tasks" forceMount className="outline-none data-[state=inactive]:hidden">
              {seen.has("tasks") && (
                <TasksSettings
                  root={root}
                  enabled={tasks}
                  onChanged={(enabled) => {
                    funnel.done();
                    onTasksChanged?.(enabled);
                  }}
                  headingRef={(heading) => {
                    headings.current.tasks = heading;
                  }}
                />
              )}
            </TabsPrimitive.Content>
            <TabsPrimitive.Content value="organization" forceMount className="outline-none data-[state=inactive]:hidden">
              {seen.has("organization") && (
                <OrgSettings
                  root={root}
                  onChanged={funnel.done}
                  headingRef={(heading) => {
                    headings.current.organization = heading;
                  }}
                />
              )}
            </TabsPrimitive.Content>
          {(onSignOut || onSignOutEverywhere) && (
            // Signing out stops the pushes to this browser too.
            <div className="flex flex-wrap justify-end gap-1 border-t pt-4">
              {onSignOutEverywhere && (
                <Button variant="ghost" size="sm" className="text-muted-foreground" onClick={() => setConfirmingRevoke(true)}>
                  <MonitorX /> Sign out everywhere…
                </Button>
              )}
              {onSignOut && (
                <Button variant="ghost" size="sm" className="text-muted-foreground" onClick={onSignOut}>
                  <LogOut /> Sign out of this browser
                </Button>
              )}
            </div>
          )}
          </div>
        </TabsPrimitive.Root>
        {onSignOutEverywhere && (
          <SignOutEverywhereDialog open={confirmingRevoke} onClose={() => setConfirmingRevoke(false)} onConfirm={onSignOutEverywhere} />
        )}
      </DialogContent>
    </Dialog>
  );
}
