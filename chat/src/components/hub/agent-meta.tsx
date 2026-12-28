"use client";

import {AgentMark} from "@/components/agent-mark";
import {agentCLIVersion} from "@/lib/agent-cli";
import type {HubInstance} from "@/lib/hub";
import {instanceVersion} from "@/lib/hub-version";
import {agentName} from "./instance-row";
import {VersionTag} from "./version-tag";

// AgentMeta is the line that says who an overview's card is about: its
// agent, machine and versions.
export function AgentMeta({instance, hubVersion}: {instance: HubInstance; hubVersion: string}) {
  const agent = agentName(instance);
  const version = instanceVersion(instance);
  const cliVersion = agentCLIVersion(instance);
  return (
    <span className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
      {instance.agent_type && <AgentMark agentType={instance.agent_type} className="size-3" />}
      <span className="shrink-0">{agent}</span>
      {cliVersion && (
        <span className="shrink-0 tabular-nums" title={`${agent} ${cliVersion}`} data-agent-version>
          {cliVersion}
        </span>
      )}
      {instance.hostname && (
        <>
          <span aria-hidden="true" className="text-muted-foreground/40">·</span>
          <span className="min-w-0 truncate" data-hub-host>
            {instance.hostname}
          </span>
        </>
      )}
      {version && (
        <>
          <span aria-hidden="true" className="text-muted-foreground/40">·</span>
          <VersionTag version={version} hubVersion={hubVersion} lastKnown={instance.connection !== "connected"} />
        </>
      )}
    </span>
  );
}
