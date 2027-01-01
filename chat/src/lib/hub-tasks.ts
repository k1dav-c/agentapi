// The hub's task cards, for its Tasks page (lib/hub/tasks): each task an
// agent worked on, with its prompt, reply, cost and review, kept after the
// agent is gone. What a card says is text the agents wrote.

import {getErrorMessage} from "./error-utils";
import {createChatAPI, type SendResult} from "./chat-api";
import {instanceState, type HubInstance, type HubWire} from "./hub";
import {hubCall} from "./hub-api";
import {proxiedURL} from "./hub-updatable";
import {jsonInit, type Fetcher} from "./http";
import {statusOf} from "./insights";

export type TaskSummary = HubWire["TaskSummary"];
export type TaskDetail = HubWire["TaskDetail"];
export type TaskRound = HubWire["TaskRound"];
export type TaskVerdict = HubWire["TaskReview"]["verdict"];
export type TaskCardStatus = NonNullable<TaskSummary["status"]>;

// KEPT_PROMPT is how much of a task the hub keeps, in bytes (maxPrompt).
const KEPT_PROMPT = 4 << 10;

// The most the hub answers with at once.
const PAGE = 100;

// TaskFilter is how a card stands, or open: handed out from the hub, and
// neither accepted nor abandoned yet.
export type TaskFilter = Exclude<TaskCardStatus, "queued"> | "open" | "";

// taskStatuses are the ways to filter the cards, in the chips' order.
export const taskStatuses: {key: TaskFilter; label: string}[] = [
  {key: "", label: "All"},
  {key: "open", label: "Handed out"},
  {key: "running", label: "Running"},
  {key: "completed", label: "Completed"},
  {key: "failed", label: "Failed"},
  {key: "limited", label: "Limited"},
];

