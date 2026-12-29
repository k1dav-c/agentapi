// The hub's task cards, for its Tasks page (lib/hub/tasks): each task an
// agent worked on, with its prompt, reply, cost and review, kept after the
// agent is gone. What a card says is text the agents wrote.

import {createChatAPI} from "./chat-api";
import type {HubInstance, HubWire} from "./hub";
import {hubCall} from "./hub-api";
import {proxiedURL} from "./hub-updatable";
import {jsonInit, type Fetcher} from "./http";

export type TaskSummary = HubWire["TaskSummary"];
export type TaskDetail = HubWire["TaskDetail"];
export type TaskVerdict = HubWire["TaskReview"]["verdict"];
export type TaskCardStatus = NonNullable<TaskSummary["status"]>;

// The most the hub answers with at once.
const PAGE = 100;

// taskStatuses are the ways to filter the cards, in the chips' order.
export const taskStatuses: {key: TaskCardStatus | ""; label: string}[] = [
  {key: "", label: "All"},
  {key: "running", label: "Running"},
  {key: "completed", label: "Completed"},
  {key: "failed", label: "Failed"},
  {key: "limited", label: "Limited"},
];

// taskLabel is how the page names where a card stands: one whose agent
// stopped midway is Cut off.
export function taskLabel(task: Pick<TaskSummary, "status" | "gone">): string {
  if (task.gone) return "Cut off";
  return taskStatuses.find(({key}) => key && key === task.status)?.label ?? "";
}

export const verdicts: {key: TaskVerdict; action: string; label: string}[] = [
  {key: "accepted", action: "Accept", label: "Accepted"},
  {key: "redo", action: "Needs redo", label: "Needs redo"},
  {key: "abandoned", action: "Abandon", label: "Abandoned"},
];

export function verdictLabel(verdict: TaskVerdict): string {
  return verdicts.find(({key}) => key === verdict)?.label ?? verdict;
}

// noteOf is what a card's note keeps of a message: 2000 characters.
export const noteOf = (text: string) => [...text].slice(0, 2000).join("");

// whyNotSent says why a task can't go back to its agent: the agent is gone,
// can't be reached, or has another conversation open than the task's;
// undefined when it can. agent is the task's, as the hub has it.
export async function whyNotSent(root: string, task: TaskSummary, agent: HubInstance | undefined): Promise<string | undefined> {
  if (!agent) return "its agent is gone";
  if (agent.connection !== "connected") return "its agent can't be reached";
  if (!task.session_id) return "the hub doesn't know which conversation it was in";
  try {
    const {change} = await createChatAPI(proxiedURL(root, agent.id, "")).readStatus();
    if (change.agent_session_id !== task.session_id) return "its agent has another conversation open";
  } catch {
    return "its agent can't be reached";
  }
}

// taskSeconds is how long a task took, in whole seconds; undefined while it runs.
export function taskSeconds(task: Pick<TaskSummary, "started_at" | "ended_at">): number | undefined {
  if (!task.ended_at) return undefined;
  const ms = Date.parse(task.ended_at) - Date.parse(task.started_at);
  return Number.isFinite(ms) ? Math.max(0, Math.round(ms / 1000)) : undefined;
}

const card = (id: string) => `/api/tasks/${encodeURIComponent(id)}`;

async function detail(answer: Promise<Response>): Promise<TaskDetail> {
  const body = (await (await answer).json().catch(() => null)) as TaskDetail | null;
  if (typeof body?.id !== "string") throw new Error("The hub's answer has no task.");
  return {...body, prompt: body.prompt ?? "", events: body.events ?? []};
}

export interface TaskQuery {
  q: string;
  status: TaskCardStatus | "";
}

// fetchTasks reads the first count cards of query, the latest first, and
// whether there are more; it throws ApiError.
export async function fetchTasks(root: string, {q, status}: TaskQuery, count: number, fetcher?: Fetcher): Promise<{tasks: TaskSummary[]; more: boolean}> {
  const tasks = new Map<string, TaskSummary>();
  for (let offset = 0; ; offset += PAGE) {
    const limit = Math.min(PAGE, count - offset);
    const query = new URLSearchParams({limit: String(limit), offset: String(offset)});
    if (q) query.set("q", q);
    if (status) query.set("status", status);
    const body = (await (await hubCall(root, fetcher)(`/api/tasks?${query}`)).json().catch(() => null)) as HubWire["TasksBody"] | null;
    if (!Array.isArray(body?.tasks)) throw new Error("The hub's answer has no tasks.");
    // One that started meanwhile moves the rest on: the same card twice.
    for (const task of body.tasks) tasks.set(task.id, task);
    if (!body.has_more || offset + limit >= count) return {tasks: [...tasks.values()], more: body.has_more};
  }
}

export const fetchTask = (root: string, id: string, fetcher?: Fetcher) => detail(hubCall(root, fetcher)(card(id)));

// reviewTask keeps a verdict and its note; "" takes the review back.
export const reviewTask = (root: string, id: string, verdict: TaskVerdict | "", note = "", fetcher?: Fetcher) =>
  detail(hubCall(root, fetcher)(`${card(id)}/review`, jsonInit("POST", {verdict, note} satisfies HubWire["TaskReviewBody"])));

// deleteTask empties a card: only when it was deleted stays.
export const deleteTask = (root: string, id: string, fetcher?: Fetcher) => detail(hubCall(root, fetcher)(card(id), {method: "DELETE"}));

// TasksState is the hub's switches: whether it keeps new cards, and whether
// agents on the joined machines may look the cards up (agentapi mcp).
export interface TasksState {
  enabled: boolean;
  agents: boolean;
}

async function tasksState(answer: Promise<Response>): Promise<TasksState> {
  const body = (await (await answer).json().catch(() => null)) as Partial<HubWire["TasksState"]> | null;
  if (typeof body?.enabled !== "boolean") throw new Error("The hub's answer doesn't say whether it keeps tasks.");
  return {enabled: body.enabled, agents: body.agents === true};
}

// fetchTasksState reads the switches; setTasksSwitch moves those in change
// and returns what they say now.
export const fetchTasksState = (root: string, fetcher?: Fetcher) => tasksState(hubCall(root, fetcher)("/api/tasks?limit=1"));

export const setTasksSwitch = (root: string, change: Partial<TasksState>, fetcher?: Fetcher) =>
  tasksState(hubCall(root, fetcher)("/api/tasks/settings", jsonInit("PUT", change satisfies HubWire["TasksSwitch"])));
