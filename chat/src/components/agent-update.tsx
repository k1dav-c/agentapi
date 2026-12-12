"use client";

import {useCallback, useEffect, useState} from "react";
import {CircleAlert, CircleArrowUp, CircleCheck, CircleX, Hourglass, LoaderCircle, TriangleAlert} from "lucide-react";
import {useChatActions, useChatSelector} from "./chat-provider";
import {useChatSuspended} from "./use-chat-activity";
import {Button} from "./ui/button";
import {agentDisplayName} from "@/lib/agents";
import {agentUpdateBadge, agentUpdateBusy, refusalText, upToDate, type AgentCLI, type AgentUpdateBadge, type AgentUpdateWhen} from "@/lib/agent-cli";
import {getErrorMessage} from "@/lib/error-utils";
import {ApiError} from "@/lib/http";
import {cn} from "@/lib/utils";

// How often the tab reads the update again while it is under way.
const POLL_MS = 2000;

// The calls the part makes (lib/chat-api.ts).
export type AgentCLICalls = {
  getAgentCLI: () => Promise<AgentCLI | undefined>;
  updateAgent: (when: AgentUpdateWhen) => Promise<AgentCLI | undefined>;
  cancelAgentUpdate: () => Promise<AgentCLI | undefined>;
};

// useAgentCLI reads the agent's CLI while active, and again every 2 s
// while an update is under way; update and cancel send the requests, and
// error is why the server refused the last one.
export function useAgentCLI(active: boolean, {getAgentCLI, updateAgent, cancelAgentUpdate}: AgentCLICalls) {
  const [cli, setCLI] = useState<AgentCLI>();
  const [sending, setSending] = useState(false);
  const [error, setError] = useState("");
  const busy = agentUpdateBusy(cli?.update);

  // A failed read keeps what was read last: the server may be restarting
  // the agent.
  const load = useCallback(() => {
    getAgentCLI().then(setCLI, () => undefined);
  }, [getAgentCLI]);
  useEffect(() => {
    if (active) load();
  }, [active, load]);
  useEffect(() => {
    if (!active || !busy) return;
    const timer = window.setInterval(load, POLL_MS);
    return () => window.clearInterval(timer);
  }, [active, busy, load]);

  const act = async (call: () => Promise<AgentCLI | undefined>) => {
    setSending(true);
    setError("");
    try {
      const answer = await call();
      if (answer) setCLI(answer);
      else load();
    } catch (failure) {
      setError(failure instanceof ApiError ? refusalText(failure.status, failure.message) : getErrorMessage(failure));
      load();
    } finally {
      setSending(false);
    }
  };
  return {cli, sending, error, update: (when: AgentUpdateWhen) => act(() => updateAgent(when)), cancel: () => act(cancelAgentUpdate)};
}

// AgentUpdate is the Session tab's part for the agent's CLI: its version
// and, when Tendyard can update it, the update; nothing from a server
// from before agent_cli. active says the tab shows; a suspended chat
// (lib/chat-activity.ts) reads nothing until it shows again.
export function AgentUpdate({active}: {active: boolean}) {
  const agentType = useChatSelector((chat) => chat.agentType);
  const suspended = useChatSuspended();
  const {cli, sending, error, update, cancel} = useAgentCLI(active && !suspended, useChatActions());
  if (!cli) return null;
  return (
    <AgentUpdateView
      name={agentDisplayName(agentType, "The agent")}
      cli={cli}
      sending={sending}
      error={error}
      onUpdate={(when) => void update(when)}
      onCancel={() => void cancel()}
    />
  );
}

const tones: Record<AgentUpdateBadge["tone"], {icon: typeof LoaderCircle; className: string}> = {
  working: {icon: LoaderCircle, className: "text-state-working"},
  waiting: {icon: Hourglass, className: "text-foreground/80"},
  done: {icon: CircleCheck, className: "text-muted-foreground"},
  fault: {icon: CircleAlert, className: "text-state-fault"},
};

// AgentUpdateView is what AgentUpdate shows of cli: name is the agent's;
// error, why the server refused the last request.
export function AgentUpdateView({
  name,
  cli,
  sending = false,
  error = "",
  onUpdate,
  onCancel,
}: {
  name: string;
  cli: AgentCLI;
  sending?: boolean;
  error?: string;
  onUpdate: (when: AgentUpdateWhen) => void;
  onCancel: () => void;
}) {
  const update = cli.update;
  const busy = agentUpdateBusy(update);
  const badge = update && agentUpdateBadge(update, name);
  const tone = badge && tones[badge.tone];
  return (
    <div className="mb-6 space-y-3" data-agent-update>
      <h3 className="flex items-baseline gap-2 text-sm font-semibold">
        {name}
        <span className="font-mono text-xs font-normal text-muted-foreground tabular-nums" data-agent-version>
          {cli.version || "version unknown"}
        </span>
      </h3>
      {cli.updatable && (
        <p className="text-sm text-muted-foreground">
          Installs the latest release of {name} and restarts the agent into it on the same session. It waits for the current task to finish and for
          any approval or question to be answered; Update now doesn&apos;t wait and interrupts the task.
        </p>
      )}
      {badge && tone && (
        <p role="status" className={cn("flex items-start gap-1.5 text-sm", tone.className)} data-agent-update-state={update.state}>
          <tone.icon aria-hidden="true" className={cn("mt-0.5 size-4 shrink-0", tone.icon === LoaderCircle && "animate-spin")} />
          <span className="min-w-0 [overflow-wrap:anywhere]">{stateText(update.state === "failed" ? badge.title : badge.label, update, name)}</span>
        </p>
      )}
      {error && (
        <p role="alert" className="flex items-start gap-1.5 text-sm text-destructive">
          <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <span className="min-w-0 [overflow-wrap:anywhere]">{error}</span>
        </p>
      )}
      {cli.updatable &&
        (update?.state === "waiting" ? (
          <Button type="button" variant="outline" disabled={sending} onClick={onCancel}>
            {sending ? <LoaderCircle className="animate-spin" /> : <CircleX />}
            Cancel the update
          </Button>
        ) : (
          <div className="flex flex-wrap gap-2">
            <Button type="button" variant="outline" disabled={sending || busy} onClick={() => onUpdate("idle")} data-agent-update-idle>
              {sending || busy ? <LoaderCircle className="animate-spin" /> : <CircleArrowUp />}
              {busy ? "Updating…" : `Update ${name}`}
            </Button>
            {!busy && (
              <Button type="button" variant="ghost" disabled={sending} onClick={() => onUpdate("now")}>
                Update now
              </Button>
            )}
          </div>
        ))}
    </div>
  );
}

// stateText is the status line: the badge's words, and for a finished
// update, the version it runs now.
function stateText(words: string, update: NonNullable<AgentCLI["update"]>, name: string): string {
  if (update.state === "done") return upToDate(update) ? `${name} ${update.from} is the latest release.` : `${words}${update.from ? ` (from ${update.from})` : ""}.`;
  return `${words}.`;
}