// taskLabel is how the page names where a card stands: one whose agent
// stopped midway is Cut off, and a queued one its agent doesn't have is Not
// started.
export function taskLabel(task: Pick<TaskSummary, "status" | "gone">): string {
  if (task.status === "queued") return task.gone ? "Not started" : "Queued";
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

// waitsForYou reports whether a running task's agent asks the user
// something. agent is the task's, as the hub has it.
export function waitsForYou(task: TaskSummary, agent: HubInstance | undefined): boolean {
  return task.status === "running" && !task.gone && !!agent && agent.summary?.task?.id === task.message_id && instanceState(agent) === "needs-you";
}

// roundOf is which round of a task done again a card is, and what all of
// them cost; undefined for one done once.
export function roundOf({id, rounds}: Pick<TaskSummary, "id" | "rounds">): {round: number; of: number; usd: number} | undefined {
  const at = rounds?.findIndex((round) => round.id === id) ?? -1;
  return at < 0 ? undefined : {round: at + 1, of: rounds!.length, usd: rounds!.reduce((sum, {usd}) => sum + (usd ?? 0), 0)};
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
  status: TaskFilter;
  // instance: its cards alone.
  instance?: string;
  // stacked: each agent's newest card, over its earlier ones; without q,
  // status and instance.
  stacked?: boolean;
}

// TaskStack is an agent's cards shown together: the newest first, with the
// rest queued or running, over how many earlier ones.
export interface TaskStack {
  key: string;
  tasks: TaskSummary[];
  earlier?: TaskSummary["earlier"];
}

// stacksOf puts the cards of a stacked list together by agent, each where
// its newest is.
export function stacksOf(tasks: readonly TaskSummary[]): TaskStack[] {
  const stacks = new Map<string, TaskStack>();
  for (const task of tasks) {
    const key = task.instance || task.id;
    const stack = stacks.get(key) ?? {key, tasks: []};
    stack.tasks.push(task);
    stack.earlier ??= task.earlier;
    stacks.set(key, stack);
  }
  return [...stacks.values()];
}

// earlierText says what is under an agent's newest card.
export function earlierText({count, failed, to_review}: NonNullable<TaskSummary["earlier"]>): {count: string; failed?: string; review?: string} {
  return {count: `${count} earlier`, ...(failed && {failed: `${failed} failed`}), ...(to_review && {review: `${to_review} to review`})};
}

export type TasksOverview = HubWire["TasksOverview"];
export type TasksDay = HubWire["TasksDay"];

// fetchTasksOverview reads where the tasks stand, the days in timeZone.
export async function fetchTasksOverview(root: string, timeZone: string, fetcher?: Fetcher): Promise<TasksOverview> {
  const body = (await (await hubCall(root, fetcher)(`/api/tasks/overview?tz=${encodeURIComponent(timeZone)}`)).json().catch(() => null)) as TasksOverview | null;
  if (!Array.isArray(body?.days) || body.days.length === 0) throw new Error("The hub's answer has no days.");
  return body;
}

// fetchTasks reads the first count cards of query, the latest first, and
// whether there are more; it throws ApiError. A task done again is its last
// round's card, but in a search, which finds the words of each.
export async function fetchTasks(root: string, {q, status, instance, stacked}: TaskQuery, count: number, fetcher?: Fetcher): Promise<{tasks: TaskSummary[]; more: boolean}> {
  const tasks = new Map<string, TaskSummary>();
  for (let offset = 0; ; offset += PAGE) {
    const limit = Math.min(PAGE, count - offset);
    const query = new URLSearchParams({limit: String(limit), offset: String(offset)});
    if (q) query.set("q", q);
    else query.set(stacked ? "stacked" : "latest", "true");
    if (instance) query.set("instance", instance);
    if (status === "open") query.set("handed", "open");
    else if (status) query.set("status", status);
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

// deleteTask empties a card: only when it was deleted stays. A queued one
// goes whole, and there is nothing to answer.
export async function deleteTask(root: string, id: string, fetcher?: Fetcher): Promise<TaskDetail | undefined> {
  const answer = await hubCall(root, fetcher)(card(id), {method: "DELETE"});
  return answer.status === 204 ? undefined : detail(Promise.resolve(answer));
}

// handOut sends an agent a task and has the hub keep a card for it from now
// on: the card comes first, so the task can't start before it, and goes
// again when the agent doesn't take the task. redoOf is the card it does
// again. A hub that keeps no card doesn't keep the task from going out:
// untracked says why there is none, unless the user turned the cards off.
export async function handOut(root: string, instance: string, prompt: string, redoOf?: string): Promise<SendResult & {untracked?: string}> {
  let id: string | undefined;
  let untracked: string | undefined;
  try {
    id = (await detail(hubCall(root)("/api/tasks", jsonInit("POST", {instance, prompt, ...(redoOf && {redo_of: redoOf})} satisfies HubWire["TaskHandOut"])))).id;
  } catch (error) {
    if (statusOf(error) !== 409) untracked = getErrorMessage(error);
  }
  try {
    const sent = await createChatAPI(proxiedURL(root, instance, "")).sendMessage(prompt);
    return {...sent, ...(untracked && {untracked})};
  } catch (error) {
    if (id) await deleteTask(root, id).catch(() => undefined);
    throw error;
  }
}

// withdraw takes a queued task back: out of its agent's queue, when it is
// still there, then its card. It throws when the agent can't say, unless
// the hub knows that it doesn't have it (gone).
export async function withdraw(root: string, task: TaskSummary): Promise<void> {
  if (!task.gone && task.instance) {
    const api = createChatAPI(proxiedURL(root, task.instance, ""));
    const text = task.prompt.trim();
    // The hub keeps the first 4 KiB of a long one.
    const long = new TextEncoder().encode(task.prompt).length > KEPT_PROMPT - 4;
    const queued = (await api.getQueue()).find(({content}) => content.trim() === text || (long && content.trim().startsWith(text)));
    if (!queued) throw new Error("It isn't in the agent's queue any more: it may be starting.");
    await api.deleteQueuedMessage(queued.id);
  }
  await deleteTask(root, task.id);
}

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
