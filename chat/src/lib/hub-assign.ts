// Handing an agent a task from the hub's page: the projects to pick from,
// and which of a project's agents to suggest. A project is a group the user
// made, or for the agents in none, their machine. The user sees the agent,
// and may pick another, before anything is sent.

import {displayName, instanceState, usagePercent, type HubInstance, type InstanceState} from "./hub";
import {groupOf} from "./hub-groups";
import {changedAt} from "./hub-order";

export interface Project {
  key: string;
  label: string;
  // agents are those that can take a task, the one to suggest first.
  agents: HubInstance[];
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

// projectsOf are the projects with an agent that can take a task, by name,
// the groups first.
export function projectsOf(instances: Iterable<HubInstance>): Project[] {
  const projects = new Map<string, Project & {group: boolean}>();
  for (const instance of instances) {
    if (instance.connection !== "connected" || takes[instanceState(instance)] === undefined) continue;
    const group = groupOf(instance);
    const label = group || instance.hostname || displayName(instance);
    const key = `${group ? "group" : "machine"} ${label}`;
    const project = projects.get(key) ?? {key, label, agents: [], group: !!group};
    project.agents.push(instance);
    projects.set(key, project);
  }
  const time = (instance: HubInstance) => Date.parse(changedAt(instance) ?? "") || 0;
  return [...projects.values()]
    .sort((a, b) => Number(b.group) - Number(a.group) || a.label.localeCompare(b.label))
    .map(({key, label, agents}) => ({
      key,
      label,
      // Among equals, the one that worked last knows the most of what is
      // going on.
      agents: agents.sort((a, b) => rank(a) - rank(b) || time(b) - time(a) || a.id.localeCompare(b.id)),
    }));
}

// namedProject is the project a task names, the longest name first; none
// when it names none.
export function namedProject(text: string, projects: readonly Project[]): Project | undefined {
  const lower = text.toLowerCase();
  return projects
    .filter(({label}) => label.length > 1 && names(lower, label.toLowerCase()))
    .sort((a, b) => b.label.length - a.label.length)[0];
}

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
