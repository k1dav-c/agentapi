"use client";

import {useEffect, useId, useRef, useState, type FormEvent} from "react";
import {Send} from "lucide-react";
import TextareaAutosize from "react-textarea-autosize";
import {toast} from "sonner";
import {Button} from "@/components/ui/button";
import {createChatAPI, type AgentSettings} from "@/lib/chat-api";
import {getErrorMessage} from "@/lib/error-utils";
import {formatAge} from "@/lib/format";
import {displayName, instanceState, stateLabel, type HubInstance} from "@/lib/hub";
import {cloneFor, fetchRepos, fetchSimilar, namedRepo, projectsOf, withClone, type Project, type Repo, type SimilarTask} from "@/lib/hub-assign";
import {insightsAgent, noteToastError} from "@/lib/hub-insights";
import {issueIn} from "@/lib/hub-issues";
import {changedAt} from "@/lib/hub-order";
import {useHubSetting} from "@/lib/hub-settings";
import {handOut} from "@/lib/hub-tasks";
import {proxiedURL} from "@/lib/hub-updatable";
import {errorCode, statusOf, track} from "@/lib/insights";
import {isImeComposing} from "@/lib/keys";
import {modeMeta} from "@/lib/session-settings";
import {cn} from "@/lib/utils";
import {useHubTime} from "./clock";
import {CopyValue} from "./copy-value";
import {Crew} from "./creature";
import {agentName} from "./instance-row";

import {targetOf, useDraft, type Picked} from "./dispatch";

const selectClass =
  "h-9 min-w-0 max-w-full rounded-lg border bg-background px-2 text-base outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/40 sm:text-sm";

// REPOS_EVERY_MS is how often the repositories are read again, and
// SIMILAR_AFTER_MS how long typing rests before earlier tasks are asked for.
const REPOS_EVERY_MS = 60_000;
const SIMILAR_AFTER_MS = 500;

