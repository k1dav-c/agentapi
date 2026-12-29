// Handing an agent a task from the hub's page: the projects to pick from,
// and which of a project's agents to suggest. A project is a group the user
// made, for the agents in none their machine, or a git repository, whose
// agents are those with a clone of it on their machine. The user sees the
// agent, and may pick another, before anything is sent.

import {displayName, instanceState, usagePercent, type HubInstance, type HubWire, type InstanceState} from "./hub";
import {hubCall} from "./hub-api";
import {groupOf} from "./hub-groups";
import {changedAt} from "./hub-order";
import type {Fetcher} from "./http";

// Repo is a clone of a git repository on a machine, and the instances that
// have it.
export type Repo = HubWire["Repo"];
export type SimilarTask = HubWire["SimilarTask"];

// SIMILAR_TEXT is how much of a task is compared with earlier ones.
const SIMILAR_TEXT = 500;

// fetchRepos reads the repositories of the hub's machines, the last used
// first.
export async function fetchRepos(root: string, fetcher?: Fetcher): Promise<Repo[]> {
  const body = (await (await hubCall(root, fetcher)("/api/repos")).json().catch(() => null)) as Partial<HubWire["ReposBody"]> | null;
  return Array.isArray(body?.repos) ? body.repos : [];
}

// fetchSimilar reads each instance's task most like text, the most like it
// first.
export async function fetchSimilar(root: string, text: string, fetcher?: Fetcher): Promise<SimilarTask[]> {
  const query = new URLSearchParams({text: [...text].slice(0, SIMILAR_TEXT).join("")});
  const body = (await (await hubCall(root, fetcher)(`/api/tasks/similar?${query}`)).json().catch(() => null)) as Partial<HubWire["SimilarBody"]> | null;
  return Array.isArray(body?.tasks) ? body.tasks : [];
}

export interface Project {
  key: string;
  label: string;
  // agents are those that can take a task, the one to suggest first.
  agents: HubInstance[];
  // repo is the repository's owner and name, when the project is one.
  repo?: string;
}

// The states an agent takes a task in, the best first: a working one
// queues it.
const takes: Partial<Record<InstanceState, number>> = {idle: 0, unread: 1, working: 2};

// NEARLY_OUT is how much of a usage limit is used when an agent goes below
// the others.
const NEARLY_OUT = 90;

function rank(instance: HubInstance): number {
  const state = takes[instanceState(instance)]!;
  return (usagePercent(instance.summary) ?? 0) >= NEARLY_OUT ? state + 10 : state;
}

// Known is what else says which agent suits a task: the repositories there
// are, the one the task names (its owner and name), and the earlier tasks
// like it.
export interface Known {
  repos?: readonly Repo[];
  named?: string;
  similar?: readonly SimilarTask[];
}

// projectsOf are the projects with an agent that can take a task, by name:
// the groups, the machines, then the repositories.
export function projectsOf(instances: Iterable<HubInstance>, {repos = [], named, similar = []}: Known = {}): Project[] {
  const able = new Map<string, HubInstance>();
  const projects = new Map<string, Project & {order: number}>();
  const add = (key: string, label: string, order: number, agent: HubInstance, repo?: string) => {
    const project = projects.get(key) ?? {key, label, agents: [], order, repo};
    if (!project.agents.includes(agent)) project.agents.push(agent);
    projects.set(key, project);
  };
  for (const instance of instances) {
    if (instance.connection !== "connected" || takes[instanceState(instance)] === undefined) continue;
    able.set(instance.id, instance);
    const group = groupOf(instance);
    const label = group || instance.hostname || displayName(instance);
    add(`${group ? "group" : "machine"} ${label}`, label, group ? 0 : 1, instance);
  }
  for (const {name, instances: ids} of repos) {
    for (const id of ids) {
      const agent = able.get(id);
      if (agent) add(`repo ${name}`, name, 2, agent, name);
    }
  }
  const time = (instance: HubInstance) => Date.parse(changedAt(instance) ?? "") || 0;
  const scores = new Map(similar.map(({instance, score}) => [instance, score]));
  const score = ({id}: HubInstance) => scores.get(id) ?? 0;
  // How near an agent is to the repository: it works in it, has it, or not.
  const near = (instance: HubInstance, repo: string | undefined) => {
    const clone = repo && cloneFor(repos, repo, instance);
    return !clone ? 2 : clone.inside ? 0 : 1;
  };
  return [...projects.values()]
    .sort((a, b) => a.order - b.order || a.label.localeCompare(b.label))
    .map(({key, label, agents, repo}) => ({
      key,
      label,
      ...(repo && {repo}),
      // Among equals, one with the repository, then one that did something
      // like it; else the one that worked last knows the most of what is
      // going on.
      agents: agents.sort(
        (a, b) => rank(a) - rank(b) || near(a, repo ?? named) - near(b, repo ?? named) || score(b) - score(a) || time(b) - time(a) || a.id.localeCompare(b.id),
      ),
    }));
}

