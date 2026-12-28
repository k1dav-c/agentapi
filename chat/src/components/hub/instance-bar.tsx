"use client";

import {useEffect} from "react";
import {ArrowLeft, ExternalLink, X} from "lucide-react";
import {AgentMark} from "@/components/agent-mark";
import {Button} from "@/components/ui/button";
import {chatURL, displayName, instanceState, stateLabel, type HubInstance} from "@/lib/hub";
import {instanceVersion} from "@/lib/hub-version";
import type {Favorite} from "@/lib/hub-favorites";
import {favoritesToFrame, frameInstance, shownToFrame, taskToFrame, toFrame, type MachineAgent, type TaskToShow} from "@/lib/hub-frame-messages";
import {shownUpdate} from "@/lib/hub-update";
import {agentCLIVersion, cliName, shownAgentUpdate} from "@/lib/agent-cli";
import {cn} from "@/lib/utils";
import {agentName} from "./instance-row";
import {MachineSwitch} from "./machine-tabs";
import {StatusGlyph, stateTone} from "./status-glyph";
import {cancelFromHub} from "./update";
import {UpdateStatus} from "./update-chip";
import {AgentUpdateStatus, cancelAgentFromHub} from "./agent-update";
import {VersionTag} from "./version-tag";

// Where the chat is served, below the hub.
export const basePath = (process.env.NEXT_PUBLIC_BASE_PATH ?? "/chat").replace(/\/$/, "");

// usePostToFrame posts message (JSON) to the chat in frame whenever it
// changes and whenever the chat says it is ready (ready counts it).
function usePostToFrame(frame: React.RefObject<HTMLIFrameElement | null>, message: string, ready: number) {
  useEffect(() => {
    frame.current?.contentWindow?.postMessage(JSON.parse(message), window.location.origin);
  }, [frame, message, ready]);
}

// FrameInfo tells a kept instance's chat what its bar shows, whenever that
// changes and whenever the chat says it is ready (ready counts it): machine
// is the agents of its machine, for the bar's switch.
export function FrameInfo({
  frame,
  ready,
  instance,
  machine,
  hubVersion,
  root,
}: {
  frame: React.RefObject<HTMLIFrameElement | null>;
  ready: number;
  instance: HubInstance;
  machine: MachineAgent[];
  hubVersion: string;
  root: string;
}) {
  usePostToFrame(frame, JSON.stringify(toFrame(frameInstance(instance, {hubVersion, agent: agentName(instance), tab: chatURL(basePath, root, instance.id), machine}))), ready);
  return null;
}

// FrameFavorites tells a kept instance's chat the favorites for its
// composer, whenever they change and whenever the chat says it is ready.
export function FrameFavorites({frame, ready, favorites}: {frame: React.RefObject<HTMLIFrameElement | null>; ready: number; favorites: Favorite[]}) {
  usePostToFrame(frame, JSON.stringify(favoritesToFrame(favorites)), ready);
  return null;
}

// FrameShown tells a kept instance's chat whether the hub shows it,
// whenever that changes and whenever the chat says it is ready.
export function FrameShown({frame, ready, shown}: {frame: React.RefObject<HTMLIFrameElement | null>; ready: number; shown: boolean}) {
  usePostToFrame(frame, JSON.stringify(shownToFrame(shown)), ready);
  return null;
}

// FrameTask asks a kept instance's chat to show a task of its conversation,
// once it is ready.
export function FrameTask({frame, ready, task}: {frame: React.RefObject<HTMLIFrameElement | null>; ready: number; task: TaskToShow}) {
  usePostToFrame(frame, JSON.stringify(taskToFrame(task)), ready);
  return null;
}

// InstanceBar heads the open instance: back to the list or overview, what
// it is and does, the other agents of its machine (machine; onOpen opens
// one), and its own chat in a tab of its own.
export function InstanceBar({
  instance,
  machine,
  hubVersion,
  root,
  onBack,
  onHome,
  onOpen,
}: {
  instance: HubInstance;
  machine: MachineAgent[];
  hubVersion: string;
  root: string;
  onBack: () => void;
  // onHome is the ×: the overview, past Issues too.
  onHome: () => void;
  onOpen: (id: string) => void;
}) {
  const state = instanceState(instance);
  const agent = agentName(instance);
  const version = instanceVersion(instance);
  const update = shownUpdate(instance);
  const cliVersion = agentCLIVersion(instance);
  const agentUpdate = shownAgentUpdate(instance);
  return (
    <div className="box-content flex h-12 shrink-0 items-center gap-1 border-b bg-background px-1.5 pt-[env(safe-area-inset-top)] sm:h-14 md:gap-2 md:px-3">
      <Button variant="ghost" size="icon" className="size-10 shrink-0 rounded-full md:hidden" onClick={onBack} aria-label="Back to Agents">
        <ArrowLeft className="size-5" />
      </Button>
      <Button variant="ghost" size="icon" className="hidden size-9 rounded-full md:inline-flex" onClick={onHome} aria-label="Back to the overview" title="Back to the overview">
        <X className="size-4" />
      </Button>
      <StatusGlyph state={state} className="ml-1 hidden sm:block" />
      <div className="min-w-0 flex-1 pl-0.5 md:pl-1">
        <p className="truncate text-sm leading-tight font-semibold">{displayName(instance)}</p>
        <p className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
          <span className={cn("shrink-0 font-medium", stateTone[state])}>{stateLabel(instance)}</span>
          {update && <UpdateStatus update={update} onCancel={() => void cancelFromHub(root, instance.id)} />}
          {agentUpdate && <AgentUpdateStatus update={agentUpdate} name={cliName(instance.agent_type)} onCancel={() => void cancelAgentFromHub(root, instance.id)} />}
          {agent && (
            <>
              <span aria-hidden="true" className="text-muted-foreground/40">·</span>
              {instance.agent_type && <AgentMark agentType={instance.agent_type} className="size-3" />}
              <span className="shrink-0">{agent}</span>
              {cliVersion && (
                <span className="hidden shrink-0 tabular-nums sm:inline" data-agent-version>
                  {cliVersion}
                </span>
              )}
            </>
          )}
          {instance.hostname && (
            <>
              <span aria-hidden="true" className="hidden text-muted-foreground/40 sm:inline">·</span>
              <span className="hidden min-w-0 truncate sm:inline" data-hub-host>
                {instance.hostname}
              </span>
            </>
          )}
          {version && (
            <>
              <span aria-hidden="true" className="hidden text-muted-foreground/40 sm:inline">·</span>
              <VersionTag version={version} hubVersion={hubVersion} lastKnown={instance.connection !== "connected"} className="hidden sm:flex" />
            </>
          )}
        </p>
      </div>
      <MachineSwitch agents={machine} current={instance.id} onOpen={onOpen} />
      <Button variant="ghost" size="sm" className="hidden h-9 shrink-0 gap-1.5 text-muted-foreground sm:inline-flex" asChild>
        <a href={chatURL(basePath, root, instance.id)} target="_blank" rel="noreferrer" aria-label={`Open ${displayName(instance)} in a new tab`}>
          <ExternalLink className="size-4" />
          <span className="hidden lg:inline">New tab</span>
        </a>
      </Button>
    </div>
  );
}
