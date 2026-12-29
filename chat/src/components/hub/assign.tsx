"use client";

import {useEffect, useId, useState, type FormEvent} from "react";
import {Send} from "lucide-react";
import TextareaAutosize from "react-textarea-autosize";
import {toast} from "sonner";
import {Button} from "@/components/ui/button";
import {createChatAPI, type AgentSettings} from "@/lib/chat-api";
import {getErrorMessage} from "@/lib/error-utils";
import {formatAge} from "@/lib/format";
import {displayName, instanceState, stateLabel, type HubInstance} from "@/lib/hub";
import {namedProject, projectsOf} from "@/lib/hub-assign";
import {insightsAgent, noteToastError} from "@/lib/hub-insights";
import {changedAt} from "@/lib/hub-order";
import {useHubSetting} from "@/lib/hub-settings";
import {proxiedURL} from "@/lib/hub-updatable";
import {errorCode, statusOf, track} from "@/lib/insights";
import {isImeComposing} from "@/lib/keys";
import {modeMeta} from "@/lib/session-settings";
import {cn} from "@/lib/utils";
import {useHubTime} from "./clock";
import {agentName} from "./instance-row";

// What is typed and not sent, kept while an agent is open in the page.
let draft = "";

const selectClass =
  "h-9 min-w-0 max-w-full rounded-lg border bg-background px-2 text-base outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/40 sm:text-sm";

// Assign hands a task to an agent without looking for one: type it, and the
// project it names (or the last one picked) has an idle agent suggested.
// Which one, on what machine and what it may do is shown before anything is
// sent, and another can be picked.
export function Assign({root, instances, onOpen, className}: {root: string; instances: HubInstance[]; onOpen: (id: string) => void; className?: string}) {
  const [text, setTextState] = useState(() => draft);
  const setText = (next: string) => setTextState((draft = next));
  const [last, setLast] = useHubSetting("assignProject");
  // Picked by hand for this task, over what is suggested.
  const [picked, setPicked] = useState<{project?: string; agent?: string}>({});
  const [fresh, setFresh] = useState(false);
  const [sending, setSending] = useState(false);
  const label = useId();
  const projects = projectsOf(instances);
  const typed = text.trim() !== "";
  const project =
    projects.find(({key}) => key === picked.project) ?? namedProject(text, projects) ?? projects.find(({key}) => key === last) ?? (projects.length === 1 ? projects[0] : undefined);
  const agent = project?.agents.find(({id}) => id === picked.agent) ?? project?.agents[0];
  const settings = useAgentSettings(root, typed ? agent?.id : undefined);
  const busy = !!agent && instanceState(agent) === "working";
  const startNew = fresh && !busy;
  if (projects.length === 0) return null;

  const send = async (event: FormEvent) => {
    event.preventDefault();
    // Not before it says what the agent may do (Target).
    if (!agent || !project || !typed || settings === undefined || sending) return;
    setSending(true);
    const name = displayName(agent);
    const api = createChatAPI(proxiedURL(root, agent.id, ""));
    const variant = startNew ? "new" : "same";
    try {
      if (startNew) await api.deleteMessages();
      const {queued} = await api.sendMessage(text.trim());
      track("hub.assign", {agent: insightsAgent(agent.agent_type), variant, result: "done"});
      setText("");
      setPicked({});
      setFresh(false);
      setLast(project.key);
      toast.success(queued ? `Queued for ${name}` : `Sent to ${name}`, {
        description: `${agentName(agent)}${agent.hostname ? ` on ${agent.hostname}` : ""}`,
        action: {label: "Open", onClick: () => onOpen(agent.id)},
      });
    } catch (error) {
      track("hub.assign", {agent: insightsAgent(agent.agent_type), variant, result: "error", error: errorCode(statusOf(error))});
      noteToastError(toast.error(`Couldn't send it to ${name}`, {description: getErrorMessage(error)}), error);
    } finally {
      setSending(false);
    }
  };

  return (
    <form onSubmit={(event) => void send(event)} className={cn("rounded-2xl border bg-card p-3 shadow-xs focus-within:border-ring/60", className)} data-assign>
      <label htmlFor={`${label}-text`} className="sr-only">
        Hand a task to an agent
      </label>
      <TextareaAutosize
        id={`${label}-text`}
        minRows={1}
        maxRows={10}
        value={text}
        disabled={sending}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Enter" && (event.metaKey || event.ctrlKey) && !isImeComposing(event)) {
            event.preventDefault();
            event.currentTarget.form?.requestSubmit();
          }
        }}
        placeholder="Hand a task to an agent: what should be done?"
        className="block w-full resize-none bg-transparent px-1.5 py-1 text-base leading-6 outline-none placeholder:text-muted-foreground"
      />
      {!typed && (
        <div className="mt-2 flex items-center gap-2">
          <p className="min-w-0 flex-1 px-1.5 text-xs text-muted-foreground">Name a project, and one of its agents is picked. You see which before it goes.</p>
          <Button type="submit" size="sm" className="h-9" disabled>
            <Send className="size-3.5" aria-hidden="true" />
            Send
          </Button>
        </div>
      )}
      {typed && (
        <div className="mt-2 grid gap-2 border-t pt-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <select aria-label="Project" value={project?.key ?? ""} disabled={sending} onChange={(event) => setPicked({project: event.target.value})} className={selectClass}>
              {!project && <option value="">Pick a project</option>}
              {projects.map(({key, label}) => (
                <option key={key} value={key}>
                  {label}
                </option>
              ))}
            </select>
            {project && agent && (
              <select aria-label="Agent" value={agent.id} disabled={sending} onChange={(event) => setPicked({project: project.key, agent: event.target.value})} className={selectClass}>
                {project.agents.map((option) => (
                  <option key={option.id} value={option.id}>
                    {agentName(option) || "Agent"} · {displayName(option)}
                    {option.hostname ? ` on ${option.hostname}` : ""} · {stateLabel(option)}
                  </option>
                ))}
              </select>
            )}
            <Button type="submit" size="sm" className="ml-auto h-9" disabled={!agent || settings === undefined || sending}>
              <Send className="size-3.5" aria-hidden="true" />
              {sending ? "Sending…" : busy ? "Queue" : "Send"}
            </Button>
          </div>
          {agent && <Target agent={agent} settings={settings} />}
          {agent && (
            <label className={cn("flex w-fit items-center gap-2 text-xs text-muted-foreground", busy && "opacity-60")}>
              <input type="checkbox" checked={startNew} disabled={busy || sending} onChange={(event) => setFresh(event.target.checked)} className="size-4 accent-foreground" />
              {busy ? "Goes after what it works on, in the same conversation" : "In a new conversation; the one it has stays in its earlier sessions"}
            </label>
          )}
        </div>
      )}
    </form>
  );
}