// cloneFor is an agent's clone of a repository, the one it works in or else
// the last used, and whether it works in it; none when it has none.
export function cloneFor(repos: readonly Repo[], name: string, {id, cwd = ""}: HubInstance): {path: string; inside: boolean} | undefined {
  const paths = repos.filter((repo) => repo.name === name && repo.instances.includes(id)).map(({path}) => path);
  const inside = paths.find((path) => cwd === path || cwd.startsWith(`${path}/`));
  return paths.length ? {path: inside ?? paths[0], inside: inside !== undefined} : undefined;
}

// namedProject is the group or machine a task names, the longest name first;
// none when it names none.
export function namedProject(text: string, projects: readonly Project[]): Project | undefined {
  const lower = text.toLowerCase();
  return projects
    .filter(({label, repo}) => !repo && label.length > 1 && names(lower, label.toLowerCase()))
    .sort((a, b) => b.label.length - a.label.length)[0];
}

// namedRepo is the repository a task names: by its owner and name, or else
// by its name alone, the longest first and the last used among equals.
export function namedRepo(text: string, repos: readonly Repo[]): {name: string; whole: boolean} | undefined {
  const lower = text.toLowerCase();
  const longest = (called: (repo: Repo) => string) =>
    repos.filter((repo) => called(repo).length > 1 && names(lower, called(repo).toLowerCase())).sort((a, b) => called(b).length - called(a).length)[0]?.name;
  const whole = longest(({name}) => name);
  const name = whole ?? longest((repo) => repo.name.slice(repo.name.lastIndexOf("/") + 1));
  return name ? {name, whole: whole !== undefined} : undefined;
}

// suggested is the project of a task: the repository it names with its
// owner, the group or machine it names, the repository it names, then the
// project of the agent that did the task most like it.
export function suggested(text: string, projects: readonly Project[], named: ReturnType<typeof namedRepo>, similar: readonly SimilarTask[]): Project | undefined {
  const repo = named && projects.find((project) => project.repo === named.name);
  if (named?.whole && repo) return repo;
  const did = () => {
    for (const {instance} of similar) {
      const project = projects.find((project) => !project.repo && project.agents.some(({id}) => id === instance));
      if (project) return project;
    }
  };
  return namedProject(text, projects) ?? repo ?? did();
}

// withClone is a task with where the repository is on the agent's machine.
export const withClone = (text: string, repo: string, path: string) => `${text}\n\nThe repository ${repo} is at ${path}.`;

// names reports whether text has name as words of its own: "app" isn't in
// "happy". Chinese has no spaces, so only letters and digits of the same
// script count as going on.
function names(text: string, name: string): boolean {
  const latin = /[a-z0-9]/;
  for (let at = text.indexOf(name); at >= 0; at = text.indexOf(name, at + 1)) {
    const before = text[at - 1] ?? "";
    const after = text[at + name.length] ?? "";
    if (!(latin.test(name[0]) && latin.test(before)) && !(latin.test(name.at(-1)!) && latin.test(after))) return true;
  }
  return false;
}