// Assign hands a task to an agent without looking for one: type it, and the
// project or git repository it names (or else that of an agent that did
// something like it, or the last one picked) has an idle agent suggested.
// Which one, on what machine and what it may do is shown before anything is
// sent, and another can be picked.
export function Assign({root, instances, onOpen, className}: {root: string; instances: HubInstance[]; onOpen: (id: string) => void; className?: string}) {
  const draft = useDraft();
  const [text, setTextState] = useState(() => draft.text);
  const setText = (next: string) => setTextState((draft.text = next));
  const [last, setLast] = useHubSetting("assignProject");
  // Picked by hand for this task, over what is suggested.
  const [picked, updatePicked] = useState(() => draft.picked);
  const setPicked = (next: Picked) => updatePicked((draft.picked = next));
  const [fresh, setFresh] = useState(false);
  // The repository whose place isn't told for this task.
  const [untold, setUntold] = useState<string>();
  const [sending, setSending] = useState(false);
  const label = useId();
  const box = useRef<HTMLTextAreaElement>(null);
  // One handed over is there to add to: the cursor goes to its end.
  useEffect(() => {
    if (!draft.arrived || !box.current) return;
    draft.arrived = false;
    box.current.focus();
    box.current.setSelectionRange(box.current.value.length, box.current.value.length);
  }, [draft]);
  const typed = text.trim() !== "";
  const repos = useRepos(root);
  const similar = useSimilar(root, text.trim());
  // The repository of the issue it links to, before one its text names.
  const linked = issueIn(text)?.repo.toLowerCase();
  const home = linked && repos.find(({name}) => name.toLowerCase() === linked);
  const named = home ? {name: home.name, whole: true} : namedRepo(text, repos);
  const projects = projectsOf(instances, {repos, named: named?.name, similar});
  const {project, agent} = targetOf(picked, projects, text, named, similar, last);
  const settings = useAgentSettings(root, typed ? agent?.id : undefined);
  // Where the repository is there, for the agent that doesn't work in it.
  const repo = project?.repo ?? named?.name;
  const clone = agent && repo ? cloneFor(repos, repo, agent) : undefined;
  const checkout = agent && clone && repos.find((item) => item.name === repo && item.path === clone.path && item.instances.includes(agent.id));
  const where = repo && clone && !clone.inside ? {repo, path: clone.path} : undefined;
  const busy = !!agent && instanceState(agent) === "working";
  const startNew = fresh && !busy;
  if (!projects.length && !typed) return null;

  const send = async (event: FormEvent) => {
    event.preventDefault();
    // Not before it says what the agent may do (Target).
    if (!agent || !project || !typed || settings === undefined || sending) return;
    setSending(true);
    const name = displayName(agent);
    const variant = startNew ? "new" : "same";
    try {
      if (startNew) await createChatAPI(proxiedURL(root, agent.id, "")).deleteMessages();
      const {queued, untracked} = await handOut(root, agent.id, where && untold !== where.repo ? withClone(text.trim(), where.repo, where.path) : text.trim());
      track("hub.assign", {agent: insightsAgent(agent.agent_type), variant, result: "done"});
      setText("");
      setPicked({});
      setFresh(false);
      setUntold(undefined);
      setLast(project.key);
      toast.success(queued ? `Queued for ${name}` : `Sent to ${name}`, {
        description: `${agentName(agent)}${agent.hostname ? ` on ${agent.hostname}` : ""}${untracked ? `. Not on Tasks until it starts: ${untracked}` : ""}`,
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
    <form onSubmit={(event) => void send(event)} className={cn("relative rounded-2xl border max-sm:mt-7 bg-card p-3 shadow-xs focus-within:border-ring/60", className)} data-assign>
      <Crew />
      <label htmlFor={`${label}-text`} className="sr-only">
        Hand a task to an agent
      </label>
      <TextareaAutosize
        ref={box}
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
          <p className="min-w-0 flex-1 px-1.5 text-xs text-muted-foreground">Name a project or a git repository, and one of its agents is picked. You see which before it goes.</p>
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
              <ProjectOptions projects={projects.filter(({repo}) => !repo)} />
              {projects.some(({repo}) => repo) && (
                <optgroup label="Git repositories">
                  <ProjectOptions projects={projects.filter(({repo}) => repo)} />
                </optgroup>
              )}
            </select>
            {project && (
              <select aria-label="Agent" value={agent?.id ?? ""} disabled={sending} onChange={(event) => setPicked({project: project.key, agent: event.target.value})} className={selectClass}>
                {!agent && <option value="" disabled>Pick another agent</option>}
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
          {(!projects.length || (picked.project && !agent)) && <p role="alert" className="text-sm text-state-fault">{!projects.length ? "No agent can take a task now." : "Your selection is unavailable. Choose another target before sending."}</p>}
          {agent && <Target agent={agent} settings={settings} did={similar.find(({instance}) => instance === agent.id)?.prompt} />}
          {checkout && (
            <div className="flex min-w-0 flex-wrap items-center gap-1 text-xs text-muted-foreground">
              <span>{checkout.name}</span>
              {checkout.branch && <CopyValue label="branch" value={checkout.branch} />}
            </div>
          )}
          {where && (
            <label className="flex w-fit max-w-full items-start gap-2 text-xs text-muted-foreground" data-assign-clone>
              <input type="checkbox" checked={untold !== where.repo} disabled={sending} onChange={(event) => setUntold(event.target.checked ? undefined : where.repo)} className="size-4 shrink-0 accent-primary" />
              <span className="min-w-0 break-words">
                Tell it where {where.repo} is: <span className="font-mono">{where.path}</span>
              </span>
            </label>
          )}
          {agent && (
            <label className={cn("flex w-fit items-center gap-2 text-xs text-muted-foreground", busy && "opacity-60")}>
              <input type="checkbox" checked={startNew} disabled={busy || sending} onChange={(event) => setFresh(event.target.checked)} className="size-4 accent-primary" />
              {busy ? "Goes after what it works on, in the same conversation" : "In a new conversation; the one it has stays in its earlier sessions"}
            </label>
          )}
        </div>
      )}
    </form>
  );
}

// Target says who gets the task before it is sent: the agent, how long it
// has been in its state, the task like this one it did or else its last,
// and what it may do without asking.
function Target({agent, settings, did}: {agent: HubInstance; settings?: AgentSettings | null; did?: string}) {
  const state = stateLabel(agent);
  const ago = useHubTime((now) => formatAge(changedAt(agent), now));
  const title = did || agent.summary?.title;
  const mode = settings && modeMeta(settings.permission_mode);
  return (
    <p className="px-0.5 text-xs text-muted-foreground" data-assign-target>
      <span className="font-medium text-foreground">{agentName(agent) || "Agent"}</span>
      {agent.hostname && ` on ${agent.hostname}`} · {state}
      {ago && ` ${ago}`}
      {agent.cwd && <CopyValue label="working directory" value={agent.cwd} />}
      {title && <> · {did ? "worked on" : "last on"} “{title.length > 60 ? `${title.slice(0, 60)}…` : title}”</>}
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

const ProjectOptions = ({projects}: {projects: Project[]}) =>
  projects.map(({key, label}) => (
    <option key={key} value={key}>
      {label}
    </option>
  ));

// useRepos reads the repositories of the hub's machines, now and then again;
// none while the hub doesn't say.
function useRepos(root: string): Repo[] {
  const [repos, setRepos] = useState<Repo[]>([]);
  useEffect(() => {
    let live = true;
    const read = () =>
      void fetchRepos(root)
        .then((next) => live && setRepos(next))
        .catch(() => {});
    read();
    const timer = window.setInterval(read, REPOS_EVERY_MS);
    return () => {
      live = false;
      window.clearInterval(timer);
    };
  }, [root]);
  return repos;
}

// useSimilar asks for the earlier tasks like text once typing rests; what it
// said of the text before stays until then.
function useSimilar(root: string, text: string): SimilarTask[] {
  const [similar, setSimilar] = useState<SimilarTask[]>([]);
  useEffect(() => {
    let live = true;
    const timer = window.setTimeout(
      () =>
        void (text ? fetchSimilar(root, text) : Promise.resolve([]))
          .then((next) => live && setSimilar(next))
          .catch(() => live && setSimilar([])),
      text ? SIMILAR_AFTER_MS : 0,
    );
    return () => {
      live = false;
      window.clearTimeout(timer);
    };
  }, [root, text]);
  return similar;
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