// Target says who gets the task before it is sent: the agent, how long it
// has been in its state, its last task, and what it may do without asking.
function Target({agent, settings}: {agent: HubInstance; settings?: AgentSettings | null}) {
  const state = stateLabel(agent);
  const ago = useHubTime((now) => formatAge(changedAt(agent), now));
  const title = agent.summary?.title;
  const mode = settings && modeMeta(settings.permission_mode);
  return (
    <p className="px-0.5 text-xs text-muted-foreground" data-assign-target>
      <span className="font-medium text-foreground">{agentName(agent) || "Agent"}</span>
      {agent.hostname && ` on ${agent.hostname}`} · {state}
      {ago && ` ${ago}`}
      {title && <> · last on “{title.length > 60 ? `${title.slice(0, 60)}…` : title}”</>}
      {mode && (
        <>
          {" · "}
          <span className={cn(settings.permission_mode === "bypass" && "font-medium text-amber-700 dark:text-amber-400")}>
            {mode.label}: {mode.description}
          </span>
        </>
      )}
      {settings === null && " · its permission mode isn't known"}
    </p>
  );
}

// useAgentSettings reads an agent's settings; undefined until it answers,
// null when it doesn't.
function useAgentSettings(root: string, id: string | undefined): AgentSettings | null | undefined {
  const [read, setRead] = useState<{id: string; settings: AgentSettings | null}>();
  useEffect(() => {
    if (!id) return;
    let live = true;
    createChatAPI(proxiedURL(root, id, ""))
      .getSettings()
      .then(({settings}) => live && setRead({id, settings}))
      .catch(() => live && setRead({id, settings: null}));
    return () => {
      live = false;
    };
  }, [root, id]);
  return read && read.id === id ? read.settings : undefined;
}
